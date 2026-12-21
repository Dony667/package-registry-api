package repository

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"packageregistry/internal/apperr"
	"packageregistry/internal/model"
)

// Memory — реализация хранилища в памяти. Нужна для тестов: ведёт себя как БД
// (уникальные ключи, каскадное удаление, запрет удаления используемого пакета).
type Memory struct {
	mu       sync.Mutex
	seq      map[string]int64
	packages map[int64]model.Package
	versions map[int64]model.PackageVersion
	deps     map[int64]model.Dependency
}

func NewMemory() *Memory {
	return &Memory{seq: map[string]int64{}, packages: map[int64]model.Package{}, versions: map[int64]model.PackageVersion{}, deps: map[int64]model.Dependency{}}
}

// id выдаёт номера отдельно для каждой «таблицы», как это делает БД (BIGSERIAL).
func (m *Memory) id(table string) int64 { m.seq[table]++; return m.seq[table] }

func (m *Memory) ListPackages(_ context.Context, search string, limit, offset int) ([]model.Package, int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var all []model.Package
	for _, p := range m.packages {
		if search == "" || strings.Contains(p.Name, strings.ToLower(search)) {
			all = append(all, p)
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	total := len(all)
	if offset > total {
		offset = total
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return all[offset:end], total, nil
}

func (m *Memory) CreatePackage(_ context.Context, p model.Package) (model.Package, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.packages {
		if e.Name == p.Name {
			return model.Package{}, apperr.Conflict("пакет с таким именем уже существует")
		}
	}
	p.ID, p.CreatedAt = m.id("packages"), time.Now().UTC()
	m.packages[p.ID] = p
	return p, nil
}

func (m *Memory) GetPackage(_ context.Context, id int64) (model.Package, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.packages[id]
	if !ok {
		return model.Package{}, apperr.NotFound("пакет не найден")
	}
	return p, nil
}

func (m *Memory) UpdatePackage(_ context.Context, p model.Package) (model.Package, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, ok := m.packages[p.ID]
	if !ok {
		return model.Package{}, apperr.NotFound("пакет не найден")
	}
	for _, e := range m.packages {
		if e.ID != p.ID && e.Name == p.Name {
			return model.Package{}, apperr.Conflict("пакет с таким именем уже существует")
		}
	}
	p.CreatedAt = old.CreatedAt
	m.packages[p.ID] = p
	return p, nil
}

func (m *Memory) DeletePackage(_ context.Context, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.packages[id]; !ok {
		return apperr.NotFound("пакет не найден")
	}
	for _, d := range m.deps {
		if d.DependsOnPackageID == id && m.versions[d.VersionID].PackageID != id {
			return apperr.Conflict("на пакет ссылаются зависимости")
		}
	}
	for vid, v := range m.versions {
		if v.PackageID == id {
			m.deleteVersionLocked(vid)
		}
	}
	delete(m.packages, id)
	return nil
}

func (m *Memory) CountDependents(_ context.Context, id int64) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, d := range m.deps {
		if d.DependsOnPackageID == id && m.versions[d.VersionID].PackageID != id {
			n++
		}
	}
	return n, nil
}

func (m *Memory) DependencyTargets(_ context.Context, id int64) ([]int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	set := map[int64]bool{}
	for _, d := range m.deps {
		if m.versions[d.VersionID].PackageID == id {
			set[d.DependsOnPackageID] = true
		}
	}
	var out []int64
	for k := range set {
		out = append(out, k)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func (m *Memory) CreateVersion(_ context.Context, v model.PackageVersion) (model.PackageVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.versions {
		if e.PackageID == v.PackageID && e.Version == v.Version {
			return model.PackageVersion{}, apperr.Conflict("такая версия пакета уже опубликована")
		}
	}
	v.ID, v.PublishedAt = m.id("versions"), time.Now().UTC()
	m.versions[v.ID] = v
	return v, nil
}

func (m *Memory) ListVersions(_ context.Context, packageID int64) ([]model.PackageVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.PackageVersion{}
	for _, v := range m.versions {
		if v.PackageID == packageID {
			out = append(out, v)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *Memory) GetVersion(_ context.Context, packageID int64, version string) (model.PackageVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.versions {
		if v.PackageID == packageID && v.Version == version {
			return v, nil
		}
	}
	return model.PackageVersion{}, apperr.NotFound("версия не найдена")
}

func (m *Memory) SetYanked(_ context.Context, versionID int64, yanked bool) (model.PackageVersion, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.versions[versionID]
	if !ok {
		return model.PackageVersion{}, apperr.NotFound("версия не найдена")
	}
	v.Yanked = yanked
	m.versions[versionID] = v
	return v, nil
}

func (m *Memory) deleteVersionLocked(id int64) {
	for did, d := range m.deps {
		if d.VersionID == id {
			delete(m.deps, did)
		}
	}
	delete(m.versions, id)
}

func (m *Memory) DeleteVersion(_ context.Context, versionID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.versions[versionID]; !ok {
		return apperr.NotFound("версия не найдена")
	}
	m.deleteVersionLocked(versionID)
	return nil
}

func (m *Memory) CreateDependency(_ context.Context, d model.Dependency) (model.Dependency, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.deps {
		if e.VersionID == d.VersionID && e.DependsOnPackageID == d.DependsOnPackageID {
			return model.Dependency{}, apperr.Conflict("такая зависимость уже добавлена")
		}
	}
	d.ID = m.id("dependencies")
	m.deps[d.ID] = d
	return d, nil
}

func (m *Memory) ListDependencies(_ context.Context, versionID int64) ([]model.Dependency, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []model.Dependency{}
	for _, d := range m.deps {
		if d.VersionID == versionID {
			d.DependsOnPackageName = m.packages[d.DependsOnPackageID].Name
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *Memory) DeleteDependency(_ context.Context, versionID, depID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	d, ok := m.deps[depID]
	if !ok || d.VersionID != versionID {
		return apperr.NotFound("зависимость не найдена")
	}
	delete(m.deps, depID)
	return nil
}

// Package service содержит бизнес-логику: правила уникальности, защиту от циклов,
// запрет удаления используемых пакетов и расчёт дерева зависимостей.
// Сервис не знает ни про HTTP, ни про конкретную БД: он работает через интерфейс Repository.
package service

import (
	"context"
	"fmt"

	"packageregistry/internal/apperr"
	"packageregistry/internal/model"
	"packageregistry/internal/semver"
)

// Repository — то, что сервису нужно от хранилища. Реализации: repository.Postgres и repository.Memory.
type Repository interface {
	ListPackages(ctx context.Context, search string, limit, offset int) ([]model.Package, int, error)
	CreatePackage(ctx context.Context, p model.Package) (model.Package, error)
	GetPackage(ctx context.Context, id int64) (model.Package, error)
	UpdatePackage(ctx context.Context, p model.Package) (model.Package, error)
	DeletePackage(ctx context.Context, id int64) error
	// CountDependents — сколько зависимостей ДРУГИХ пакетов ссылаются на пакет.
	CountDependents(ctx context.Context, id int64) (int, error)
	// DependencyTargets — id пакетов, от которых зависит любая версия пакета.
	DependencyTargets(ctx context.Context, id int64) ([]int64, error)

	CreateVersion(ctx context.Context, v model.PackageVersion) (model.PackageVersion, error)
	ListVersions(ctx context.Context, packageID int64) ([]model.PackageVersion, error)
	GetVersion(ctx context.Context, packageID int64, version string) (model.PackageVersion, error)
	SetYanked(ctx context.Context, versionID int64, yanked bool) (model.PackageVersion, error)
	DeleteVersion(ctx context.Context, versionID int64) error

	CreateDependency(ctx context.Context, d model.Dependency) (model.Dependency, error)
	ListDependencies(ctx context.Context, versionID int64) ([]model.Dependency, error)
	DeleteDependency(ctx context.Context, versionID, depID int64) error
}

type Service struct{ repo Repository }

func New(repo Repository) *Service { return &Service{repo: repo} }

const maxTreeDepth = 25

// ---------- пакеты ----------

func (s *Service) ListPackages(ctx context.Context, search string, page, pageSize int) ([]model.Package, int, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}
	return s.repo.ListPackages(ctx, search, pageSize, (page-1)*pageSize)
}

func (s *Service) CreatePackage(ctx context.Context, p model.Package) (model.Package, error) {
	return s.repo.CreatePackage(ctx, p)
}

func (s *Service) GetPackage(ctx context.Context, id int64) (model.Package, error) {
	return s.repo.GetPackage(ctx, id)
}

func (s *Service) UpdatePackage(ctx context.Context, id int64, p model.Package) (model.Package, error) {
	p.ID = id
	return s.repo.UpdatePackage(ctx, p)
}

// DeletePackage запрещает удаление, пока от пакета зависят другие пакеты.
func (s *Service) DeletePackage(ctx context.Context, id int64) error {
	if _, err := s.repo.GetPackage(ctx, id); err != nil {
		return err
	}
	n, err := s.repo.CountDependents(ctx, id)
	if err != nil {
		return err
	}
	if n > 0 {
		return apperr.Conflict(fmt.Sprintf("пакет нельзя удалить: от него зависят другие пакеты (%d)", n))
	}
	return s.repo.DeletePackage(ctx, id)
}

// ---------- версии ----------

func (s *Service) PublishVersion(ctx context.Context, packageID int64, version string) (model.PackageVersion, error) {
	if _, err := s.repo.GetPackage(ctx, packageID); err != nil {
		return model.PackageVersion{}, err
	}
	if _, err := semver.Parse(version); err != nil {
		return model.PackageVersion{}, apperr.Invalid("некорректная версия", map[string]string{"version": err.Error()})
	}
	return s.repo.CreateVersion(ctx, model.PackageVersion{PackageID: packageID, Version: version})
}

func (s *Service) ListVersions(ctx context.Context, packageID int64) ([]model.PackageVersion, error) {
	if _, err := s.repo.GetPackage(ctx, packageID); err != nil {
		return nil, err
	}
	return s.repo.ListVersions(ctx, packageID)
}

func (s *Service) GetVersion(ctx context.Context, packageID int64, version string) (model.PackageVersion, error) {
	return s.repo.GetVersion(ctx, packageID, version)
}

func (s *Service) SetYanked(ctx context.Context, packageID int64, version string, yanked bool) (model.PackageVersion, error) {
	v, err := s.repo.GetVersion(ctx, packageID, version)
	if err != nil {
		return model.PackageVersion{}, err
	}
	return s.repo.SetYanked(ctx, v.ID, yanked)
}

func (s *Service) DeleteVersion(ctx context.Context, packageID int64, version string) error {
	v, err := s.repo.GetVersion(ctx, packageID, version)
	if err != nil {
		return err
	}
	return s.repo.DeleteVersion(ctx, v.ID)
}

// ---------- зависимости ----------

// AddDependency добавляет зависимость версии пакета от другого пакета.
// Зависимости образуют граф между пакетами; цикл (A -> B -> A) недопустим.
func (s *Service) AddDependency(ctx context.Context, packageID int64, version string, targetID int64, versionRange string) (model.Dependency, error) {
	v, err := s.repo.GetVersion(ctx, packageID, version)
	if err != nil {
		return model.Dependency{}, err
	}
	target, err := s.repo.GetPackage(ctx, targetID)
	if err != nil {
		if isKind(err, apperr.ErrNotFound) {
			return model.Dependency{}, apperr.Invalid("пакет, от которого создаётся зависимость, не найден",
				map[string]string{"dependsOnPackageId": "пакет не найден"})
		}
		return model.Dependency{}, err
	}
	if _, err := semver.ParseConstraint(versionRange); err != nil {
		return model.Dependency{}, apperr.Invalid("некорректный диапазон версий", map[string]string{"versionRange": err.Error()})
	}
	if targetID == packageID {
		return model.Dependency{}, apperr.Conflict("пакет не может зависеть от самого себя")
	}
	cycle, err := s.reachable(ctx, targetID, packageID)
	if err != nil {
		return model.Dependency{}, err
	}
	if cycle {
		return model.Dependency{}, apperr.Conflict(
			fmt.Sprintf("зависимость создаёт цикл: пакет %q уже (прямо или косвенно) зависит от этого пакета", target.Name))
	}
	if versionRange == "" {
		versionRange = "*"
	}
	d, err := s.repo.CreateDependency(ctx, model.Dependency{VersionID: v.ID, DependsOnPackageID: targetID, VersionRange: versionRange})
	if err != nil {
		return model.Dependency{}, err
	}
	d.DependsOnPackageName = target.Name
	return d, nil
}

// reachable отвечает, можно ли дойти по зависимостям от пакета from до пакета to (обход в ширину).
func (s *Service) reachable(ctx context.Context, from, to int64) (bool, error) {
	seen := map[int64]bool{from: true}
	queue := []int64{from}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur == to {
			return true, nil
		}
		next, err := s.repo.DependencyTargets(ctx, cur)
		if err != nil {
			return false, err
		}
		for _, id := range next {
			if !seen[id] {
				seen[id] = true
				queue = append(queue, id)
			}
		}
	}
	return false, nil
}

func (s *Service) ListDependencies(ctx context.Context, packageID int64, version string) ([]model.Dependency, error) {
	v, err := s.repo.GetVersion(ctx, packageID, version)
	if err != nil {
		return nil, err
	}
	return s.repo.ListDependencies(ctx, v.ID)
}

func (s *Service) RemoveDependency(ctx context.Context, packageID int64, version string, depID int64) error {
	v, err := s.repo.GetVersion(ctx, packageID, version)
	if err != nil {
		return err
	}
	return s.repo.DeleteDependency(ctx, v.ID, depID)
}

// DependencyTree строит дерево зависимостей версии. Для каждой зависимости выбирается
// наибольшая не отозванная версия целевого пакета, подходящая под диапазон.
func (s *Service) DependencyTree(ctx context.Context, packageID int64, version string) (model.TreeNode, error) {
	pkg, err := s.repo.GetPackage(ctx, packageID)
	if err != nil {
		return model.TreeNode{}, err
	}
	v, err := s.repo.GetVersion(ctx, packageID, version)
	if err != nil {
		return model.TreeNode{}, err
	}
	root := model.TreeNode{PackageID: pkg.ID, Package: pkg.Name, Version: v.Version}
	deps, err := s.buildChildren(ctx, v.ID, 1)
	if err != nil {
		return model.TreeNode{}, err
	}
	root.Dependencies = deps
	return root, nil
}

func (s *Service) buildChildren(ctx context.Context, versionID int64, depth int) ([]model.TreeNode, error) {
	if depth > maxTreeDepth {
		return nil, nil
	}
	deps, err := s.repo.ListDependencies(ctx, versionID)
	if err != nil {
		return nil, err
	}
	var nodes []model.TreeNode
	for _, d := range deps {
		node := model.TreeNode{PackageID: d.DependsOnPackageID, Package: d.DependsOnPackageName, Range: d.VersionRange}
		best, found, err := s.pickVersion(ctx, d.DependsOnPackageID, d.VersionRange)
		if err != nil {
			return nil, err
		}
		if found {
			node.Version = best.Version
			node.Dependencies, err = s.buildChildren(ctx, best.ID, depth+1)
			if err != nil {
				return nil, err
			}
		}
		nodes = append(nodes, node)
	}
	return nodes, nil
}

func (s *Service) pickVersion(ctx context.Context, packageID int64, rng string) (model.PackageVersion, bool, error) {
	cons, err := semver.ParseConstraint(rng)
	if err != nil {
		return model.PackageVersion{}, false, nil
	}
	versions, err := s.repo.ListVersions(ctx, packageID)
	if err != nil {
		return model.PackageVersion{}, false, err
	}
	var best model.PackageVersion
	var bestV semver.Version
	found := false
	for _, pv := range versions {
		if pv.Yanked {
			continue
		}
		sv, err := semver.Parse(pv.Version)
		if err != nil || !cons.Match(sv) {
			continue
		}
		if !found || sv.Compare(bestV) > 0 {
			best, bestV, found = pv, sv, true
		}
	}
	return best, found, nil
}

func isKind(err error, kind error) bool {
	e, ok := err.(*apperr.Error)
	return ok && e.Kind == kind
}

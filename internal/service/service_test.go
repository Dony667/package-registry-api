package service

import (
	"context"
	"errors"
	"testing"

	"packageregistry/internal/apperr"
	"packageregistry/internal/model"
	"packageregistry/internal/repository"
)

func newSvc() *Service { return New(repository.NewMemory()) }

func mustPkg(t *testing.T, s *Service, name string) model.Package {
	t.Helper()
	p, err := s.CreatePackage(context.Background(), model.Package{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustVer(t *testing.T, s *Service, pkg int64, v string) {
	t.Helper()
	if _, err := s.PublishVersion(context.Background(), pkg, v); err != nil {
		t.Fatal(err)
	}
}

func wantKind(t *testing.T, err, kind error) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("ожидалась ошибка %v, получено %v", kind, err)
	}
}

func TestDuplicatePackageName(t *testing.T) {
	s := newSvc()
	mustPkg(t, s, "http")
	_, err := s.CreatePackage(context.Background(), model.Package{Name: "http"})
	wantKind(t, err, apperr.ErrConflict)
}

func TestPublishVersionRules(t *testing.T) {
	s := newSvc()
	ctx := context.Background()
	p := mustPkg(t, s, "http")
	mustVer(t, s, p.ID, "1.0.0")

	_, err := s.PublishVersion(ctx, p.ID, "1.0.0")
	wantKind(t, err, apperr.ErrConflict) // дубликат версии
	_, err = s.PublishVersion(ctx, p.ID, "abc")
	wantKind(t, err, apperr.ErrInvalid) // не semver
	_, err = s.PublishVersion(ctx, 999, "1.0.0")
	wantKind(t, err, apperr.ErrNotFound) // нет пакета
}

func TestAddDependencyRejectsSelfAndCycles(t *testing.T) {
	s := newSvc()
	ctx := context.Background()
	a, b, c := mustPkg(t, s, "a"), mustPkg(t, s, "b"), mustPkg(t, s, "c")
	for _, p := range []model.Package{a, b, c} {
		mustVer(t, s, p.ID, "1.0.0")
	}
	if _, err := s.AddDependency(ctx, a.ID, "1.0.0", b.ID, ">=1.0.0"); err != nil { // a -> b
		t.Fatal(err)
	}
	if _, err := s.AddDependency(ctx, b.ID, "1.0.0", c.ID, ""); err != nil { // b -> c
		t.Fatal(err)
	}
	_, err := s.AddDependency(ctx, a.ID, "1.0.0", a.ID, "")
	wantKind(t, err, apperr.ErrConflict) // сам на себя
	_, err = s.AddDependency(ctx, c.ID, "1.0.0", a.ID, "")
	wantKind(t, err, apperr.ErrConflict) // c -> a замкнёт цикл a -> b -> c -> a
	_, err = s.AddDependency(ctx, a.ID, "1.0.0", b.ID, "")
	wantKind(t, err, apperr.ErrConflict) // дубликат зависимости
	_, err = s.AddDependency(ctx, a.ID, "1.0.0", 777, "")
	wantKind(t, err, apperr.ErrInvalid) // целевого пакета нет
	_, err = s.AddDependency(ctx, a.ID, "1.0.0", c.ID, "bad-range")
	wantKind(t, err, apperr.ErrInvalid) // некорректный диапазон версий
}

func TestDeletePackageProtectedWhileUsed(t *testing.T) {
	s := newSvc()
	ctx := context.Background()
	a, b := mustPkg(t, s, "a"), mustPkg(t, s, "b")
	mustVer(t, s, a.ID, "1.0.0")
	mustVer(t, s, b.ID, "1.0.0")
	if _, err := s.AddDependency(ctx, a.ID, "1.0.0", b.ID, ""); err != nil {
		t.Fatal(err)
	}
	wantKind(t, s.DeletePackage(ctx, b.ID), apperr.ErrConflict) // b используется
	if err := s.DeletePackage(ctx, a.ID); err != nil {          // a никто не использует
		t.Fatal(err)
	}
	if err := s.DeletePackage(ctx, b.ID); err != nil { // теперь можно
		t.Fatal(err)
	}
	wantKind(t, s.DeletePackage(ctx, b.ID), apperr.ErrNotFound)
}

func TestDependencyTreePicksBestVersion(t *testing.T) {
	s := newSvc()
	ctx := context.Background()
	app, web, log := mustPkg(t, s, "app"), mustPkg(t, s, "web"), mustPkg(t, s, "log")
	mustVer(t, s, app.ID, "1.0.0")
	for _, v := range []string{"1.0.0", "1.4.0", "2.0.0"} {
		mustVer(t, s, web.ID, v)
	}
	mustVer(t, s, log.ID, "0.1.0")
	if _, err := s.AddDependency(ctx, app.ID, "1.0.0", web.ID, "^1.0.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddDependency(ctx, web.ID, "1.4.0", log.ID, "*"); err != nil {
		t.Fatal(err)
	}
	tree, err := s.DependencyTree(ctx, app.ID, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Dependencies) != 1 || tree.Dependencies[0].Version != "1.4.0" {
		t.Fatalf("ожидалась web 1.4.0, получено %+v", tree.Dependencies)
	}
	if len(tree.Dependencies[0].Dependencies) != 1 || tree.Dependencies[0].Dependencies[0].Package != "log" {
		t.Fatalf("ожидалась вложенная зависимость log: %+v", tree.Dependencies[0].Dependencies)
	}
	// отозванная версия не выбирается
	if _, err := s.SetYanked(ctx, web.ID, "1.4.0", true); err != nil {
		t.Fatal(err)
	}
	tree, _ = s.DependencyTree(ctx, app.ID, "1.0.0")
	if tree.Dependencies[0].Version != "1.0.0" {
		t.Fatalf("после отзыва ожидалась 1.0.0, получено %s", tree.Dependencies[0].Version)
	}
}

func TestListPackagesPaging(t *testing.T) {
	s := newSvc()
	for _, n := range []string{"alpha", "beta", "gamma"} {
		mustPkg(t, s, n)
	}
	items, total, err := s.ListPackages(context.Background(), "", 2, 2)
	if err != nil || total != 3 || len(items) != 1 || items[0].Name != "gamma" {
		t.Fatalf("страницы работают неверно: %v %d %+v", err, total, items)
	}
	items, total, _ = s.ListPackages(context.Background(), "ta", 1, 20)
	if total != 1 || items[0].Name != "beta" {
		t.Fatalf("поиск работает неверно: %d %+v", total, items)
	}
}

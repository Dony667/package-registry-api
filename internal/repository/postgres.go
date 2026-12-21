// Package repository — доступ к данным. Здесь (и только здесь) пишется SQL.
package repository

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"sort"

	"packageregistry/internal/apperr"
	"packageregistry/internal/model"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Postgres — реализация service.Repository поверх PostgreSQL (через database/sql).
type Postgres struct{ db *sql.DB }

func NewPostgres(db *sql.DB) *Postgres { return &Postgres{db: db} }

// Migrate применяет SQL-миграции по порядку имён файлов; применённые запоминает в schema_migrations.
func Migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now())`); err != nil {
		return err
	}
	entries, err := migrationFiles.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		var done bool
		if err := db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE name = $1)`, name).Scan(&done); err != nil {
			return err
		}
		if done {
			continue
		}
		body, err := migrationFiles.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, string(body)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("миграция %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations (name) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// mapErr переводит ошибки драйвера в ошибки приложения.
func mapErr(err error, notFound string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return apperr.NotFound(notFound)
	}
	var st interface{ SQLState() string }
	if errors.As(err, &st) {
		switch st.SQLState() {
		case "23505": // unique_violation
			return apperr.Conflict("запись с такими данными уже существует")
		case "23503": // foreign_key_violation
			return apperr.Conflict("нарушена ссылочная целостность: запись связана с другими данными")
		}
	}
	return err
}

// ---------- пакеты ----------

func (r *Postgres) ListPackages(ctx context.Context, search string, limit, offset int) ([]model.Package, int, error) {
	var total int
	err := r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM packages WHERE $1 = '' OR name ILIKE '%' || $1 || '%'`, search).Scan(&total)
	if err != nil {
		return nil, 0, err
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, name, description, license, created_at FROM packages
		 WHERE $1 = '' OR name ILIKE '%' || $1 || '%'
		 ORDER BY id LIMIT $2 OFFSET $3`, search, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.Package{}
	for rows.Next() {
		var p model.Package
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.License, &p.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

func (r *Postgres) CreatePackage(ctx context.Context, p model.Package) (model.Package, error) {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO packages (name, description, license) VALUES ($1, $2, $3) RETURNING id, created_at`,
		p.Name, p.Description, p.License).Scan(&p.ID, &p.CreatedAt)
	if err != nil {
		return model.Package{}, mapErr(err, "пакет не найден")
	}
	return p, nil
}

func (r *Postgres) GetPackage(ctx context.Context, id int64) (model.Package, error) {
	var p model.Package
	err := r.db.QueryRowContext(ctx,
		`SELECT id, name, description, license, created_at FROM packages WHERE id = $1`, id).
		Scan(&p.ID, &p.Name, &p.Description, &p.License, &p.CreatedAt)
	return p, mapErr(err, "пакет не найден")
}

func (r *Postgres) UpdatePackage(ctx context.Context, p model.Package) (model.Package, error) {
	err := r.db.QueryRowContext(ctx,
		`UPDATE packages SET name = $2, description = $3, license = $4 WHERE id = $1 RETURNING created_at`,
		p.ID, p.Name, p.Description, p.License).Scan(&p.CreatedAt)
	if err != nil {
		return model.Package{}, mapErr(err, "пакет не найден")
	}
	return p, nil
}

func (r *Postgres) DeletePackage(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM packages WHERE id = $1`, id)
	if err != nil {
		return mapErr(err, "пакет не найден")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return apperr.NotFound("пакет не найден")
	}
	return nil
}

func (r *Postgres) CountDependents(ctx context.Context, id int64) (int, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM dependencies d
		 JOIN package_versions v ON v.id = d.version_id
		 WHERE d.depends_on_package_id = $1 AND v.package_id <> $1`, id).Scan(&n)
	return n, err
}

func (r *Postgres) DependencyTargets(ctx context.Context, id int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT DISTINCT d.depends_on_package_id FROM dependencies d
		 JOIN package_versions v ON v.id = d.version_id
		 WHERE v.package_id = $1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var t int64
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ---------- версии ----------

func (r *Postgres) CreateVersion(ctx context.Context, v model.PackageVersion) (model.PackageVersion, error) {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO package_versions (package_id, version) VALUES ($1, $2) RETURNING id, yanked, published_at`,
		v.PackageID, v.Version).Scan(&v.ID, &v.Yanked, &v.PublishedAt)
	if err != nil {
		return model.PackageVersion{}, mapErr(err, "пакет не найден")
	}
	return v, nil
}

func (r *Postgres) ListVersions(ctx context.Context, packageID int64) ([]model.PackageVersion, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, package_id, version, yanked, published_at FROM package_versions WHERE package_id = $1 ORDER BY id`, packageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.PackageVersion{}
	for rows.Next() {
		var v model.PackageVersion
		if err := rows.Scan(&v.ID, &v.PackageID, &v.Version, &v.Yanked, &v.PublishedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *Postgres) GetVersion(ctx context.Context, packageID int64, version string) (model.PackageVersion, error) {
	var v model.PackageVersion
	err := r.db.QueryRowContext(ctx,
		`SELECT id, package_id, version, yanked, published_at FROM package_versions WHERE package_id = $1 AND version = $2`,
		packageID, version).Scan(&v.ID, &v.PackageID, &v.Version, &v.Yanked, &v.PublishedAt)
	return v, mapErr(err, "версия не найдена")
}

func (r *Postgres) SetYanked(ctx context.Context, versionID int64, yanked bool) (model.PackageVersion, error) {
	var v model.PackageVersion
	err := r.db.QueryRowContext(ctx,
		`UPDATE package_versions SET yanked = $2 WHERE id = $1
		 RETURNING id, package_id, version, yanked, published_at`, versionID, yanked).
		Scan(&v.ID, &v.PackageID, &v.Version, &v.Yanked, &v.PublishedAt)
	return v, mapErr(err, "версия не найдена")
}

func (r *Postgres) DeleteVersion(ctx context.Context, versionID int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM package_versions WHERE id = $1`, versionID)
	if err != nil {
		return mapErr(err, "версия не найдена")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return apperr.NotFound("версия не найдена")
	}
	return nil
}

// ---------- зависимости ----------

func (r *Postgres) CreateDependency(ctx context.Context, d model.Dependency) (model.Dependency, error) {
	err := r.db.QueryRowContext(ctx,
		`INSERT INTO dependencies (version_id, depends_on_package_id, version_range) VALUES ($1, $2, $3) RETURNING id`,
		d.VersionID, d.DependsOnPackageID, d.VersionRange).Scan(&d.ID)
	if err != nil {
		return model.Dependency{}, mapErr(err, "версия не найдена")
	}
	return d, nil
}

func (r *Postgres) ListDependencies(ctx context.Context, versionID int64) ([]model.Dependency, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT d.id, d.version_id, d.depends_on_package_id, p.name, d.version_range
		 FROM dependencies d JOIN packages p ON p.id = d.depends_on_package_id
		 WHERE d.version_id = $1 ORDER BY d.id`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Dependency{}
	for rows.Next() {
		var d model.Dependency
		if err := rows.Scan(&d.ID, &d.VersionID, &d.DependsOnPackageID, &d.DependsOnPackageName, &d.VersionRange); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (r *Postgres) DeleteDependency(ctx context.Context, versionID, depID int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM dependencies WHERE id = $1 AND version_id = $2`, depID, versionID)
	if err != nil {
		return mapErr(err, "зависимость не найдена")
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return apperr.NotFound("зависимость не найдена")
	}
	return nil
}

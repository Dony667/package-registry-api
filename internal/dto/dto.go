// Package dto содержит модели запросов и ответов API. Они отделены от сущностей БД (package model).
package dto

import (
	"regexp"
	"time"

	"packageregistry/internal/model"
	"packageregistry/internal/semver"
)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,99}$`)

// ---------- пакеты ----------

type PackageRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	License     string `json:"license"`
}

func (r PackageRequest) Validate() map[string]string {
	f := map[string]string{}
	if !nameRe.MatchString(r.Name) {
		f["name"] = "имя: 1–100 символов, строчные латинские буквы, цифры, '.', '_' или '-', начинается с буквы или цифры"
	}
	if len(r.Description) > 500 {
		f["description"] = "не длиннее 500 символов"
	}
	if len(r.License) > 50 {
		f["license"] = "не длиннее 50 символов"
	}
	return f
}

func (r PackageRequest) ToModel() model.Package {
	return model.Package{Name: r.Name, Description: r.Description, License: r.License}
}

type PackageResponse struct {
	ID          int64     `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	License     string    `json:"license"`
	CreatedAt   time.Time `json:"createdAt"`
}

func FromPackage(p model.Package) PackageResponse {
	return PackageResponse{p.ID, p.Name, p.Description, p.License, p.CreatedAt}
}

type PackageListResponse struct {
	Items    []PackageResponse `json:"items"`
	Total    int               `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"pageSize"`
}

// ---------- версии ----------

type VersionRequest struct {
	Version string `json:"version"`
}

func (r VersionRequest) Validate() map[string]string {
	f := map[string]string{}
	if _, err := semver.Parse(r.Version); err != nil {
		f["version"] = err.Error()
	}
	return f
}

type YankRequest struct {
	Yanked *bool `json:"yanked"`
}

func (r YankRequest) Validate() map[string]string {
	f := map[string]string{}
	if r.Yanked == nil {
		f["yanked"] = "обязательное поле (true или false)"
	}
	return f
}

type VersionResponse struct {
	ID          int64     `json:"id"`
	PackageID   int64     `json:"packageId"`
	Version     string    `json:"version"`
	Yanked      bool      `json:"yanked"`
	PublishedAt time.Time `json:"publishedAt"`
}

func FromVersion(v model.PackageVersion) VersionResponse {
	return VersionResponse{v.ID, v.PackageID, v.Version, v.Yanked, v.PublishedAt}
}

// ---------- зависимости ----------

type DependencyRequest struct {
	DependsOnPackageID int64  `json:"dependsOnPackageId"`
	VersionRange       string `json:"versionRange"`
}

func (r DependencyRequest) Validate() map[string]string {
	f := map[string]string{}
	if r.DependsOnPackageID <= 0 {
		f["dependsOnPackageId"] = "обязательное положительное число"
	}
	if _, err := semver.ParseConstraint(r.VersionRange); err != nil {
		f["versionRange"] = err.Error()
	}
	return f
}

type DependencyResponse struct {
	ID                   int64  `json:"id"`
	DependsOnPackageID   int64  `json:"dependsOnPackageId"`
	DependsOnPackageName string `json:"dependsOnPackageName"`
	VersionRange         string `json:"versionRange"`
}

func FromDependency(d model.Dependency) DependencyResponse {
	rng := d.VersionRange
	if rng == "" {
		rng = "*"
	}
	return DependencyResponse{d.ID, d.DependsOnPackageID, d.DependsOnPackageName, rng}
}

type TreeNodeResponse struct {
	PackageID    int64              `json:"packageId"`
	Package      string             `json:"package"`
	Version      string             `json:"version"`
	Range        string             `json:"range,omitempty"`
	Unresolved   bool               `json:"unresolved,omitempty"`
	Dependencies []TreeNodeResponse `json:"dependencies"`
}

func FromTree(n model.TreeNode) TreeNodeResponse {
	r := TreeNodeResponse{PackageID: n.PackageID, Package: n.Package, Version: n.Version, Range: n.Range,
		Unresolved: n.Version == "", Dependencies: []TreeNodeResponse{}}
	for _, c := range n.Dependencies {
		r.Dependencies = append(r.Dependencies, FromTree(c))
	}
	return r
}

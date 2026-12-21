// Package model содержит сущности предметной области (соответствуют таблицам БД).
package model

import "time"

type Package struct {
	ID          int64
	Name        string
	Description string
	License     string
	CreatedAt   time.Time
}

type PackageVersion struct {
	ID          int64
	PackageID   int64
	Version     string
	Yanked      bool
	PublishedAt time.Time
}

type Dependency struct {
	ID                   int64
	VersionID            int64
	DependsOnPackageID   int64
	DependsOnPackageName string // заполняется репозиторием при чтении
	VersionRange         string
}

// TreeNode — узел дерева зависимостей (результат расчёта, в БД не хранится).
type TreeNode struct {
	PackageID    int64
	Package      string
	Version      string // пустая строка, если подходящая версия не найдена
	Range        string
	Dependencies []TreeNode
}

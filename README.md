# Package Registry API

Реестр программных пакетов, их версий и зависимостей (итоговый проект по курсу «Разработка веб-сервисов», билет №36).

**Для кого.** Авторы библиотек публикуют версии пакетов, разработчики приложений ищут пакеты и смотрят, от чего они зависят.

**Что умеет сервис**
- CRUD пакетов, поиск по имени и постраничный вывод
- публикация версий в формате semver (`1.2.3`, `1.2.3-beta`), отзыв версии (`yanked`)
- зависимости версии от других пакетов с диапазоном (`*`, `1.2.3`, `>=1.0.0`, `<2.0.0`, `^1.2.0`, `~1.2.0`)
- дерево зависимостей версии одним запросом (выбирается наибольшая не отозванная подходящая версия)
- правила целостности: имя пакета и пара «пакет + версия» уникальны, циклы зависимостей запрещены (409), пакет, от которого зависят другие, удалить нельзя (409)

**Стек.** Go 1.22+, стандартный `net/http`, PostgreSQL 16, драйвер `pgx` (через `database/sql`), OpenAPI/Swagger UI, `go test`.
Go выбран за простоту: один бинарный файл, стандартная библиотека покрывает HTTP, JSON, тесты и логирование.

## Архитектура

```
HTTP-клиент → handler (API) → service (бизнес-логика) → repository (SQL) → PostgreSQL
```

| Папка | Слой и назначение |
|---|---|
| `cmd/server` | точка входа: конфигурация, подключение к БД, миграции, запуск сервера |
| `internal/handler` | API: маршруты, разбор запросов, коды ответов, единый формат ошибок, логирование |
| `internal/dto` | модели запросов и ответов (отделены от сущностей БД) и проверка входных данных |
| `internal/service` | бизнес-правила; работает через интерфейс `Repository` |
| `internal/repository` | `Postgres` (SQL, миграции) и `Memory` (для тестов) |
| `internal/model` | сущности: `Package`, `PackageVersion`, `Dependency` |
| `internal/semver` | разбор версий и диапазонов |
| `api/openapi.yaml` | спецификация OpenAPI |

Схема БД: `packages` 1 — N `package_versions` 1 — N `dependencies`; `dependencies.depends_on_package_id` ссылается на `packages`. Таблицы создаются SQL-миграцией `internal/repository/migrations/001_init.sql` при старте сервиса.

## Требования
- Go 1.22 или новее
- PostgreSQL 16 (или Docker, тогда база поднимается командой ниже)

## Запуск

1. Подготовьте настройки (файл `.env` в Git не попадает):
   ```bash
   cp .env.example .env      # задайте пароль в DB_PASSWORD и в DATABASE_URL
   ```
2. Скачайте зависимости (один раз, нужен интернет; создаёт `go.sum`):
   ```bash
   go mod tidy
   ```

**Вариант A. Docker (база и сервис):**
```bash
docker compose --env-file .env up --build
```

**Вариант B. Своя PostgreSQL:**
```bash
createdb registry                                  # или любая другая пустая база
export DATABASE_URL="postgres://USER:PASSWORD@localhost:5432/registry?sslmode=disable"
go run ./cmd/server
```

Сервис слушает порт `8080` (переменная `PORT`). Миграции применяются автоматически при старте.

- Swagger UI: http://localhost:8080/swagger/
- Спецификация: http://localhost:8080/openapi.yaml

## Тесты
```bash
go test ./...
```
Модульные тесты проверяют сервис (уникальность, циклы, запрет удаления, дерево зависимостей), разбор semver и HTTP-слой (коды 200/201/204/400/404/409 и формат ошибок). Хранилище в тестах подменено реализацией `Memory`, поэтому база не нужна.

## Примеры запросов
```bash
# создать пакет
curl -i -X POST localhost:8080/api/packages -H 'Content-Type: application/json' \
  -d '{"name":"web","description":"HTTP-фреймворк","license":"MIT"}'

# опубликовать версию
curl -i -X POST localhost:8080/api/packages/1/versions -H 'Content-Type: application/json' -d '{"version":"1.0.0"}'

# второй пакет и зависимость web 1.0.0 -> log
curl -X POST localhost:8080/api/packages -H 'Content-Type: application/json' -d '{"name":"log"}'
curl -X POST localhost:8080/api/packages/2/versions -H 'Content-Type: application/json' -d '{"version":"0.3.0"}'
curl -X POST localhost:8080/api/packages/1/versions/1.0.0/dependencies -H 'Content-Type: application/json' \
  -d '{"dependsOnPackageId":2,"versionRange":">=0.1.0"}'

# дерево зависимостей
curl localhost:8080/api/packages/1/versions/1.0.0/dependencies/tree

# ошибки
curl -i -X POST localhost:8080/api/packages/1/versions -H 'Content-Type: application/json' -d '{"version":"abc"}'   # 400
curl -i localhost:8080/api/packages/999                                                                              # 404
curl -i -X POST localhost:8080/api/packages/2/versions/0.3.0/dependencies -H 'Content-Type: application/json' \
  -d '{"dependsOnPackageId":1}'                                                                                       # 409 (цикл)
```

## Эндпоинты

| Метод | URL | Успех |
|---|---|---|
| GET, POST | `/api/packages` | 200, 201 + `Location` |
| GET, PUT, DELETE | `/api/packages/{id}` | 200, 200, 204 |
| GET, POST | `/api/packages/{id}/versions` | 200, 201 + `Location` |
| GET, PATCH, DELETE | `/api/packages/{id}/versions/{version}` | 200, 200, 204 |
| GET, POST | `/api/packages/{id}/versions/{version}/dependencies` | 200, 201 |
| DELETE | `/api/packages/{id}/versions/{version}/dependencies/{depId}` | 204 |
| GET | `/api/packages/{id}/versions/{version}/dependencies/tree` | 200 |

Ошибки всегда приходят в одном формате (`application/problem+json`):
```json
{"status": 400, "title": "Bad Request", "detail": "запрос не прошёл проверку", "errors": {"version": "..."}}
```

## Ограничения
- нет аутентификации (публиковать может любой)
- хранятся только метаданные пакетов, без файлов
- диапазоны версий поддерживают простые операторы, без составных выражений

-- Схема реестра пакетов: пакеты -> версии -> зависимости

CREATE TABLE packages (
    id          BIGSERIAL PRIMARY KEY,
    name        TEXT        NOT NULL UNIQUE,
    description TEXT        NOT NULL DEFAULT '',
    license     TEXT        NOT NULL DEFAULT '',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE package_versions (
    id           BIGSERIAL PRIMARY KEY,
    package_id   BIGINT      NOT NULL REFERENCES packages (id) ON DELETE CASCADE,
    version      TEXT        NOT NULL,
    yanked       BOOLEAN     NOT NULL DEFAULT FALSE,
    published_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT uq_package_version UNIQUE (package_id, version)
);

CREATE TABLE dependencies (
    id                    BIGSERIAL PRIMARY KEY,
    version_id            BIGINT NOT NULL REFERENCES package_versions (id) ON DELETE CASCADE,
    depends_on_package_id BIGINT NOT NULL REFERENCES packages (id) ON DELETE RESTRICT,
    version_range         TEXT   NOT NULL DEFAULT '*',
    CONSTRAINT uq_version_dependency UNIQUE (version_id, depends_on_package_id)
);

CREATE INDEX idx_dependencies_target ON dependencies (depends_on_package_id);

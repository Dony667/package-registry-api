// Package api хранит спецификацию OpenAPI, встроенную в бинарный файл.
package api

import _ "embed"

//go:embed openapi.yaml
var OpenAPI []byte

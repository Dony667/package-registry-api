// Package handler — слой API: разбор HTTP-запросов, проверка входных данных, выбор кодов ответа.
// SQL и работа с БД здесь отсутствуют: хендлеры вызывают только сервис.
package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"

	"packageregistry/api"
	"packageregistry/internal/apperr"
	"packageregistry/internal/dto"
	"packageregistry/internal/service"
)

type Handler struct{ svc *service.Service }

func New(svc *service.Service) *Handler { return &Handler{svc: svc} }

type appHandler func(w http.ResponseWriter, r *http.Request) error

// Routes регистрирует все маршруты и подключает общие middleware.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/packages", h.wrap(h.listPackages))
	mux.HandleFunc("POST /api/packages", h.wrap(h.createPackage))
	mux.HandleFunc("GET /api/packages/{id}", h.wrap(h.getPackage))
	mux.HandleFunc("PUT /api/packages/{id}", h.wrap(h.updatePackage))
	mux.HandleFunc("DELETE /api/packages/{id}", h.wrap(h.deletePackage))

	mux.HandleFunc("GET /api/packages/{id}/versions", h.wrap(h.listVersions))
	mux.HandleFunc("POST /api/packages/{id}/versions", h.wrap(h.publishVersion))
	mux.HandleFunc("GET /api/packages/{id}/versions/{version}", h.wrap(h.getVersion))
	mux.HandleFunc("PATCH /api/packages/{id}/versions/{version}", h.wrap(h.yankVersion))
	mux.HandleFunc("DELETE /api/packages/{id}/versions/{version}", h.wrap(h.deleteVersion))

	mux.HandleFunc("GET /api/packages/{id}/versions/{version}/dependencies", h.wrap(h.listDependencies))
	mux.HandleFunc("POST /api/packages/{id}/versions/{version}/dependencies", h.wrap(h.addDependency))
	mux.HandleFunc("DELETE /api/packages/{id}/versions/{version}/dependencies/{depId}", h.wrap(h.removeDependency))
	mux.HandleFunc("GET /api/packages/{id}/versions/{version}/dependencies/tree", h.wrap(h.dependencyTree))

	mux.HandleFunc("GET /openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(api.OpenAPI)
	})
	mux.HandleFunc("GET /swagger/", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(swaggerPage))
	})
	mux.HandleFunc("/", h.wrap(func(http.ResponseWriter, *http.Request) error {
		return apperr.NotFound("маршрут не найден")
	}))
	return Recover(Logging(mux))
}

// wrap превращает хендлер, возвращающий error, в http.HandlerFunc.
// Все ошибки обрабатываются здесь в одном месте и отдаются в едином формате.
func (h *Handler) wrap(fn appHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := fn(w, r); err != nil {
			writeError(w, err)
		}
	}
}

// ---------- ошибки ----------

type problem struct {
	Status int               `json:"status"`
	Title  string            `json:"title"`
	Detail string            `json:"detail"`
	Errors map[string]string `json:"errors,omitempty"`
}

func writeProblem(w http.ResponseWriter, status int, detail string, fields map[string]string) {
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(problem{Status: status, Title: http.StatusText(status), Detail: detail, Errors: fields})
}

func writeError(w http.ResponseWriter, err error) {
	var ae *apperr.Error
	switch {
	case errors.As(err, &ae) && errors.Is(ae.Kind, apperr.ErrInvalid):
		writeProblem(w, http.StatusBadRequest, ae.Message, ae.Fields)
	case errors.As(err, &ae) && errors.Is(ae.Kind, apperr.ErrNotFound):
		writeProblem(w, http.StatusNotFound, ae.Message, nil)
	case errors.As(err, &ae) && errors.Is(ae.Kind, apperr.ErrConflict):
		writeProblem(w, http.StatusConflict, ae.Message, nil)
	default:
		slog.Error("internal error", "error", err)
		writeProblem(w, http.StatusInternalServerError, "внутренняя ошибка сервера", nil)
	}
}

// ---------- вспомогательные функции ----------

func writeJSON(w http.ResponseWriter, status int, v any) error {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	return json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return apperr.Invalid("тело запроса не является корректным JSON нужного вида: "+err.Error(), nil)
	}
	return nil
}

func pathID(r *http.Request, name string) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, apperr.Invalid("некорректный идентификатор в адресе", map[string]string{name: "должно быть положительным целым числом"})
	}
	return id, nil
}

func validated(fields map[string]string) error {
	if len(fields) > 0 {
		return apperr.Invalid("запрос не прошёл проверку", fields)
	}
	return nil
}

func queryInt(r *http.Request, name string, def int) (int, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return 0, apperr.Invalid("некорректный параметр запроса", map[string]string{name: "должно быть положительным целым числом"})
	}
	return n, nil
}

// ---------- пакеты ----------

func (h *Handler) listPackages(w http.ResponseWriter, r *http.Request) error {
	page, err := queryInt(r, "page", 1)
	if err != nil {
		return err
	}
	size, err := queryInt(r, "pageSize", 20)
	if err != nil {
		return err
	}
	items, total, err := h.svc.ListPackages(r.Context(), r.URL.Query().Get("search"), page, size)
	if err != nil {
		return err
	}
	resp := dto.PackageListResponse{Items: []dto.PackageResponse{}, Total: total, Page: page, PageSize: size}
	for _, p := range items {
		resp.Items = append(resp.Items, dto.FromPackage(p))
	}
	return writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) createPackage(w http.ResponseWriter, r *http.Request) error {
	var req dto.PackageRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := validated(req.Validate()); err != nil {
		return err
	}
	p, err := h.svc.CreatePackage(r.Context(), req.ToModel())
	if err != nil {
		return err
	}
	w.Header().Set("Location", fmt.Sprintf("/api/packages/%d", p.ID))
	return writeJSON(w, http.StatusCreated, dto.FromPackage(p))
}

func (h *Handler) getPackage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	p, err := h.svc.GetPackage(r.Context(), id)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, dto.FromPackage(p))
}

func (h *Handler) updatePackage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req dto.PackageRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := validated(req.Validate()); err != nil {
		return err
	}
	p, err := h.svc.UpdatePackage(r.Context(), id, req.ToModel())
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, dto.FromPackage(p))
}

func (h *Handler) deletePackage(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := h.svc.DeletePackage(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---------- версии ----------

func (h *Handler) listVersions(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	vs, err := h.svc.ListVersions(r.Context(), id)
	if err != nil {
		return err
	}
	out := []dto.VersionResponse{}
	for _, v := range vs {
		out = append(out, dto.FromVersion(v))
	}
	return writeJSON(w, http.StatusOK, out)
}

func (h *Handler) publishVersion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req dto.VersionRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := validated(req.Validate()); err != nil {
		return err
	}
	v, err := h.svc.PublishVersion(r.Context(), id, req.Version)
	if err != nil {
		return err
	}
	w.Header().Set("Location", fmt.Sprintf("/api/packages/%d/versions/%s", id, v.Version))
	return writeJSON(w, http.StatusCreated, dto.FromVersion(v))
}

func (h *Handler) getVersion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	v, err := h.svc.GetVersion(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, dto.FromVersion(v))
}

func (h *Handler) yankVersion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req dto.YankRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := validated(req.Validate()); err != nil {
		return err
	}
	v, err := h.svc.SetYanked(r.Context(), id, r.PathValue("version"), *req.Yanked)
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, dto.FromVersion(v))
}

func (h *Handler) deleteVersion(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	if err := h.svc.DeleteVersion(r.Context(), id, r.PathValue("version")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---------- зависимости ----------

func (h *Handler) listDependencies(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	ds, err := h.svc.ListDependencies(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	out := []dto.DependencyResponse{}
	for _, d := range ds {
		out = append(out, dto.FromDependency(d))
	}
	return writeJSON(w, http.StatusOK, out)
}

func (h *Handler) addDependency(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	var req dto.DependencyRequest
	if err := decode(r, &req); err != nil {
		return err
	}
	if err := validated(req.Validate()); err != nil {
		return err
	}
	version := r.PathValue("version")
	d, err := h.svc.AddDependency(r.Context(), id, version, req.DependsOnPackageID, req.VersionRange)
	if err != nil {
		return err
	}
	w.Header().Set("Location", fmt.Sprintf("/api/packages/%d/versions/%s/dependencies", id, version))
	return writeJSON(w, http.StatusCreated, dto.FromDependency(d))
}

func (h *Handler) removeDependency(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	depID, err := pathID(r, "depId")
	if err != nil {
		return err
	}
	if err := h.svc.RemoveDependency(r.Context(), id, r.PathValue("version"), depID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (h *Handler) dependencyTree(w http.ResponseWriter, r *http.Request) error {
	id, err := pathID(r, "id")
	if err != nil {
		return err
	}
	tree, err := h.svc.DependencyTree(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	return writeJSON(w, http.StatusOK, dto.FromTree(tree))
}

const swaggerPage = `<!doctype html>
<html lang="ru"><head><meta charset="utf-8"><title>Package Registry API</title>
<link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5.17.14/swagger-ui.css"></head>
<body><div id="ui"></div>
<script src="https://unpkg.com/swagger-ui-dist@5.17.14/swagger-ui-bundle.js"></script>
<script>window.ui = SwaggerUIBundle({url: "/openapi.yaml", dom_id: "#ui"});</script>
</body></html>`

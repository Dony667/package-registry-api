package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"packageregistry/internal/repository"
	"packageregistry/internal/service"
)

func server(t *testing.T) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(New(service.New(repository.NewMemory())).Routes())
	t.Cleanup(s.Close)
	return s
}

func do(t *testing.T, method, url, body string) (*http.Response, map[string]any) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp, out
}

func expect(t *testing.T, resp *http.Response, code int) {
	t.Helper()
	if resp.StatusCode != code {
		t.Fatalf("%s %s: ожидался код %d, получен %d", resp.Request.Method, resp.Request.URL.Path, code, resp.StatusCode)
	}
}

func TestCRUDFlow(t *testing.T) {
	srv := server(t)
	u := srv.URL

	resp, pkg := do(t, "POST", u+"/api/packages", `{"name":"http","license":"MIT"}`)
	expect(t, resp, 201)
	if resp.Header.Get("Location") != "/api/packages/1" {
		t.Fatalf("Location: %q", resp.Header.Get("Location"))
	}
	if pkg["name"] != "http" {
		t.Fatalf("тело ответа: %v", pkg)
	}

	resp, _ = do(t, "GET", u+"/api/packages/1", "")
	expect(t, resp, 200)
	resp, _ = do(t, "PUT", u+"/api/packages/1", `{"name":"http","description":"клиент","license":"Apache-2.0"}`)
	expect(t, resp, 200)

	resp, _ = do(t, "POST", u+"/api/packages/1/versions", `{"version":"1.0.0"}`)
	expect(t, resp, 201)
	resp, _ = do(t, "PATCH", u+"/api/packages/1/versions/1.0.0", `{"yanked":true}`)
	expect(t, resp, 200)

	resp, _ = do(t, "DELETE", u+"/api/packages/1", "")
	expect(t, resp, 204)
	resp, _ = do(t, "GET", u+"/api/packages/1", "")
	expect(t, resp, 404)
}

func TestErrorCodesAndFormat(t *testing.T) {
	srv := server(t)
	u := srv.URL
	do(t, "POST", u+"/api/packages", `{"name":"a"}`)
	do(t, "POST", u+"/api/packages", `{"name":"b"}`)
	do(t, "POST", u+"/api/packages/1/versions", `{"version":"1.0.0"}`)
	do(t, "POST", u+"/api/packages/2/versions", `{"version":"1.0.0"}`)

	// 400: плохое имя, мусорный JSON, неизвестное поле, плохая версия, плохой id
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/packages", `{"name":"Bad Name"}`},
		{"POST", "/api/packages", `не json`},
		{"POST", "/api/packages", `{"name":"x","oops":1}`},
		{"POST", "/api/packages/1/versions", `{"version":"abc"}`},
		{"GET", "/api/packages/abc", ""},
		{"GET", "/api/packages?page=0", ""},
		{"PATCH", "/api/packages/1/versions/1.0.0", `{}`},
	} {
		resp, body := do(t, c.method, srv.URL+c.path, c.body)
		expect(t, resp, 400)
		if resp.Header.Get("Content-Type") != "application/problem+json; charset=utf-8" || body["detail"] == "" || body["status"] != float64(400) {
			t.Fatalf("ошибка не в общем формате: %v", body)
		}
	}

	// 404
	resp, _ := do(t, "GET", u+"/api/packages/999", "")
	expect(t, resp, 404)
	resp, _ = do(t, "GET", u+"/api/packages/1/versions/9.9.9", "")
	expect(t, resp, 404)
	resp, _ = do(t, "GET", u+"/api/unknown", "")
	expect(t, resp, 404)

	// 409: дубликат имени, дубликат версии
	resp, _ = do(t, "POST", u+"/api/packages", `{"name":"a"}`)
	expect(t, resp, 409)
	resp, _ = do(t, "POST", u+"/api/packages/1/versions", `{"version":"1.0.0"}`)
	expect(t, resp, 409)

	// 409: цикл и удаление используемого пакета
	resp, _ = do(t, "POST", u+"/api/packages/1/versions/1.0.0/dependencies", `{"dependsOnPackageId":2,"versionRange":">=1.0.0"}`)
	expect(t, resp, 201)
	resp, _ = do(t, "POST", u+"/api/packages/2/versions/1.0.0/dependencies", `{"dependsOnPackageId":1}`)
	expect(t, resp, 409)
	resp, _ = do(t, "DELETE", u+"/api/packages/2", "")
	expect(t, resp, 409)
	// 400: некорректный диапазон версий
	resp, _ = do(t, "POST", u+"/api/packages/2/versions/1.0.0/dependencies", `{"dependsOnPackageId":1,"versionRange":"xx"}`)
	expect(t, resp, 400)
}

func TestDependencyTreeEndpoint(t *testing.T) {
	srv := server(t)
	u := srv.URL
	do(t, "POST", u+"/api/packages", `{"name":"app"}`)
	do(t, "POST", u+"/api/packages", `{"name":"lib"}`)
	do(t, "POST", u+"/api/packages/1/versions", `{"version":"1.0.0"}`)
	do(t, "POST", u+"/api/packages/2/versions", `{"version":"2.1.0"}`)
	do(t, "POST", u+"/api/packages/1/versions/1.0.0/dependencies", `{"dependsOnPackageId":2,"versionRange":"^2.0.0"}`)

	resp, tree := do(t, "GET", u+"/api/packages/1/versions/1.0.0/dependencies/tree", "")
	expect(t, resp, 200)
	deps := tree["dependencies"].([]any)
	if len(deps) != 1 || deps[0].(map[string]any)["version"] != "2.1.0" {
		t.Fatalf("дерево: %v", tree)
	}
	resp, _ = do(t, "DELETE", u+"/api/packages/1/versions/1.0.0/dependencies/1", "")
	expect(t, resp, 204)
	resp, _ = do(t, "DELETE", u+"/api/packages/1/versions/1.0.0/dependencies/1", "")
	expect(t, resp, 404)
}

func TestSwaggerAndSpec(t *testing.T) {
	srv := server(t)
	for _, p := range []string{"/swagger/", "/openapi.yaml"} {
		resp, _ := do(t, "GET", srv.URL+p, "")
		expect(t, resp, 200)
	}
}

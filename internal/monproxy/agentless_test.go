package monproxy

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

func TestHTTPAgent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Token") != "s3cret" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("X-App", "demo")
		fmt.Fprintf(w, `{"q":"%s","method":"%s"}`, r.URL.Query().Get("q"), r.Method)
	}))
	defer srv.Close()
	params := map[string]any{"url": srv.URL + "/status", "request_method": "POST",
		"headers":      []any{map[string]any{"name": "X-Token", "value": "s3cret"}},
		"query_fields": []any{map[string]any{"name": "q", "value": "x y"}}}
	v, err := runCheck(context.Background(), monitor.CheckRequest{Key: "app.status", Params: params})
	if err != nil || v != `{"q":"x y","method":"POST"}` {
		t.Fatalf("body %q %v", v, err)
	}
	params["retrieve_mode"] = "HEADERS"
	if v, _ := runCheck(context.Background(), monitor.CheckRequest{Key: "app.status", Params: params}); !strings.Contains(v, "X-App: demo") {
		t.Fatalf("headers %q", v)
	}
	delete(params, "headers")
	if _, err := runCheck(context.Background(), monitor.CheckRequest{Key: "app.status", Params: params}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("forbidden: %v", err)
	}
	if !statusOK(204, "200,201-299") || statusOK(404, "200-399") || !statusOK(500, "") {
		t.Fatal("statusOK")
	}
}

func TestScenario(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "s", Value: "1"})
			fmt.Fprint(w, `<input name="csrf" value="tok42">`)
		case "/app":
			if r.URL.Query().Get("csrf") != "tok42" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, "Welcome back")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	step := func(name, path string, extra map[string]any) any {
		m := map[string]any{"name": name, "url": srv.URL + path}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	run := func(steps ...any) monitor.ScenarioResult {
		v, err := runCheck(context.Background(), monitor.CheckRequest{Key: "web.scenario[Login]", Timeout: 10,
			Params: map[string]any{"scenario": map[string]any{"steps": steps}}})
		if err != nil {
			t.Fatal(err)
		}
		var r monitor.ScenarioResult
		if err := json.Unmarshal([]byte(v), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := run(
		step("Login page", "/login", map[string]any{"variables": []any{map[string]any{"name": "{csrf}", "value": `regex:value="([a-z0-9]+)"`}}}),
		step("App", "/app", map[string]any{"query_fields": []any{map[string]any{"name": "csrf", "value": "{csrf}"}}, "required": "Welcome"}),
	)
	if r.Fail != 0 || len(r.Steps) != 2 || r.Steps[1].Code != 200 {
		t.Fatalf("ok run %+v", r)
	}
	r = run(step("Login page", "/login", nil), step("Missing", "/nope", nil), step("Never", "/app", nil))
	if r.Fail != 2 || len(r.Steps) != 2 || !strings.Contains(r.Error, "Missing: antwoord 404") {
		t.Fatalf("failed run %+v", r)
	}
	r = run(step("App", "/app", map[string]any{"status_codes": "200-499", "required": "Welcome"}))
	if r.Fail != 1 || r.Steps[0].Error != "vereiste tekst niet gevonden" {
		t.Fatalf("required %+v", r)
	}
}

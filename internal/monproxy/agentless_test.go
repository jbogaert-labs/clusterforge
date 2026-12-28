package monproxy

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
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

// item reads an HTTP agent item with params.
func item(t *testing.T, params map[string]any) (string, error) {
	t.Helper()
	return runCheck(context.Background(), monitor.CheckRequest{Key: "app.status", Params: params})
}

func TestHTTPAgentStatusAndBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gone" {
			w.WriteHeader(http.StatusNotFound)
		}
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s|%s|%s", r.Method, r.Header.Get("Content-Type"), b)
	}))
	defer srv.Close()
	// Without a list the answer has to be 200; an empty list takes any.
	if _, err := item(t, map[string]any{"url": srv.URL + "/gone"}); err == nil || err.Error() != "antwoord 404, verwacht 200" {
		t.Fatalf("no list: %v", err)
	}
	for _, list := range []string{"", "200, 404", "400-499"} {
		if v, err := item(t, map[string]any{"url": srv.URL + "/gone", "status_codes": list}); err != nil || v != "GET||" {
			t.Fatalf("list %q: %q %v", list, v, err)
		}
	}
	// A body goes out with a content type: the one of the item, else what
	// the body is, else a form.
	for _, tc := range []struct {
		params map[string]any
		want   string
	}{
		{map[string]any{"posts": `{"a":1}`}, `POST|application/json|{"a":1}`},
		{map[string]any{"posts": ` [1]`}, `POST|application/json| [1]`},
		{map[string]any{"posts": "<a/>"}, "POST|application/xml|<a/>"},
		{map[string]any{"posts": "a=1&b=2"}, "POST|application/x-www-form-urlencoded|a=1&b=2"},
		{map[string]any{"posts": "a=1", "post_type": "JSON"}, "POST|application/json|a=1"},
		{map[string]any{"posts": "a=1", "post_type": "XML"}, "POST|application/xml|a=1"},
		{map[string]any{"posts": " "}, "POST|application/x-www-form-urlencoded| "},
		{map[string]any{"posts": `{"a":1}`, "headers": []any{map[string]any{"name": "content-type", "value": "text/plain"}}}, `POST|text/plain|{"a":1}`},
		{map[string]any{}, "POST||"},
	} {
		tc.params["url"], tc.params["request_method"] = srv.URL, "post"
		if v, err := item(t, tc.params); err != nil || v != tc.want {
			t.Fatalf("%v: %q %v, want %q", tc.params, v, err, tc.want)
		}
	}
}

func TestHTTPAgentJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-App", "demo")
		switch r.URL.Path {
		case "/json":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = io.WriteString(w, `{"a": 1, "big": 12345678901234567890}`)
		case "/broken":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"a": `)
		default:
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, `say "hi"`)
		}
	}))
	defer srv.Close()
	get := func(path, retrieve string) map[string]json.RawMessage {
		v, err := item(t, map[string]any{"url": srv.URL + path, "output_format": "json", "retrieve_mode": retrieve})
		if err != nil {
			t.Fatalf("%s %s: %v", path, retrieve, err)
		}
		var out map[string]json.RawMessage
		if err := json.Unmarshal([]byte(v), &out); err != nil {
			t.Fatalf("%s %s: %q is no JSON: %v", path, retrieve, v, err)
		}
		return out
	}
	// The body of an answer that says it is JSON goes in as it is, numbers
	// included; any other body, and JSON that does not read, as text.
	if out := get("/json", ""); string(out["body"]) != `{"a":1,"big":12345678901234567890}` || len(out) != 1 {
		t.Fatalf("json body: %s", out)
	}
	if out := get("/text", "BODY"); string(out["body"]) != `"say \"hi\""` {
		t.Fatalf("text body: %s", out)
	}
	if out := get("/broken", "BODY"); string(out["body"]) != `"{\"a\": "` {
		t.Fatalf("broken body: %s", out)
	}
	var hdr map[string]string
	out := get("/json", "HEADERS")
	if err := json.Unmarshal(out["header"], &hdr); err != nil || hdr["X-App"] != "demo" || hdr["Content-Type"] != "application/json; charset=utf-8" || len(out) != 1 {
		t.Fatalf("headers: %s %v", out, err)
	}
	if out := get("/json", "BOTH"); len(out) != 2 || out["header"] == nil || out["body"] == nil {
		t.Fatalf("both: %s", out)
	}
	// Without the format the answer stays the text it was.
	if v, err := item(t, map[string]any{"url": srv.URL + "/json"}); err != nil || v != `{"a": 1, "big": 12345678901234567890}` {
		t.Fatalf("plain: %q %v", v, err)
	}
}

func TestHTTPAgentCertificate(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "secure") }))
	defer srv.Close()
	// The certificate of the test server is for 127.0.0.1 and example.com,
	// from an authority of its own.
	byIP := srv.URL
	byName := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)
	get := func(url, peer, host string) error {
		params := map[string]any{"url": url}
		if peer != "" {
			params["verify_peer"] = peer
		}
		if host != "" {
			params["verify_host"] = host
		}
		v, err := item(t, params)
		if err == nil && v != "secure" {
			t.Fatalf("%s: %q", url, v)
		}
		return err
	}
	for _, tc := range []struct {
		url, peer, host string
		ok              bool
	}{
		{byIP, "", "", false},       // an item checks both unless it says not to
		{byIP, "YES", "YES", false}, // an authority the proxy does not know
		{byIP, "NO", "NO", true},
		{byName, "NO", "NO", true},
		{byIP, "NO", "YES", true}, // the certificate names the address
		{byName, "NO", "YES", false},
		{byIP, "no", "", true},
		{byName, "NO", "", false},
		{byIP, "YES", "NO", false},
		{byIP, "", "NO", false},
	} {
		err := get(tc.url, tc.peer, tc.host)
		if (err == nil) != tc.ok {
			t.Fatalf("%s peer %q host %q: %v", tc.url, tc.peer, tc.host, err)
		}
		if err != nil && !strings.Contains(err.Error(), "certificate") {
			t.Fatalf("%s peer %q host %q: no word on the certificate: %v", tc.url, tc.peer, tc.host, err)
		}
	}
	// With the authority known, the half that is asked decides.
	tlsRoots = x509.NewCertPool()
	tlsRoots.AddCert(srv.Certificate())
	defer func() { tlsRoots = nil }()
	if err := get(byName, "YES", "NO"); err != nil {
		t.Fatalf("known authority, name not asked: %v", err)
	}
	if err := get(byIP, "YES", "NO"); err != nil {
		t.Fatalf("known authority: %v", err)
	}
}

func TestHTTPAgentProxy(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user := ""
		if raw, ok := strings.CutPrefix(r.Header.Get("Proxy-Authorization"), "Basic "); ok {
			b, _ := base64.StdEncoding.DecodeString(raw)
			user = string(b)
		}
		fmt.Fprintf(w, "via proxy %s as %q", r.URL.String(), user)
	}))
	defer proxy.Close()
	host := strings.TrimPrefix(proxy.URL, "http://")
	for _, tc := range []struct{ proxy, want string }{
		{"http://jan:g%40heim@" + host, `via proxy http://app.example.com/status as "jan:g@heim"`},
		{host, `via proxy http://app.example.com/status as ""`},
		{" " + host + " ", `via proxy http://app.example.com/status as ""`},
	} {
		if v, err := item(t, map[string]any{"url": "http://app.example.com/status", "http_proxy": tc.proxy}); err != nil || v != tc.want {
			t.Fatalf("%s: %q %v", tc.proxy, v, err)
		}
	}
	// A proxy that cannot be used says so without its address: a password
	// can be part of it.
	for _, bad := range []string{"ftp://jan:geheim@proxy.example.com", "http://jan:geheim@", "http://jan:geheim@proxy.example.com:port"} {
		_, err := item(t, map[string]any{"url": "http://app.example.com/status", "http_proxy": bad})
		if err == nil || strings.Contains(err.Error(), "geheim") || strings.Contains(err.Error(), "example.com") {
			t.Fatalf("%s: %v", bad, err)
		}
	}
	for raw, want := range map[string]string{
		"proxy.example.com":                 "http://proxy.example.com:1080",
		"proxy.example.com:3128":            "http://proxy.example.com:3128",
		"https://proxy.example.com":         "https://proxy.example.com:1080",
		"socks5://jan@proxy.example.com":    "socks5://jan@proxy.example.com:1080",
		"socks5h://[2001:db8::1]":           "socks5h://[2001:db8::1]:1080",
		"http://jan:pw@proxy.example.com:8": "http://jan:pw@proxy.example.com:8",
	} {
		if u, err := proxyURL(raw); err != nil || u.String() != want {
			t.Fatalf("%s: %v %v, want %s", raw, u, err, want)
		}
	}
}

// A scenario that signs in as a visitor does: a form posted with its
// fields encoded, the cookie of the site kept from step to step and over
// a redirect.
func TestScenarioSignsIn(t *testing.T) {
	const password = "p&ss w+rd=1"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := ""
		if c, err := r.Cookie("session"); err == nil {
			session = c.Value
		}
		switch r.URL.Path {
		case "/form":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "guest", Path: "/"})
			fmt.Fprint(w, `<input name="csrf" value="tok42">`)
		case "/login":
			if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || session != "guest" ||
				r.PostFormValue("user") != "jan" || r.PostFormValue("password") != password || r.PostFormValue("csrf") != "tok42" {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "jan", Path: "/"})
			http.Redirect(w, r, "/home", http.StatusSeeOther)
		case "/home", "/account":
			if session != "jan" {
				http.Error(w, "sign in first", http.StatusUnauthorized)
				return
			}
			fmt.Fprintf(w, "Welcome %s at %s", session, r.URL.Path)
		case "/echo":
			fmt.Fprintf(w, "who=%s", r.URL.Query().Get("who"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	run := func(params map[string]any, steps ...any) monitor.ScenarioResult {
		if params == nil {
			params = map[string]any{}
		}
		params["scenario"] = map[string]any{"steps": steps}
		v, err := runCheck(context.Background(), monitor.CheckRequest{Key: "web.scenario[Login]", Timeout: 10, Params: params})
		if err != nil {
			t.Fatal(err)
		}
		var r monitor.ScenarioResult
		if err := json.Unmarshal([]byte(v), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	field := func(name, value string) any { return map[string]any{"name": name, "value": value} }
	form := map[string]any{"name": "Form", "url": srv.URL + "/form", "variables": []any{field("{csrf}", `regex:value="([a-z0-9]+)"`)}}
	login := map[string]any{"name": "Login", "url": srv.URL + "/login", "required": "Welcome jan at /home",
		"post_fields": []any{field("user", "jan"), field("password", password), field("csrf", "{csrf}")}}
	account := map[string]any{"name": "Account", "url": srv.URL + "/account", "required": "Welcome jan"}
	if r := run(nil, form, login, account); r.Fail != 0 || len(r.Steps) != 3 || r.Steps[1].Code != 200 {
		t.Fatalf("sign-in: %+v", r)
	}
	// The same body as text the scenario wrote itself is posted as it is.
	raw := map[string]any{"name": "Login", "url": srv.URL + "/login", "status_codes": "303", "follow_redirects": "NO",
		"posts": "user=jan&csrf={csrf}&password=p%26ss+w%2Brd%3D1"}
	if r := run(nil, form, raw, account); r.Fail != 0 || r.Steps[1].Code != http.StatusSeeOther {
		t.Fatalf("raw post: %+v", r)
	}
	// A step that retrieves the headers finds its text and its variables
	// in them.
	headers := map[string]any{"name": "Headers", "url": srv.URL + "/form", "retrieve_mode": "HEADERS", "required": "Set-Cookie: session=guest",
		"variables": []any{field("{who}", "regex:session=([a-z]+)")}}
	body := map[string]any{"name": "Body", "url": srv.URL + "/form", "required": "Set-Cookie"}
	echo := map[string]any{"name": "Echo", "url": srv.URL + "/echo", "required": "^who=guest$", "query_fields": []any{field("who", "{who}")}}
	if r := run(nil, headers, echo, body); r.Fail != 3 || r.Steps[2].Error != "vereiste tekst niet gevonden" {
		t.Fatalf("headers: %+v", r)
	}
	// Each run starts without cookies.
	if r := run(nil, account); r.Fail != 1 || !strings.Contains(r.Error, "antwoord 401") {
		t.Fatalf("a run without its sign-in: %+v", r)
	}
	// A step takes 200 without a list of its own and any answer with an
	// empty one.
	if r := run(nil, map[string]any{"name": "Any", "url": srv.URL + "/account", "status_codes": ""}); r.Fail != 0 || r.Steps[0].Code != http.StatusUnauthorized {
		t.Fatalf("empty list: %+v", r)
	}
	// What the scenario signs in with goes with every step.
	basic := newAuthServer(t, "BASIC", "jan", "geheim")
	creds := map[string]any{"authtype": "BASIC", "username": "jan", "password": "geheim"}
	one, two := map[string]any{"name": "One", "url": basic.URL + "/a"}, map[string]any{"name": "Two", "url": basic.URL + "/b", "required": "welcome GET"}
	if r := run(creds, one, two); r.Fail != 0 || len(r.Steps) != 2 {
		t.Fatalf("scenario with a sign-in: %+v", r)
	}
	if r := run(nil, one, two); r.Fail != 1 {
		t.Fatalf("scenario without its sign-in: %+v", r)
	}
}

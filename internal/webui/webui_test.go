package webui

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestResolve(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":             {Data: []byte("home")},
		"login.html":             {Data: []byte("login")},
		"instellingen.html":      {Data: []byte("settings")},
		"instellingen/x.txt":     {Data: []byte("rsc")},
		"docs/index.html":        {Data: []byte("docs")},
		"_next/static/app.js":    {Data: []byte("js")},
		"leeg/alleen-een-map.md": {Data: []byte("")},
	}
	cases := map[string]string{
		"":                    "index.html",
		".":                   "index.html",
		"login":               "login.html",
		"instellingen":        "instellingen.html",
		"instellingen/x.txt":  "instellingen/x.txt",
		"docs":                "docs/index.html",
		"_next/static/app.js": "_next/static/app.js",
		"leeg":                "",
		"bestaat-niet":        "",
	}
	for in, want := range cases {
		if got := resolve(fsys, in); got != want {
			t.Errorf("resolve(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestGzip(t *testing.T) {
	big := strings.Repeat("console.log('ClusterForge');\n", 200)
	fsys := fstest.MapFS{
		"index.html":            {Data: []byte("<!doctype html><title>x</title>")},
		"_next/static/app.js":   {Data: []byte(big)},
		"_next/static/small.js": {Data: []byte("x")},
		"logo.png":              {Data: []byte(strings.Repeat("p", 4096))},
	}
	h := handler(fsys)
	get := func(p, enc string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		if enc != "" {
			req.Header.Set("Accept-Encoding", enc)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	rec := get("/_next/static/app.js", "gzip, deflate, br")
	if rec.Header().Get("Content-Encoding") != "gzip" || !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("headers: %v", rec.Header())
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(zr); string(b) != big {
		t.Fatal("body differs")
	}
	for _, tc := range []struct{ path, enc string }{
		{"/_next/static/app.js", ""},
		{"/_next/static/app.js", "gzip;q=0"},
		{"/_next/static/small.js", "gzip"},
		{"/logo.png", "gzip"},
	} {
		rec := get(tc.path, tc.enc)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != "" {
			t.Fatalf("%s %q: %d %v", tc.path, tc.enc, rec.Code, rec.Header())
		}
	}
}

func TestNotModified(t *testing.T) {
	page := "<!doctype html><title>x</title>" + strings.Repeat("<p>ClusterForge</p>", 200)
	h := handler(fstest.MapFS{
		"index.html": {Data: []byte(page)},
		"login.html": {Data: []byte("<!doctype html><title>login</title>")},
	})
	get := func(p, enc, tag string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Header.Set("Accept-Encoding", enc)
		if tag != "" {
			req.Header.Set("If-None-Match", tag)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	seen := map[string]bool{}
	for _, tc := range []struct{ path, enc string }{{"/", "gzip"}, {"/", ""}, {"/login", "gzip"}} {
		tag := get(tc.path, tc.enc, "").Header().Get("ETag")
		if tag == "" || seen[tag] {
			t.Fatalf("%s %q: tag %q is empty or used twice", tc.path, tc.enc, tag)
		}
		seen[tag] = true
		for _, sent := range []string{tag, `"old", W/` + tag} {
			rec := get(tc.path, tc.enc, sent)
			if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 || rec.Header().Get("ETag") != tag ||
				rec.Header().Get("Content-Security-Policy") == "" {
				t.Fatalf("%s %q with %s: %d, %d bytes, %v", tc.path, tc.enc, sent, rec.Code, rec.Body.Len(), rec.Header())
			}
		}
		if rec := get(tc.path, tc.enc, `"old"`); rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("%s %q with an old tag: %d", tc.path, tc.enc, rec.Code)
		}
	}
}

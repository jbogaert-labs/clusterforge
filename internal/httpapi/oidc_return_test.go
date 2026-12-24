package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Na het aanmelden via Authentik gaat de browser alleen naar een pagina van
// ClusterForge, ook als het terugpad een tab, een regeleinde of een
// backslash bevat: die leest een browser anders dan Go.
func TestSafeReturn(t *testing.T) {
	for in, want := range map[string]string{
		"/":                              "/",
		"/nodes":                         "/nodes",
		"/nodes/":                        "/nodes/",
		"/clusters/detail?id=1&tab=x":    "/clusters/detail?id=1&tab=x",
		`/logboek?q=a\b//c`:              `/logboek?q=a\b//c`,
		"":                               "/",
		"nodes":                          "/",
		"https://evil.example.com/":      "/",
		"//evil.example.com":             "/",
		"///evil.example.com":            "/",
		`/\evil.example.com`:             "/",
		"/\t/evil.example.com":           "/",
		"/\n/evil.example.com":           "/",
		"/\r\\evil.example.com":          "/",
		"/.//evil.example.com":           "/",
		"/a/..//evil.example.com":        "/",
		`/x\..\\evil.example.com`:        "/",
		"/login?terug=/nodes":            "/",
		"/%6cogin":                       "/",
		"/api/v1/auth/oidc/start":        "/",
		"/./api/v1/auth/oidc/start":      "/",
		"javascript:alert(document.URL)": "/",
	} {
		got := safeReturn(in)
		if got != want {
			t.Errorf("safeReturn(%q) = %q, wil %q", in, got, want)
			continue
		}
		w := httptest.NewRecorder()
		http.Redirect(w, httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback", nil), got, http.StatusFound)
		if loc := w.Header().Get("Location"); loc != want {
			t.Errorf("Location bij %q is %q, wil %q", in, loc, want)
		}
	}
}

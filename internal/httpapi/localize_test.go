package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLocalizeTranslatesJSONForEnglish(t *testing.T) {
	h := localize(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "node niet gevonden")
	}))
	for _, tc := range []struct{ lang, want string }{
		{"en", `"message":"node not found"`},
		{"nl", `"message":"node niet gevonden"`},
		{"", `"message":"node niet gevonden"`},
	} {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/x", nil)
		if tc.lang != "" {
			req.Header.Set(localeHeader, tc.lang)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s: status %d", tc.lang, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), tc.want) || !strings.Contains(rec.Body.String(), `"code":"not_found"`) {
			t.Fatalf("%s: body %s", tc.lang, rec.Body.String())
		}
	}
}

func TestLocalizeKeepsIdentifiersAndNonJSON(t *testing.T) {
	h := localize(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/txt" {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("node niet gevonden"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "niet", "n": 12345678901234567, "list": []any{"node niet gevonden"}})
	}))
	req := httptest.NewRequest(http.MethodGet, "/json", nil)
	req.Header.Set(localeHeader, "en")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	b := rec.Body.String()
	if !strings.Contains(b, `"status":"niet"`) || !strings.Contains(b, "12345678901234567") || !strings.Contains(b, `"node not found"`) {
		t.Fatalf("json: %s", b)
	}
	req = httptest.NewRequest(http.MethodGet, "/txt", nil)
	req.Header.Set(localeHeader, "en")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Body.String() != "node niet gevonden" {
		t.Fatalf("tekst moet ongewijzigd: %s", rec.Body.String())
	}
}

package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecurityTxt(t *testing.T) {
	now := time.Date(2026, 12, 20, 16, 0, 0, 0, time.UTC)
	rec := httptest.NewRecorder()
	securityTxt(func() time.Time { return now })(rec, httptest.NewRequest(http.MethodGet, "/.well-known/security.txt", nil))
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("status %d, type %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Contact: https://github.com/jbogaert-labs/clusterforge/security/advisories/new\n",
		"Expires: 2027-06-18T16:00:00Z\n",
		"Policy: https://",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in\n%s", want, body)
		}
	}
	// RFC 9116: Expires must be less than a year away.
	for _, line := range strings.Split(body, "\n") {
		if v, ok := strings.CutPrefix(line, "Expires: "); ok {
			exp, err := time.Parse(time.RFC3339, v)
			if err != nil || !exp.After(now) || exp.Sub(now) >= 365*24*time.Hour {
				t.Errorf("Expires %q", v)
			}
		}
	}
}

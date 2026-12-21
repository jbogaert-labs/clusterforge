package httpapi

import (
	"net/http/httptest"
	"testing"
)

// TestLogPathHidesMoveKey: the one-time key of a move never reaches the
// request log (security review CF-08).
func TestLogPathHidesMoveKey(t *testing.T) {
	for path, want := range map[string]string{
		"/selfexport/" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef" + "/dump": "/selfexport/[redacted]/dump",
		"/selfexport/meta": "/selfexport/meta",
		"/api/v1/health":   "/api/v1/health",
	} {
		if got := logPath(httptest.NewRequest("GET", path, nil)); got != want {
			t.Errorf("logPath(%s) = %s, want %s", path, got, want)
		}
	}
}

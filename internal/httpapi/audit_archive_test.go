package httpapi

import (
	"net/http"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestAuditArchive: een beheerder zet de bewaartermijn; te kort wordt
// geweigerd; een kijker mag niets; een maand zonder archief is 404.
func TestAuditArchive(t *testing.T) {
	e, c := adminClient(t)
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	viewer := e.client()
	if s, _, _ := viewer.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	var a struct {
		KeepMonths int   `json:"keep_months"`
		MinMonths  int   `json:"min_months"`
		Events     int64 `json:"events"`
		Months     []any `json:"months"`
	}
	// A new installation archives after 12 months.
	if s := c.do("GET", "/api/v1/audit/archive", nil, &a); s != http.StatusOK || a.KeepMonths != 12 || a.MinMonths != 12 || a.Months == nil {
		t.Fatalf("standaard: %d %+v", s, a)
	}
	if s := viewer.do("GET", "/api/v1/audit/archive", nil, nil); s != http.StatusForbidden {
		t.Fatalf("kijker: %d", s)
	}
	if s := c.do("PUT", "/api/v1/audit/archive", map[string]any{"keep_months": 3}, nil); s != http.StatusBadRequest {
		t.Fatalf("3 maanden: %d", s)
	}
	if s := c.do("PUT", "/api/v1/audit/archive", map[string]any{"keep_months": 24}, &a); s != http.StatusOK || a.KeepMonths != 24 {
		t.Fatalf("24 maanden: %d %+v", s, a)
	}
	if s := c.do("GET", "/api/v1/audit/archive/2020-01", nil, nil); s != http.StatusNotFound {
		t.Fatalf("download: %d", s)
	}
	if s := c.do("GET", "/api/v1/audit/archive/januari", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("slechte maand: %d", s)
	}
}

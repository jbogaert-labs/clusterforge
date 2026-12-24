package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestCrowdSecListAddress: the address of an own blocklist often holds the
// key of a subscription, in the path or as a parameter. Only an
// administrator reads it back; errors and the log never have it.
func TestCrowdSecListAddress(t *testing.T) {
	e, c := adminClient(t)
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}

	// Nothing listens there, so fetching it fails at once.
	const address = "https://127.0.0.1:1/exports/sleutel-in-pad/recent.txt?key=sleutel-in-vraag"
	var list struct {
		ID string `json:"id"`
	}
	if s := c.do("POST", "/api/v1/crowdsec/lists", map[string]any{"source": "custom", "url": address, "name": "Betaalde lijst"}, &list); s != http.StatusCreated {
		t.Fatalf("lijst toevoegen: %d", s)
	}
	if s := c.do("POST", "/api/v1/crowdsec/lists/"+list.ID+"/refresh", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("lijst ophalen: %d", s)
	}

	_, _, body := v.get("/api/v1/crowdsec/lists")
	if !strings.Contains(body, "Betaalde lijst") || !strings.Contains(body, "https://127.0.0.1:1/…") || !strings.Contains(body, "connection refused") {
		t.Errorf("kijker mist de lijst: %s", body)
	}
	if strings.Contains(body, "sleutel-in") {
		t.Errorf("kijker leest de sleutel: %s", body)
	}
	if _, _, body := c.get("/api/v1/crowdsec/lists"); strings.Count(body, "sleutel-in-pad") != 1 {
		t.Errorf("beheerder hoort alleen het adres te zien: %s", body)
	}
	var logged int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM events WHERE payload::text LIKE '%sleutel-in%'`).Scan(&logged); err != nil || logged != 0 {
		t.Errorf("de sleutel staat %d keer in het logboek (%v)", logged, err)
	}
}

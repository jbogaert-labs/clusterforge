package httpapi

import (
	"net/http"
	"testing"
)

// TestSecurityUpdatesAPI: de pagina Beveiligingsupdates (plugin, 13/12).
func TestSecurityUpdatesAPI(t *testing.T) {
	_, c := adminClient(t)
	var ov struct {
		Settings struct {
			KEVNow      bool `json:"kev_now"`
			DockerMedia bool `json:"docker_media"`
		} `json:"settings"`
		Groups    []any `json:"groups"`
		Proposals []any `json:"proposals"`
	}
	if s := c.do("GET", "/api/v1/security/updates", nil, &ov); s != http.StatusOK || !ov.Settings.KEVNow || !ov.Settings.DockerMedia || ov.Groups == nil || ov.Proposals == nil {
		t.Fatalf("overzicht: %d %+v", s, ov)
	}
	if s := c.do("PUT", "/api/v1/security/updates", map[string]any{"kev_now": false, "docker_media": true}, &ov); s != http.StatusOK || ov.Settings.KEVNow {
		t.Fatalf("bewaren: %d %+v", s, ov)
	}
	if s := c.do("POST", "/api/v1/security/updates/run", map[string]any{"group": "cluster:onbekend"}, nil); s != http.StatusBadRequest {
		t.Fatalf("onbekende groep: %d", s)
	}
	// Met de plugin uit is de API weg.
	if s := c.do("PUT", "/api/v1/plugins/beveiligingsupdates", map[string]any{"enabled": false}, nil); s != http.StatusOK {
		t.Fatalf("plugin uit: %d", s)
	}
	if s := c.do("GET", "/api/v1/security/updates", nil, nil); s != http.StatusNotFound {
		t.Fatalf("plugin uit, API: %d", s)
	}
}

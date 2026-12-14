package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestLokaleAIPlugin (Jonas 13/12): de plugin lokale-ai staat standaard uit.
// Dan is de template weg uit de lijst, weigert een uitrol ermee en bestaat
// de API niet. Aan: de template staat erbij en een geheim komt nooit terug,
// alleen de laatste 4 tekens.
func TestLokaleAIPlugin(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	names := func() string {
		var tpls struct {
			Items []struct {
				Name string `json:"name"`
			} `json:"items"`
		}
		if s := c.do("GET", "/api/v1/templates", nil, &tpls); s != http.StatusOK {
			t.Fatalf("templates: %d", s)
		}
		var out []string
		for _, tp := range tpls.Items {
			out = append(out, tp.Name)
		}
		return strings.Join(out, ",")
	}
	if strings.Contains(names(), "lokale-ai") {
		t.Fatal("plugin uit: geen template lokale-ai")
	}
	var off aiErr
	if s := c.do("GET", "/api/v1/lokale-ai", nil, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("API met de plugin uit: %d %+v", s, off)
	}
	if s := c.do("POST", "/api/v1/deployments/plan", map[string]any{"template": "lokale-ai", "params": map[string]any{}}, &off); s != http.StatusNotFound || off.Error != "plugin_off" {
		t.Fatalf("plan met de plugin uit: %d %+v", s, off)
	}

	if s := c.do("PUT", "/api/v1/plugins/lokale-ai", map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin aan: %d", s)
	}
	if err := e.api.plugins.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(names(), "lokale-ai") {
		t.Fatal("plugin aan: template lokale-ai")
	}

	var id string
	if err := e.pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name, template_version, spec)
		VALUES ('lokale-ai', 'Lokale AI', 'generic', 'prod', 'lokale-ai', '1.0.0', '{"params":{"lai_version":"0.2.3"}}') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	var bad aiErr
	if s := c.do("PUT", "/api/v1/lokale-ai/clusters/"+id+"/secrets/FREESOUND_API_KEY", map[string]any{"value": "x12345678"}, &bad); s != http.StatusBadRequest {
		t.Fatalf("ongeldige naam: %d %+v", s, bad)
	}
	if s := c.do("PUT", "/api/v1/lokale-ai/clusters/"+id+"/secrets/LAI_OIDC_CLIENT_SECRET", map[string]any{"value": "geheime-sleutel-WXYZ"}, nil); s != http.StatusNoContent {
		t.Fatalf("geheim zetten: %d", s)
	}
	var raw json.RawMessage
	var quoteErr aiErr
	if s := c.do("PUT", "/api/v1/lokale-ai/clusters/"+id+"/secrets/LAI_OIDC_CLIENT_SECRET", map[string]any{"value": `met"quote1`}, &quoteErr); s != http.StatusBadRequest {
		t.Fatalf("waarde met aanhalingsteken: %d %+v", s, quoteErr)
	}
	if s := c.do("GET", "/api/v1/lokale-ai", nil, &raw); s != http.StatusOK || !strings.Contains(string(raw), `"last4":"WXYZ"`) || strings.Contains(string(raw), "geheime-sleutel") {
		t.Fatalf("lijst: %d %s", s, raw)
	}
	if s := c.do("DELETE", "/api/v1/lokale-ai/clusters/"+id+"/secrets/LAI_OIDC_CLIENT_SECRET", nil, nil); s != http.StatusNoContent {
		t.Fatalf("weghalen: %d", s)
	}
}

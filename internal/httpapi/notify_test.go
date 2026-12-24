package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

type testNotify struct {
	Channels []struct {
		ID, Kind, Name, Target string
		Recent                 []struct {
			OK   bool `json:"ok"`
			Test bool `json:"test"`
		} `json:"recent"`
	} `json:"channels"`
	Rules struct {
		Incidents string `json:"incidents"`
		Link      string `json:"link"`
	} `json:"rules"`
	Available        bool `json:"available"`
	CrowdsecChannels int  `json:"crowdsec_channels"`
}

// TestNotifySettings: een beheerder bewaart kanalen en regels, neemt de
// kanalen van CrowdSec over en stuurt een testmelding; een kijker leest.
func TestNotifySettings(t *testing.T) {
	e, c := adminClient(t)
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	viewer := e.client()
	if s, _, _ := viewer.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	hits := 0
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer hook.Close()

	var n testNotify
	if s := viewer.do("GET", "/api/v1/notify", nil, &n); s != http.StatusOK || n.Rules.Incidents != "high" || !n.Available || len(n.Channels) != 0 {
		t.Fatalf("standaard: %d %+v", s, n)
	}
	rules := map[string]any{"incidents": "critical", "resolved": true, "lab": false, "failures": true, "certificates": true,
		"quiet_from": 0, "quiet_to": 0, "link": "https://cf.example.be"}
	in := map[string]any{"channels": []map[string]any{{"kind": "webhook", "name": "hook", "url": hook.URL}}, "rules": rules}
	if s := viewer.do("PUT", "/api/v1/notify", in, nil); s != http.StatusForbidden {
		t.Fatalf("kijker mag bewaren: %d", s)
	}
	if s := c.do("POST", "/api/v1/notify/test", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("test zonder kanaal: %d", s)
	}
	if s := c.do("PUT", "/api/v1/notify", in, &n); s != http.StatusOK || len(n.Channels) != 1 || n.Rules.Incidents != "critical" {
		t.Fatalf("bewaren: %d %+v", s, n)
	}
	var res struct {
		Results map[string]string `json:"results"`
	}
	if s := c.do("POST", "/api/v1/notify/test", nil, &res); s != http.StatusOK || res.Results["hook"] != "" || hits != 1 {
		t.Fatalf("test: %d %+v %d", s, res, hits)
	}
	// Backlog 37: dag- en weekoverzicht meteen sturen, ook met de regel uit.
	for i, kind := range []string{"daily", "weekly"} {
		if s := viewer.do("POST", "/api/v1/notify/send-now", map[string]any{"kind": kind}, nil); s != http.StatusForbidden {
			t.Fatalf("kijker stuurt %s: %d", kind, s)
		}
		if s := c.do("POST", "/api/v1/notify/send-now", map[string]any{"kind": kind}, &res); s != http.StatusOK || res.Results["hook"] != "" || hits != 2+i {
			t.Fatalf("%s nu sturen: %d %+v %d", kind, s, res, hits)
		}
	}
	if s := c.do("POST", "/api/v1/notify/send-now", map[string]any{"kind": "maandelijks"}, nil); s != http.StatusBadRequest {
		t.Fatalf("onbekend: %d", s)
	}

	// Een kanaal bij CrowdSec overnemen.
	cs := map[string]any{"channels": []map[string]any{{"kind": "ntfy", "name": "gsm", "url": "https://ntfy.sh/geheim"}},
		"auto_block": true, "new_alerts": false, "alert_burst": 25, "node_problems": true, "list_problems": true, "manual_bans": false}
	if s := c.do("PUT", "/api/v1/crowdsec/notify", cs, nil); s != http.StatusOK {
		t.Fatalf("crowdsec: %d", s)
	}
	c.do("GET", "/api/v1/notify", nil, &n)
	if n.CrowdsecChannels != 1 {
		t.Fatalf("crowdsec-kanalen: %+v", n)
	}
	// Backlog 262: de laatste afleveringen (overzichten en test), nieuwste eerst.
	if r := n.Channels[0].Recent; len(r) != 3 || !r[0].OK || r[0].Test || !r[2].Test {
		t.Fatalf("laatste afleveringen: %+v", r)
	}
	in["channels"] = []map[string]any{{"id": n.Channels[0].ID, "kind": "webhook", "name": "hook"}}
	in["from_crowdsec"] = true
	if s := c.do("PUT", "/api/v1/notify", in, &n); s != http.StatusOK || len(n.Channels) != 2 || n.Channels[1].Name != "gsm" || n.Channels[1].Target != "ntfy.sh/geh…" {
		t.Fatalf("overnemen: %d %+v", s, n)
	}
	// Nog eens overnemen geeft geen dubbel kanaal.
	in["channels"] = []map[string]any{{"id": n.Channels[0].ID, "kind": "webhook", "name": "hook"}, {"id": n.Channels[1].ID, "kind": "ntfy", "name": "gsm"}}
	if s := c.do("PUT", "/api/v1/notify", in, &n); s != http.StatusOK || len(n.Channels) != 2 {
		t.Fatalf("dubbel: %d %+v", s, n)
	}
}

// TestNotifyAddressHidden: het adres van een kanaal is vaak het geheim. Een
// kijker leest dat een aflevering mislukte, maar nergens waar ze heen ging.
func TestNotifyAddressHidden(t *testing.T) {
	e, c := adminClient(t)
	hook := httptest.NewServer(http.NotFoundHandler())
	hook.Close()
	in := map[string]any{"rules": map[string]any{"incidents": "critical"}, "channels": []map[string]any{
		{"kind": "slack", "name": "team", "url": hook.URL + "/services/geheim"},
		{"kind": "webhook", "name": "huis", "url": hook.URL + "/api/webhook/geheim?key=geheim"},
	}}
	if s := c.do("PUT", "/api/v1/notify", in, nil); s != http.StatusOK {
		t.Fatalf("bewaren: %d", s)
	}
	for range notifyFailAfter {
		if s := c.do("POST", "/api/v1/notify/test", nil, nil); s != http.StatusOK {
			t.Fatalf("test: %d", s)
		}
	}
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	viewer := e.client()
	if s, _, _ := viewer.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	for path, want := range map[string]string{"/api/v1/notify": "refused", "/api/v1/attention": "notify-channel-failing"} {
		s, _, body := viewer.get(path)
		if s != http.StatusOK || !strings.Contains(body, want) {
			t.Fatalf("%s: %d %s", path, s, body)
		}
		if strings.Contains(body, "geheim") {
			t.Errorf("%s toont het adres van een kanaal: %s", path, body)
		}
	}
}

package publish

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// 22/12: films stopten na een pauze, omdat nginx de verbinding na 60
// seconden stilte sluit. De mediahost krijgt send_timeout standaard mee en
// wat er met de hand in Advanced staat, blijft.
func TestAppLinesKeepManualLines(t *testing.T) {
	media, other := uuid.New(), uuid.New()
	clusters := []clusterRow{
		{ID: media, Template: "media-platform", VIPs: []vipRow{{Address: "10.42.0.10"}}},
		{ID: other, Template: "homepage", VIPs: []vipRow{{Address: "10.42.0.20"}}},
	}
	nodes := []nodeRow{{ID: uuid.New(), ClusterID: &media, PrimaryIP: "10.42.0.11"}, {ID: uuid.New(), ClusterID: &other, PrimaryIP: "10.42.0.21"}}
	block := appBegin + "\nsend_timeout 4h;\n" + appEnd
	manual := "client_max_body_size 0;\nproxy_read_timeout 1h;"

	for _, c := range []struct {
		host string
		port int
		want bool
	}{{"10.42.0.10", 80, true}, {"10.42.0.11", 80, true}, {"10.42.0.10", 8080, false}, {"10.42.0.20", 80, false}, {"", 80, false}} {
		if got := len(appLines(clusters, nodes, c.host, c.port)) > 0; got != c.want {
			t.Errorf("%s:%d: %v", c.host, c.port, got)
		}
	}

	// Nieuw, achter Authentik: ook de Advanced van na Authentik.
	ph := &PlannedHost{Protect: true, Body: map[string]any{"forward_host": "10.42.0.10", "forward_port": 80, "advanced_config": ""}}
	if !planAppLines(ph, NPMHost{}, clusters, nodes) || ph.Body["advanced_config"] != block || ph.Advanced != block {
		t.Errorf("nieuw: %+v", ph)
	}

	h := NPMHost{ID: 5, ForwardHost: "10.42.0.10", ForwardPort: 80, AdvancedConfig: manual}
	// Een andere wijziging brengt het blok mee; terugdraaien kent het oude.
	ph = &PlannedHost{HostID: 5, Body: map[string]any{"http2_support": true}}
	if !planAppLines(ph, h, clusters, nodes) || ph.Body["advanced_config"] != block+"\n\n"+manual || ph.Old["advanced_config"] != manual {
		t.Errorf("wijziging: %+v", ph)
	}
	// Nog eens: niets te doen.
	h.AdvancedConfig = block + "\n\n" + manual
	ph = &PlannedHost{HostID: 5, Body: map[string]any{"http2_support": true}}
	if planAppLines(ph, h, clusters, nodes); ph.Body["advanced_config"] != nil {
		t.Errorf("niet idempotent: %+v", ph)
	}
	// De eigen Advanced bewerken laat het blok staan en toont het niet.
	if own := ownAdvanced(h.AdvancedConfig); own != manual {
		t.Errorf("eigen Advanced: %q", own)
	}
	if got, err := keepSnippet(h.AdvancedConfig, "add_header X 1;"); err != nil || got != block+"\n\nadd_header X 1;" {
		t.Errorf("bewerken: %v %q", err, got)
	}
	if _, err := keepSnippet("", block); err == nil {
		t.Error("het blok hoort niet in de eigen Advanced")
	}
	// Forward auth, thema, open paden en terugval laten blok en regels staan.
	adv, err := withSnippet(h.AdvancedConfig, "http://ak:9000")
	if err != nil {
		t.Fatal(err)
	}
	adv = decorate(adv, []string{"/api"}, &Fallback{Scheme: "http", Host: "10.42.0.30", Port: 80})
	for _, x := range []string{adv, withoutSnippet(decorate(adv, nil, nil))} {
		if appBlock(x) != block || ownAdvanced(x) != manual {
			t.Errorf("sync:\n%s", x)
		}
	}
	th := Theme{CSSDefault: "https://css.example.com/{naam}.css"}
	themed, _, ok := th.themedAdvanced(h.AdvancedConfig, 5, "media.example.com", false, "")
	if !ok || appBlock(themed) != block || ownAdvanced(themed) != manual {
		t.Errorf("thema:\n%s", themed)
	}
	if again, _, _ := th.themedAdvanced(themed, 5, "media.example.com", false, ""); again != themed {
		t.Errorf("thema niet idempotent:\n%s", again)
	}

	// Een eigen waarde gaat voor: twee keer weigert nginx. Een commentaar of
	// proxy_send_timeout telt niet.
	for adv, want := range map[string]bool{
		"send_timeout 1h;": false, "location /x {\n    send_timeout 10m;\n}": false,
		"# send_timeout 1h;": true, "proxy_send_timeout 1h;": true,
	} {
		got := withAppLines(adv, []string{"send_timeout 4h;"})
		if (appBlock(got) != "") != want || ownAdvanced(got) != adv {
			t.Errorf("%q: %q", adv, got)
		}
	}
	// Zet iemand er later zelf een naast het blok, dan gaat het blok weg.
	if got := withAppLines(block+"\n\nsend_timeout 1h;", []string{"send_timeout 4h;"}); got != "send_timeout 1h;" {
		t.Errorf("dubbel: %q", got)
	}

	// Verhuist de naam naar een andere app, dan gaat alleen het blok weg.
	ph = &PlannedHost{HostID: 5, Body: map[string]any{"forward_host": "10.42.0.20"}}
	if planAppLines(ph, h, clusters, nodes); ph.Body["advanced_config"] != manual {
		t.Errorf("verhuisd: %+v", ph)
	}
	// Kent ClusterForge het cluster even niet, dan blijft het.
	ph = &PlannedHost{HostID: 5, Body: map[string]any{"advanced_config": manual}}
	if planAppLines(ph, h, nil, nil); ph.Body["advanced_config"] != h.AdvancedConfig {
		t.Errorf("onbekend cluster: %+v", ph)
	}
}

func TestBuildScanAppLines(t *testing.T) {
	ov := &Overview{
		Hosts:    []HostView{{ID: 1, Domains: []string{"media.example.com"}, Enabled: true}, {ID: 2, Domains: []string{"wiki.example.com"}, Enabled: true}},
		rawHosts: []NPMHost{{ID: 1, AdvancedConfig: "client_max_body_size 0;"}, {ID: 2}},
		appLines: map[int][]string{1: {"send_timeout 4h;"}},
	}
	find := func() (out []string) {
		items, _ := buildScan(Settings{Domain: "example.com"}, ov, nil, nil, map[string]bool{})
		for _, it := range items {
			if it.What == "app_lines" {
				out = append(out, it.ID+" "+it.Action.Action)
			}
		}
		return out
	}
	if got := find(); strings.Join(got, ",") != "app_lines:1 app_lines" {
		t.Errorf("ontbreekt: %v", got)
	}
	ov.rawHosts[0].AdvancedConfig = withAppLines(ov.rawHosts[0].AdvancedConfig, ov.appLines[1])
	if got := find(); len(got) != 0 {
		t.Errorf("staat er al: %v", got)
	}
}

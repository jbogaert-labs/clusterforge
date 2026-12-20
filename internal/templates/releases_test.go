package templates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

// fakeReleases geeft voor elke repo een vaste release, zonder netwerk.
type fakeReleases map[string]string

func (f fakeReleases) LatestRelease(_ context.Context, repo string) (string, error) {
	if tag, ok := f[repo]; ok {
		return tag, nil
	}
	return "", errors.New("geen release")
}

// testReleases zijn de releases die latest in de tests van dit pakket wordt.
var testReleases = fakeReleases{
	"jbogaert-labs/vaultx":    "v0.9.3",
	"jbogaert-labs/cssthema":  "v0.10.1",
	"jbogaert-labs/homepage":  "v0.10.1",
	"jbogaert-labs/media":     "v0.9.4",
	"jbogaert-labs/lokale-ai": "v0.2.3",
	"jbogaert-labs/modlab":    "v1.6.0",
}

func TestMain(m *testing.M) {
	Releases = testReleases
	os.Exit(m.Run())
}

// Elke template met een eigen app haalt die uit jbogaert-labs, standaard de
// nieuwste release, en kent de taal en of nl.
func TestLatestReleaseDefaults(t *testing.T) {
	for _, c := range []struct{ tpl, param, want, taal string }{
		{"vaultx", "version", "v0.9.3", "taal"},
		{"cssthema", "version", "v0.10.1", "taal"},
		{"homepage", "version", "v0.10.1", "taal"},
		{"media-platform", "platform_ref", "v0.9.4", "taal"},
		{"lokale-ai", "lai_version", "0.2.3", "lai_taal"},
		{"modlab", "modlab_ref", "1.6.0", "lai_taal"},
		{"modlab", "lai_version", "0.2.3", ""},
		{"clusterforge", "", "", "taal"},
	} {
		tpl, ok := BuiltinRegistry().Latest(c.tpl)
		if !ok {
			t.Fatalf("geen template %s", c.tpl)
		}
		if c.param != "" {
			p, _ := tpl.Param(c.param)
			if p.Default != LatestRelease || !strings.HasPrefix(p.Release, "jbogaert-labs/") {
				t.Errorf("%s %s: standaard %v, release %q", c.tpl, c.param, p.Default, p.Release)
			}
			v, err := tpl.Normalize(c.param, LatestRelease)
			if err != nil || v != c.want {
				t.Errorf("%s %s: latest = %v, %v; wil %s", c.tpl, c.param, v, err, c.want)
			}
			// Een vaste versie blijft zoals ze is.
			if v, err := tpl.Normalize(c.param, "1.2.3"); err != nil || v != "1.2.3" {
				t.Errorf("%s %s: 1.2.3 = %v, %v", c.tpl, c.param, v, err)
			}
		}
		if c.taal != "" {
			p, ok := tpl.Param(c.taal)
			if !ok || !p.Optional || strings.Join(p.Options, ",") != "en,nl" {
				t.Errorf("%s: taal %+v", c.tpl, p)
			}
			if _, err := tpl.Normalize(c.taal, "fr"); err == nil {
				t.Errorf("%s: taal fr aanvaard", c.tpl)
			}
			if v, err := tpl.Normalize(c.taal, "nl"); err != nil || v != "nl" {
				t.Errorf("%s: taal nl = %v, %v", c.tpl, v, err)
			}
		}
	}
}

// Lukt het opzoeken niet, dan weigert de uitrol met een duidelijke fout in
// plaats van latest door te geven aan de nodes.
func TestLatestReleaseFails(t *testing.T) {
	old := Releases
	Releases = fakeReleases{}
	defer func() { Releases = old }()
	tpl, _ := BuiltinRegistry().Latest("vaultx")
	_, err := tpl.Validate(map[string]any{"vip": "192.0.2.60", "db_vip": "192.0.2.59"})
	var fe FieldError
	if !errors.As(err, &fe) || fe.Field != "version" || !strings.Contains(fe.Msg, "jbogaert-labs/vaultx") {
		t.Fatalf("fout: %v", err)
	}
	// Met een vaste versie is er niets op te zoeken.
	if _, err := tpl.Validate(map[string]any{"vip": "192.0.2.60", "db_vip": "192.0.2.59", "version": "v0.9.1"}); err != nil {
		t.Fatal(err)
	}
	// Een bestaand cluster rendert met zijn spec: daar wordt niets opgezocht.
	if v, err := tpl.MaskedValues(map[string]any{"vip": "192.0.2.60", "db_vip": "192.0.2.59", "version": "v0.9.1"}); err != nil || v["version"] != "v0.9.1" {
		t.Fatalf("MaskedValues: %v, %v", v, err)
	}
}

func TestGitHubReleases(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/repos/jbogaert-labs/vaultx/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v0.9.3","draft":false,"prerelease":false}`))
		case "/repos/jbogaert-labs/raar/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v1.0.0; rm -rf /","draft":false,"prerelease":false}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	g := NewGitHubReleases()
	g.APIURL = srv.URL
	ctx := context.Background()
	for range 2 {
		if tag, err := g.LatestRelease(ctx, "jbogaert-labs/vaultx"); err != nil || tag != "v0.9.3" {
			t.Fatalf("vaultx: %q, %v", tag, err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("%d aanvragen; de tweede hoort uit de cache te komen", calls.Load())
	}
	if _, err := g.LatestRelease(ctx, "jbogaert-labs/geen"); err == nil || !strings.Contains(err.Error(), "geen release") {
		t.Errorf("geen release: %v", err)
	}
	if _, err := g.LatestRelease(ctx, "jbogaert-labs/raar"); err == nil {
		t.Error("een vreemde tag aanvaard")
	}
	if _, err := g.LatestRelease(ctx, "../etc"); err == nil {
		t.Error("ongeldige repo aanvaard")
	}
}

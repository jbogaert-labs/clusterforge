package about

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestAPIURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/Org/ClusterForge":               "https://api.github.com/repos/Org/ClusterForge/releases",
		"https://github.com/Org/ClusterForge/":              "https://api.github.com/repos/Org/ClusterForge/releases",
		"https://github.com/Org/ClusterForge.git":           "https://api.github.com/repos/Org/ClusterForge/releases",
		"https://github.com/Org/ClusterForge/releases":      "https://api.github.com/repos/Org/ClusterForge/releases",
		"Org/cluster.forge":                                 "https://api.github.com/repos/Org/cluster.forge/releases",
		"https://git.example.org/api/v1/repos/o/r/releases": "https://git.example.org/api/v1/repos/o/r/releases",
	} {
		got, err := APIURL(in)
		if err != nil || got != want {
			t.Errorf("APIURL(%q) = %q, %v; wil %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "ftp://x/releases", "https://example.org/repo", "https://user:pw@git.example.org/releases", "a/b/c"} {
		if got, err := APIURL(in); err == nil {
			t.Errorf("APIURL(%q) = %q, wil een fout", in, got)
		}
	}
}

func TestNewer(t *testing.T) {
	day := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		tag, version, built string
		pub                 time.Time
		want                bool
	}{
		{"v1.2.0", "v1.1.9", "", day, true},
		{"v1.2.0", "v1.2.0", "", day, false},
		{"v1.2.0-rc1", "v1.2.0", "", day, false},
		{"v1.2.0", "v1.2.0-rc2", "", day, true},
		{"v1.2.0-rc.10", "v1.2.0-rc.2", "", day, true},
		{"v1.10.0", "v1.9.3", "", day, true},
		{"v1.2.0", "51212e3", "2026-12-12T10:00:00Z", day, true},
		{"v1.2.0", "51212e3", "2026-12-14T10:00:00Z", day, false},
		{"v1.2.0", "dev", "", day, false},
	} {
		got := Newer(Release{Tag: c.tag, Published: c.pub}, Build{Version: c.version, BuildDate: c.built})
		if got != c.want {
			t.Errorf("Newer(%s tegenover %s, gebouwd %q) = %v, wil %v", c.tag, c.version, c.built, got, c.want)
		}
	}
}

type fakeSelf struct {
	mode  string
	ready bool
}

func (f fakeSelf) Mode() string                            { return f.mode }
func (f fakeSelf) Repo() string                            { return "ghcr.io/org/clusterforge-server" }
func (f fakeSelf) CurrentImage() string                    { return "ghcr.io/org/clusterforge-server:v1.0.0" }
func (f fakeSelf) HostReady(context.Context) (bool, error) { return f.ready, nil }

const releasesJSON = `[
 {"tag_name":"v1.1.0","name":"1.1","body":"## Nieuw\n- x","html_url":"https://github.com/org/cf/releases/v1.1.0","published_at":"2026-12-10T10:00:00Z","target_commitish":"main"},
 {"tag_name":"v1.2.0-rc1","prerelease":true,"published_at":"2026-12-12T10:00:00Z","target_commitish":"main"},
 {"tag_name":"v9.9.9","draft":true,"published_at":"2026-12-12T11:00:00Z"},
 {"tag_name":"v1.0.0","published_at":"2026-11-01T10:00:00Z","target_commitish":"main"}
]`

func TestStatusCheckAndUpdate(t *testing.T) {
	ctx := context.Background()
	pool := storetest.DB(t)
	var ua string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua = r.Header.Get("User-Agent")
		_, _ = io.WriteString(w, releasesJSON)
	}))
	defer srv.Close()

	s := NewService(pool, events.NewWriter(store.New(pool), slog.New(slog.DiscardHandler)), slog.New(slog.DiscardHandler), Build{Version: "v1.0.0"})
	s.Self = fakeSelf{mode: "compose", ready: true}

	// Zonder release-URL: nergens naar buiten, geen releases.
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := s.Status(ctx)
	if err != nil || st.Latest != nil || st.CheckedAt != nil {
		t.Fatalf("zonder URL: %+v, %v", st, err)
	}

	if _, err := s.Save(ctx, events.System(), nil, Settings{ReleaseURL: "ftp://x"}); err == nil {
		t.Fatal("ongeldige URL bewaard")
	}
	if _, err := s.Save(ctx, events.System(), nil, Settings{ReleaseURL: srv.URL + "/releases", DocsURL: "https://docs.example.org", CoffeeURL: "https://buymeacoffee.com/x"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if ua != "ClusterForge-release-check" {
		t.Errorf("User-Agent = %q", ua)
	}
	st, err = s.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Releases) != 2 || st.Latest == nil || st.Latest.Tag != "v1.1.0" || !st.Update || st.Latest.Branch != "main" {
		t.Fatalf("releases = %+v latest = %+v", st.Releases, st.Latest)
	}
	if !st.CanUpdate || st.TargetImage != "ghcr.io/org/clusterforge-server:v1.1.0" {
		t.Fatalf("can_update = %v (%s), image %s", st.CanUpdate, st.Blocked, st.TargetImage)
	}
	if img, err := s.UpdateImage(ctx, "v1.1.0"); err != nil || img != "ghcr.io/org/clusterforge-server:v1.1.0" {
		t.Fatalf("UpdateImage = %q, %v", img, err)
	}
	if _, err := s.UpdateImage(ctx, "v9.9.9"); err == nil {
		t.Fatal("concept-release (draft) aanvaard")
	}

	// Eén melding per nieuwe release.
	_ = s.Check(ctx)
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM events WHERE action = 'about.release_available'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("meldingen = %d, %v", n, err)
	}

	// Voorversies alleen als dat aan staat; nieuwste naar semver.
	if _, err := s.Save(ctx, events.System(), nil, Settings{ReleaseURL: srv.URL + "/releases", Prereleases: true, ImageRepo: "ghcr.io/neworg/clusterforge-server"}); err != nil {
		t.Fatal(err)
	}
	_ = s.Check(ctx)
	st, _ = s.Status(ctx)
	if st.Latest == nil || st.Latest.Tag != "v1.2.0-rc1" || st.TargetImage != "ghcr.io/neworg/clusterforge-server:v1.2.0-rc1" {
		t.Fatalf("met voorversies: latest %+v image %s", st.Latest, st.TargetImage)
	}

	// Beheerd door ClusterForge: geen knop, bijwerken via hier geweigerd.
	s.Self = fakeSelf{mode: "cluster", ready: true}
	st, _ = s.Status(ctx)
	if st.CanUpdate || st.Blocked != BlockedManaged || !st.Managed {
		t.Fatalf("beheerd: %+v", st)
	}
	if _, err := s.UpdateImage(ctx, "v1.1.0"); err == nil {
		t.Fatal("beheerd door ClusterForge maar bijwerken via hier aanvaard")
	}

	// Zonder agent op de host: geen knop, met reden.
	s.Self = fakeSelf{mode: "compose", ready: false}
	st, _ = s.Status(ctx)
	if st.CanUpdate || st.Blocked != BlockedNoHost {
		t.Fatalf("zonder host: %+v", st)
	}
}

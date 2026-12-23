package gitops

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

type fakeCommits map[string]string

func (f fakeCommits) TagCommit(_ context.Context, repo, tag string) (string, error) {
	if sha, ok := f[repo+"@"+tag]; ok {
		return sha, nil
	}
	return "", io.EOF
}

// Security review CF-31: a release tag that points to another commit than
// at the previous apply is reported; after the confirmation it is recorded.
func TestReleaseTagMoved(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s := &Service{pool: pool, q: store.New(pool), ev: events.NewWriter(store.New(pool), log), log: log}
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('app', 'App', 'generic', 'lab') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	tpl := &templates.Template{Params: []templates.Param{
		{Name: "version", Release: "example/app"},
		{Name: "other_version", Release: "example/other", ReleaseStripV: true},
		{Name: "plain"},
	}}
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	f := fakeCommits{"example/app@v1.2.3": a, "example/other@v2.0.0": a}
	old := templates.Commits
	templates.Commits = f
	defer func() { templates.Commits = old }()
	params := map[string]any{"version": "v1.2.3", "other_version": "2.0.0", "plain": "v9.9.9"}
	record := func(now []releaseCommit, moved []MovedTag) {
		t.Helper()
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			return s.recordReleaseTags(ctx, tx, events.System(), id, now, moved)
		}); err != nil {
			t.Fatal(err)
		}
	}
	now, moved, err := s.releaseTags(ctx, id, tpl, params)
	if err != nil || len(now) != 2 || len(moved) != 0 {
		t.Fatalf("first apply: %v %+v %+v", err, now, moved)
	}
	record(now, moved)
	// The same commit: nothing moved. A branch is never checked.
	params["version"] = "main"
	if now, moved, _ = s.releaseTags(ctx, id, tpl, params); len(now) != 1 || len(moved) != 0 {
		t.Fatalf("branch: %+v %+v", now, moved)
	}
	params["version"] = "v1.2.3"
	f["example/app@v1.2.3"] = b
	now, moved, err = s.releaseTags(ctx, id, tpl, params)
	if err != nil || len(moved) != 1 || moved[0].Was != a || moved[0].Now != b || moved[0].Tag != "v1.2.3" {
		t.Fatalf("moved: %v %+v", err, moved)
	}
	if msg := movedTagsMsg(moved); !strings.Contains(msg, "example/app v1.2.3 (aaaaaaa → bbbbbbb)") {
		t.Fatal(msg)
	}
	record(now, moved)
	if _, moved, _ = s.releaseTags(ctx, id, tpl, params); len(moved) != 0 {
		t.Fatalf("after the confirmation: %+v", moved)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action = 'cluster.release_tag_moved'`).Scan(&n)
	if n != 1 {
		t.Fatalf("events: %d", n)
	}
	// GitHub not reachable: no block.
	delete(f, "example/app@v1.2.3")
	if _, moved, err = s.releaseTags(ctx, id, tpl, params); err != nil || len(moved) != 0 {
		t.Fatalf("unreachable: %v %+v", err, moved)
	}
}

func TestGitHubTagCommit(t *testing.T) {
	sha := strings.Repeat("c", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/example/app/commits/v1.2.3" || r.Header.Get("Accept") != "application/vnd.github.sha" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, sha)
	}))
	defer srv.Close()
	g := templates.NewGitHubReleases()
	g.APIURL = srv.URL
	if got, err := g.TagCommit(context.Background(), "example/app", "v1.2.3"); err != nil || got != sha {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := g.TagCommit(context.Background(), "example/app", "main;x"); err == nil {
		t.Fatal("a non-version tag was looked up")
	}
}

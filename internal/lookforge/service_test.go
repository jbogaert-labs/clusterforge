package lookforge

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// fakeBus plays an agent with a few files.
type fakeBus struct {
	mu    sync.Mutex
	files map[string]string
	// changed: the content changes after the listing.
	changed string
	reads   int
	block   chan struct{}
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (b *fakeBus) WebFiles(_ context.Context, _ uuid.UUID, req protocol.WebFilesRequest) (protocol.WebFilesResponse, error) {
	if b.block != nil && req.Op == protocol.WebFilesOpList {
		<-b.block
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	switch req.Op {
	case protocol.WebFilesOpSuggest:
		return protocol.WebFilesResponse{Suggestions: []protocol.WebRootSuggestion{{Path: "/var/www/site", Source: "var-www"}}}, nil
	case protocol.WebFilesOpList:
		if req.Path == "/srv/missing" {
			return protocol.WebFilesResponse{Error: "/srv/missing bestaat niet"}, nil
		}
		res := protocol.WebFilesResponse{Root: req.Path, Skipped: []protocol.WebSkipped{{Path: ".env", Why: "hidden"}}}
		var names []string
		for n := range b.files {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			res.Files = append(res.Files, protocol.WebFile{Path: n, Size: int64(len(b.files[n])), SHA256: sum(b.files[n])})
		}
		return res, nil
	case protocol.WebFilesOpRead:
		b.reads++
		c := b.files[req.File]
		if req.File == b.changed {
			c = strings.ToUpper(c)
		}
		end := min(int(req.Offset)+req.Length, len(c))
		return protocol.WebFilesResponse{Data: []byte(c[req.Offset:end]), EOF: end >= len(c)}, nil
	}
	return protocol.WebFilesResponse{Error: "unknown"}, nil
}

func TestFetch(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	big := strings.Repeat("x", protocol.WebChunk+100)
	bus := &fakeBus{files: map[string]string{"index.html": "<html>", "css/app.css": "body{}", "js/big.js": big, "img/a.png": "png"}, changed: "img/a.png"}
	s := NewService(pool, ev, log, bus)

	var user, node, oldNode uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('admin', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	for i, h := range []string{"web-01", "old-01"} {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, lifecycle) VALUES ($1, 'active') RETURNING id`, h).Scan(&id); err != nil {
			t.Fatal(err)
		}
		proto := []int{protocol.WebFilesSince, protocol.WebFilesSince - 1}[i]
		if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, version, protocol_version) VALUES (gen_random_uuid(), $1, $2, 'test', $3)`, id, "U"+strings.Repeat("A", 55-i)+string(rune('A'+i)), proto); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			node = id
		} else {
			oldNode = id
		}
	}
	tokens := map[string]uuid.UUID{}
	for _, n := range []string{"lookforge", "other"} {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO api_tokens (name, token_hash, prefix, scopes) VALUES ($1, $2, 'cfa_x', '{lookforge.fetch}') RETURNING id`, n, []byte(n)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		tokens[n] = id
	}
	tok := Token{ID: tokens["lookforge"], Name: "lookforge"}
	other := Token{ID: tokens["other"], Name: "other"}

	// Approval is checked: name, path, URL, agent version, and the agent
	// must be able to read it.
	var fe *FieldError
	for _, in := range []SourceInput{
		{Name: "", NodeID: node, Path: "/var/www/site"},
		{Name: "Site", NodeID: node, Path: "/"},
		{Name: "Site", NodeID: node, Path: "/etc/nginx"},
		{Name: "Site", NodeID: node, Path: "/var/www/site", PublicURL: "ftp://example.com"},
		{Name: "Site", NodeID: node, Container: "bad name", Path: "/usr/share/nginx/html"},
		{Name: "Site", NodeID: oldNode, Path: "/var/www/site"},
		{Name: "Site", NodeID: uuid.New(), Path: "/var/www/site"},
		{Name: "Site", NodeID: node, Path: "/srv/missing"},
	} {
		if _, err := s.AddSource(ctx, user, in); !errors.As(err, &fe) {
			t.Errorf("AddSource(%+v) = %v, want a field error", in, err)
		}
	}
	p, err := s.Preview(ctx, SourceInput{Name: "Site", NodeID: node, Path: "/var/www/site"})
	if err != nil || p.Files != 4 || len(p.Skipped) != 1 {
		t.Fatalf("preview: %+v %v", p, err)
	}
	src, err := s.AddSource(ctx, user, SourceInput{Name: " Site ", NodeID: node, Path: "/var/www/site", PublicURL: "https://site.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "Site" || src.NodeName != "web-01" || src.ApprovedBy != "admin" || !src.Supported {
		t.Fatalf("source: %+v", src)
	}
	if _, err := s.AddSource(ctx, user, SourceInput{Name: "Again", NodeID: node, Path: "/var/www/site"}); !errors.As(err, &fe) {
		t.Errorf("approve twice: %v", err)
	}
	if sg, err := s.Suggest(ctx, node); err != nil || len(sg) != 1 {
		t.Errorf("suggest: %+v %v", sg, err)
	}
	if _, err := s.Suggest(ctx, oldNode); !errors.As(err, &fe) {
		t.Errorf("suggest on an old agent: %v", err)
	}
	apps, err := s.Apps(ctx)
	if err != nil || len(apps) != 1 || apps[0].AppID != src.ID || apps[0].PublicURL != "https://site.example.com" {
		t.Fatalf("apps: %+v %v", apps, err)
	}

	// A fetch reads every file in chunks, skips the one that changed and
	// writes a zip with a manifest.
	f, err := s.Start(ctx, tok, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.Wait()
	if f, err = s.Get(ctx, tok, f.ID); err != nil || f.Status != "done" || f.Files != 3 || f.Skipped != 2 {
		t.Fatalf("fetch: %+v %v", f, err)
	}
	if bus.reads != 5 {
		t.Errorf("reads: %d (big.js takes two chunks)", bus.reads)
	}
	_, b, err := s.Bundle(ctx, tok, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, zf := range zr.File {
		rc, _ := zf.Open()
		c, _ := io.ReadAll(rc)
		_ = rc.Close()
		got[zf.Name] = string(c)
	}
	if got["site/index.html"] != "<html>" || got["site/js/big.js"] != big || got["site/img/a.png"] != "" || len(got) != 4 {
		t.Errorf("bundle files: %v", func() []string {
			var k []string
			for n := range got {
				k = append(k, n)
			}
			return k
		}())
	}
	var m manifest
	if err := json.Unmarshal([]byte(got[manifestName]), &m); err != nil || m.App != "Site" || len(m.Files) != 3 || len(m.Skipped) != 2 {
		t.Errorf("manifest: %+v %v", m, err)
	}

	// Another token does not see this fetch.
	if _, err := s.Get(ctx, other, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other token: %v", err)
	}
	if _, _, err := s.Bundle(ctx, other, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("other token bundle: %v", err)
	}

	// One fetch at a time per app.
	bus.block = make(chan struct{})
	f2, err := s.Start(ctx, tok, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, other, src.ID); !errors.Is(err, ErrRunning) {
		t.Errorf("second fetch while one runs: %v", err)
	}
	if _, _, err := s.Bundle(ctx, tok, f2.ID); !errors.Is(err, ErrNotReady) {
		t.Errorf("bundle while running: %v", err)
	}
	close(bus.block)
	s.Wait()
	bus.block = nil

	// At most PerHour per app and per token.
	if _, err := pool.Exec(ctx, `INSERT INTO lookforge_fetches (source_id, token_id, status) SELECT $1, $2, 'done' FROM generate_series(1, $3)`,
		src.ID, tok.ID, PerHour-2); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, tok, src.ID); !errors.Is(err, ErrRateLimited) {
		t.Errorf("rate limit: %v", err)
	}

	// Delete removes the fetch; expired ones go by themselves.
	if err := s.Delete(ctx, tok, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(ctx, tok, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted fetch: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE lookforge_fetches SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	s.Tick(ctx)
	v, err := s.View(ctx)
	if err != nil || len(v.Fetches) != 0 || len(v.Sources) != 1 {
		t.Errorf("view after expiry: %+v %v", v, err)
	}

	// Withdrawing the approval removes the app.
	if err := s.RemoveSource(ctx, user, src.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, tok, src.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("fetch after removal: %v", err)
	}
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action LIKE 'lookforge.%'`).Scan(&n)
	if n != 4 { // approved, fetched twice, removed
		t.Errorf("audit events: %d", n)
	}
}

// setup makes an approved source and a token on a fresh database.
func setup(t *testing.T, bus Bus) (*Service, Token, uuid.UUID) {
	t.Helper()
	pool := storetest.DB(t)
	ctx := context.Background()
	var node, tok, src uuid.UUID
	for _, q := range []struct {
		to   *uuid.UUID
		sql  string
		args []any
	}{
		{&node, `INSERT INTO nodes (hostname, lifecycle) VALUES ('web-01', 'active') RETURNING id`, nil},
		{&tok, `INSERT INTO api_tokens (name, token_hash, prefix, scopes) VALUES ('lookforge', 'x', 'cfa_x', '{lookforge.fetch}') RETURNING id`, nil},
	} {
		if err := pool.QueryRow(ctx, q.sql, q.args...).Scan(q.to); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO agents (id, node_id, nkey_public, version, protocol_version) VALUES (gen_random_uuid(), $1, $2, 'test', $3)`,
		node, "U"+strings.Repeat("A", 55), protocol.WebFilesSince); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO lookforge_sources (name, node_id, path) VALUES ('Site', $1, '/srv/site') RETURNING id`, node).Scan(&src); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	return NewService(pool, events.NewWriter(store.New(pool), log), log, bus), Token{ID: tok, Name: "lookforge"}, src
}

// listBus answers a listing as it is given.
type listBus struct{ files []protocol.WebFile }

func (b listBus) WebFiles(_ context.Context, _ uuid.UUID, req protocol.WebFilesRequest) (protocol.WebFilesResponse, error) {
	if req.Op == protocol.WebFilesOpList {
		return protocol.WebFilesResponse{Root: req.Path, Files: b.files}, nil
	}
	return protocol.WebFilesResponse{Data: []byte("x"), EOF: true}, nil
}

// The server does not trust the listing of a node.
func TestFetchChecksListing(t *testing.T) {
	bus := listBus{}
	for _, p := range []string{"index.html", "../../up.html", "/abs.html", "a/../b.html", ".hidden/x.html", "key.pem", `a\b.html`, ""} {
		bus.files = append(bus.files, protocol.WebFile{Path: p, Size: 1, SHA256: sum("x")})
	}
	bus.files = append(bus.files, protocol.WebFile{Path: "neg.html", Size: -1, SHA256: sum("")})
	s := &Service{Bus: bus, Now: time.Now}
	b, m, err := s.collect(context.Background(), Source{Name: "Site"})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 1 || m.Files[0].Path != "index.html" || len(m.Skipped) != len(bus.files)-1 {
		t.Errorf("manifest: %+v", m)
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	for _, zf := range zr.File {
		if zf.Name != "site/index.html" && zf.Name != manifestName {
			t.Errorf("in the bundle: %q", zf.Name)
		}
	}
}

// Deleting a fetch frees its bundle, not the limits.
func TestDeleteKeepsLimits(t *testing.T) {
	ctx := context.Background()
	bus := &fakeBus{files: map[string]string{"index.html": "<html>"}, block: make(chan struct{})}
	s, tok, app := setup(t, bus)

	f, err := s.Start(ctx, tok, app)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(ctx, tok, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(ctx, tok, app); !errors.Is(err, ErrRunning) {
		t.Errorf("start while the deleted one still runs: %v", err)
	}
	close(bus.block)
	s.Wait()
	for i := 1; i < PerHour; i++ {
		f, err := s.Start(ctx, tok, app)
		if err != nil {
			t.Fatalf("fetch %d: %v", i+1, err)
		}
		s.Wait()
		if err := s.Delete(ctx, tok, f.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Get(ctx, tok, f.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted fetch: %v", err)
		}
	}
	if _, err := s.Start(ctx, tok, app); !errors.Is(err, ErrRateLimited) {
		t.Errorf("fetch %d in an hour: %v", PerHour+1, err)
	}
	var bundles int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM lookforge_fetches WHERE bundle IS NOT NULL`).Scan(&bundles); err != nil || bundles != 0 {
		t.Errorf("bundles left: %d %v", bundles, err)
	}
	if v, err := s.View(ctx); err != nil || len(v.Fetches) != 0 {
		t.Errorf("view: %+v %v", v.Fetches, err)
	}
	// After an hour they no longer count and go away.
	if _, err := s.pool.Exec(ctx, `UPDATE lookforge_fetches SET created_at = created_at - interval '1 hour', expires_at = expires_at - interval '1 hour'`); err != nil {
		t.Fatal(err)
	}
	s.Tick(ctx)
	var left int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM lookforge_fetches`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left: %d %v", left, err)
	}
}

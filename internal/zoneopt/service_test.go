package zoneopt

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// fakeProvider is a provider with one changeable item.
type fakeProvider struct {
	mu       sync.Mutex
	value    string
	verified bool
	reverts  int
	token    string
	env      Env
}

func (f *fakeProvider) Key() string { return "fake" }

func (f *fakeProvider) Scan(_ context.Context, env Env) ([]Item, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.env = env
	it := Item{Key: KeyMinTLS, Current: f.value, Risk: RiskLow, State: StateOK}
	if f.value != "1.2" {
		it.State, it.Proposed = StateProposal, "1.2"
	}
	return []Item{it, {Key: KeyHSTS, State: StateInfo, Reason: ReasonNotTouched}}, nil
}

func (f *fakeProvider) Apply(_ context.Context, _ Env, it Item) (json.RawMessage, json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	before := mustJSON(settingChange{f.value})
	f.value = it.Proposed
	return before, mustJSON(settingChange{f.value}), nil
}

func (f *fakeProvider) Revert(_ context.Context, _ Env, _ string, before, _ json.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b settingChange
	_ = json.Unmarshal(before, &b)
	f.value = b.Value
	f.reverts++
	return nil
}

func (f *fakeProvider) Verify(context.Context, Env, string, json.RawMessage) Verdict {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.verified {
		return Verdict{OK: true}
	}
	return Verdict{Detail: []string{"TLS 1.1 still accepted"}}
}

func TestService(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secrets.New(key)
	if err != nil {
		t.Fatal(err)
	}
	fp := &fakeProvider{value: "1.0"}
	s := NewService(pool, ev, log, box)
	s.NewProvider = func(_ context.Context, _ Settings, token string) (Provider, error) {
		fp.token = token
		return fp, nil
	}
	var user uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('admin', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	var cluster uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('npm', 'NPM', 'generic', 'prod') RETURNING id`).Scan(&cluster); err != nil {
		t.Fatal(err)
	}
	for i, h := range []string{"npm1", "npm2"} {
		if _, err := pool.Exec(ctx, `INSERT INTO nodes (hostname, lifecycle, cluster_id, primary_ip) VALUES ($1, 'active', $2, $3)`,
			h, cluster, []string{"10.42.0.11", "10.42.0.12"}[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE publish_settings SET domain = 'example.com', npm_cluster_id = $1`, cluster); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO publish_hosts (npm_host_id, domain) VALUES (1, 'App.example.com'), (2, 'other.example.org'), (3, '*.example.com')`); err != nil {
		t.Fatal(err)
	}

	// Without a token nothing is read.
	if _, err := s.Scan(ctx); err == nil || !strings.Contains(err.Error(), "API-token") {
		t.Fatalf("scan without token: %v", err)
	}
	// Settings are validated.
	for _, in := range []SettingsInput{
		{Zone: "not a zone", CAAIssuers: []string{"letsencrypt.org"}},
		{CAAIssuers: nil},
		{CAAIssuers: []string{"letsencrypt.org", "bad ca"}},
		{CAAIssuers: []string{"letsencrypt.org"}, DMARCReport: "nope"},
		{CAAIssuers: []string{"letsencrypt.org"}, Token: "has space"},
	} {
		var fe *FieldError
		if _, err := s.SaveSettings(ctx, events.User(user), &user, in); !errors.As(err, &fe) {
			t.Errorf("SaveSettings(%+v) = %v, want a field error", in, err)
		}
	}
	st, err := s.SaveSettings(ctx, events.User(user), &user, SettingsInput{
		CAAIssuers: []string{" LetsEncrypt.org ", "pki.goog", "letsencrypt.org"}, DMARCReport: "dmarc@example.com", Token: "secret-token",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasToken || st.EffectiveZone != "example.com" || strings.Join(st.CAAIssuers, ",") != "letsencrypt.org,pki.goog" {
		t.Fatalf("settings: %+v", st)
	}
	// The token is stored encrypted.
	var enc []byte
	_ = pool.QueryRow(ctx, `SELECT token_enc FROM zoneopt_settings`).Scan(&enc)
	if len(enc) == 0 || strings.Contains(string(enc), "secret-token") {
		t.Fatalf("token not encrypted: %q", enc)
	}

	items, err := s.Scan(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if fp.token != "secret-token" || len(items) != 2 {
		t.Fatalf("scan: token %q items %+v", fp.token, items)
	}
	if strings.Join(fp.env.Names, ",") != "app.example.com" || len(fp.env.Origins) != 2 || fp.env.Origins[0].Addr != "10.42.0.11" {
		t.Errorf("env: names %v origins %+v", fp.env.Names, fp.env.Origins)
	}
	v, err := s.View(ctx)
	if err != nil || len(v.Items) != 2 || v.ScanZone != "example.com" || v.ScannedAt == nil || v.Names != 1 {
		t.Fatalf("view: %+v %v", v, err)
	}

	// Applying needs the proposal that was shown; info items and stale
	// proposals are refused.
	var fe *FieldError
	if _, err := s.Apply(ctx, user, KeyHSTS, ""); !errors.As(err, &fe) {
		t.Errorf("apply hsts: %v", err)
	}
	if _, err := s.Apply(ctx, user, KeyMinTLS, "1.3"); !errors.As(err, &fe) {
		t.Errorf("apply with another value than shown: %v", err)
	}
	c, err := s.Apply(ctx, user, KeyMinTLS, "1.2")
	if err != nil {
		t.Fatal(err)
	}
	if fp.value != "1.2" || c.CurrentValue != "1.0" || c.NewValue != "1.2" || c.AppliedBy != "admin" || c.VerifyState != "pending" {
		t.Fatalf("change: %+v", c)
	}
	if _, err := s.Apply(ctx, user, KeyMinTLS, "1.2"); !errors.As(err, &fe) {
		t.Errorf("apply twice: %v", err)
	}

	// The loop verifies again; after the grace period a failure is final
	// and logged once.
	s.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	s.Tick(ctx)
	if c, _ = s.change(ctx, c.ID); c.VerifyState != "failed" || len(c.VerifyDetail) != 1 {
		t.Errorf("after grace: %+v", c)
	}
	fp.verified = true
	if c, err = s.Verify(ctx, c.ID); err != nil || c.VerifyState != "ok" || c.VerifiedAt == nil {
		t.Errorf("verify: %+v %v", c, err)
	}

	// Revert restores the old value, once.
	if c, err = s.Revert(ctx, user, c.ID); err != nil || c.RevertedAt == nil || c.RevertedBy != "admin" || fp.value != "1.0" {
		t.Fatalf("revert: %+v %v", c, err)
	}
	if _, err := s.Revert(ctx, user, c.ID); !errors.As(err, &fe) || fp.reverts != 1 {
		t.Errorf("revert twice: %v (%d reverts)", err, fp.reverts)
	}
	if _, err := s.Revert(ctx, user, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Errorf("revert unknown: %v", err)
	}
	s.Now = time.Now
	// A change of another zone cannot be reverted through this one.
	if _, err := s.SaveSettings(ctx, events.User(user), &user, SettingsInput{Zone: "example.net", CAAIssuers: []string{"letsencrypt.org"}}); err != nil {
		t.Fatal(err)
	}
	if c2, err := s.Apply(ctx, user, KeyMinTLS, "1.2"); err != nil {
		t.Fatal(err)
	} else if c2.Zone != "example.net" {
		t.Fatalf("zone: %+v", c2)
	} else {
		_, _ = pool.Exec(ctx, `UPDATE zoneopt_changes SET zone = 'example.com' WHERE id = $1`, c2.ID)
		if _, err := s.Revert(ctx, user, c2.ID); !errors.As(err, &fe) {
			t.Errorf("revert of another zone: %v", err)
		}
	}

	// Every step is in the audit log.
	var n int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE action IN ('zoneopt.settings_changed', 'zoneopt.applied', 'zoneopt.reverted', 'zoneopt.verify_failed')`).Scan(&n)
	if n != 6 {
		t.Errorf("audit events: %d", n)
	}
}

// testService is the plugin with a token, on a fresh database.
func testService(t *testing.T) (*Service, uuid.UUID) {
	t.Helper()
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, box)
	var user uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('admin', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE publish_settings SET domain = 'example.com'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSettings(ctx, events.User(user), &user, SettingsInput{CAAIssuers: []string{"letsencrypt.org"}, Token: "tok"}); err != nil {
		t.Fatal(err)
	}
	return s, user
}

// Without a zone of its own the plugin follows the domain of the publication,
// also after that changes.
func TestZoneFollowsDomain(t *testing.T) {
	s, _ := testService(t)
	ctx := context.Background()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": []any{map[string]any{"id": "id-" + name, "name": name}}})
	}))
	defer api.Close()
	s.API, s.HTTP = api.URL, api.Client()
	for _, zone := range []string{"example.com", "example.net"} {
		if _, err := s.pool.Exec(ctx, `UPDATE publish_settings SET domain = $1`, zone); err != nil {
			t.Fatal(err)
		}
		p, env, err := s.provider(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if id := p.(*Cloudflare).ZoneID; env.Zone != zone || id != "id-"+zone {
			t.Errorf("domain %s: zone %s with ID %s", zone, env.Zone, id)
		}
	}
}

// leavingProvider is a provider whose caller goes away during the change.
type leavingProvider struct {
	*fakeProvider
	leave context.CancelFunc
}

func (p leavingProvider) Apply(ctx context.Context, env Env, it Item) (json.RawMessage, json.RawMessage, error) {
	defer p.leave()
	return p.fakeProvider.Apply(ctx, env, it)
}

func (p leavingProvider) Revert(ctx context.Context, env Env, key string, before, after json.RawMessage) error {
	defer p.leave()
	return p.fakeProvider.Revert(ctx, env, key, before, after)
}

// A change at the provider is always recorded, also when the page closes.
func TestChangeRecordedWhenCallerLeaves(t *testing.T) {
	s, user := testService(t)
	bg := context.Background()
	fp := &fakeProvider{value: "1.0"}
	ctx, cancel := context.WithCancel(bg)
	s.NewProvider = func(context.Context, Settings, string) (Provider, error) { return leavingProvider{fp, cancel}, nil }
	c, err := s.Apply(ctx, user, KeyMinTLS, "1.2")
	if err != nil {
		t.Fatalf("apply: %v (value at the provider: %s)", err, fp.value)
	}
	ctx, cancel = context.WithCancel(bg)
	defer cancel()
	if c, err = s.Revert(ctx, user, c.ID); err != nil || c.RevertedAt == nil {
		t.Errorf("revert: %+v %v", c, err)
	}
}

// A change of another zone is not judged by the zone that is set now.
func TestVerifyOnlyOwnZone(t *testing.T) {
	s, user := testService(t)
	ctx := context.Background()
	fp := &fakeProvider{value: "1.0"}
	s.NewProvider = func(context.Context, Settings, string) (Provider, error) { return fp, nil }
	c, err := s.Apply(ctx, user, KeyMinTLS, "1.2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE publish_settings SET domain = 'example.net'`); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	s.Tick(ctx)
	if c, err = s.change(ctx, c.ID); err != nil || c.VerifyState != "pending" {
		t.Errorf("after the zone changed: %+v %v", c, err)
	}
	var fe *FieldError
	if _, err := s.Verify(ctx, c.ID); !errors.As(err, &fe) {
		t.Errorf("verify by hand: %v", err)
	}
}

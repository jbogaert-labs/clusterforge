package lokaleai

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// fakeBus is de host: hij onthoudt de stappen.
type fakeBus struct {
	mu    sync.Mutex
	steps []protocol.Step
	nodes []uuid.UUID
}

func (b *fakeBus) Command(_ context.Context, nodeID uuid.UUID, cmd protocol.Command) (protocol.Result, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.steps = append(b.steps, cmd.Steps...)
	b.nodes = append(b.nodes, nodeID)
	return protocol.Result{OK: true, Steps: []protocol.StepResult{{Changed: true}}}, nil
}

func (b *fakeBus) Disconnect(string) {}

func (b *fakeBus) lastFile() *protocol.FileStep {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := len(b.steps) - 1; i >= 0; i-- {
		if f := b.steps[i].File; f != nil {
			return f
		}
	}
	return nil
}

func fixture(t *testing.T) (*Service, *pgxpool.Pool, *fakeBus, uuid.UUID, uuid.UUID) {
	t.Helper()
	pool := storetest.DB(t)
	ctx := context.Background()
	box, err := secrets.New(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	bus := &fakeBus{}
	s := NewService(pool, events.NewWriter(store.New(pool), log), log, box, bus)
	s.Retry = 0
	var cl, node, user uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name, template_version, spec)
		VALUES ('lokale-ai', 'Lokale AI', 'generic', 'prod', 'lokale-ai', '1.0.0', '{"params":{"lai_version":"0.2.3"}}') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, cluster_id) VALUES ('ai-machine', $1) RETURNING id`, cl).Scan(&node); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users (username, password_hash, role) VALUES ('morgan', 'x', 'admin') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	return s, pool, bus, cl, user
}

func TestSecrets(t *testing.T) {
	ctx := context.Background()
	s, pool, bus, cl, user := fixture(t)
	const smb = "oidc-wachtwoord-9876"
	if err := s.Set(ctx, events.User(user), &user, cl, "LAI_EXTRA_KEY", "extra-sleutel-ABCD"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, events.User(user), &user, cl, "LAI_OIDC_CLIENT_SECRET", smb); err != nil {
		t.Fatal(err)
	}

	// Versleuteld in de database.
	var enc []byte
	if err := pool.QueryRow(ctx, `SELECT value_enc FROM lokaleai_secrets WHERE name = 'LAI_OIDC_CLIENT_SECRET'`).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(enc, []byte("wachtwoord")) {
		t.Fatal("de waarde staat leesbaar in de database")
	}

	// Terug komen alleen naam en laatste 4.
	hosts, err := s.Hosts(ctx)
	if err != nil || len(hosts) != 1 {
		t.Fatalf("hosts: %v %v", hosts, err)
	}
	h := hosts[0]
	if h.Ref != "0.2.3" || h.Template != "lokale-ai" || h.Hostname != "ai-machine" || !h.InSync || h.PushedAt == nil || h.PushError != "" || len(h.Secrets) != 2 {
		t.Fatalf("host: %+v", h)
	}
	if h.Secrets[0].Name != "LAI_EXTRA_KEY" || h.Secrets[0].Last4 != "ABCD" || h.Secrets[1].Last4 != "9876" || h.Secrets[0].UpdatedBy != "morgan" {
		t.Fatalf("geheimen: %+v", h.Secrets)
	}

	// Op de host: secrets.env, alleen root, met de waarden.
	f := bus.lastFile()
	if f == nil || f.Path != SecretsPath || f.Mode != "0600" || f.Owner != "root" {
		t.Fatalf("bestand: %+v", f)
	}
	if !strings.Contains(f.Content, "LAI_EXTRA_KEY=extra-sleutel-ABCD\n") || !strings.Contains(f.Content, "LAI_OIDC_CLIENT_SECRET="+smb+"\n") {
		t.Fatalf("secrets.env:\n%s", f.Content)
	}
	var restart bool
	for _, st := range bus.steps {
		restart = restart || (st.Command != nil && strings.HasSuffix(st.Command.Run, " geheimen") && strings.Contains(st.Command.Unless, "geheimen-gelijk"))
	}
	if !restart {
		t.Fatal("na een wijziging gaan de geheimen in lokale-ai.env (alleen als het veranderde)")
	}

	// Nooit de waarde (of een deel) in het logboek.
	rows, err := pool.Query(ctx, `SELECT action, payload::text FROM events WHERE action LIKE 'lokale_ai.%'`)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for rows.Next() {
		var a, p string
		if err := rows.Scan(&a, &p); err != nil {
			t.Fatal(err)
		}
		n++
		if strings.Contains(p, "wachtwoord") || strings.Contains(p, "9876") || strings.Contains(p, "sleutel") {
			t.Fatalf("event %s bevat de waarde: %s", a, p)
		}
	}
	rows.Close()
	if n != 2 {
		t.Fatalf("events: %d", n)
	}

	// Weghalen: ook van de host.
	if err := s.Delete(ctx, events.User(user), cl, "LAI_EXTRA_KEY"); err != nil {
		t.Fatal(err)
	}
	if f := bus.lastFile(); strings.Contains(f.Content, "LAI_EXTRA_KEY") {
		t.Fatalf("na weghalen:\n%s", f.Content)
	}
	if err := s.Delete(ctx, events.User(user), cl, "LAI_EXTRA_KEY"); err != ErrNotFound {
		t.Fatalf("tweede keer: %v", err)
	}

	// Een modlab-cluster zonder Lokale AI telt niet mee; met lokale_ai wel.
	var ml uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name, template_version, spec)
		VALUES ('modlab', 'ModLab', 'generic', 'prod', 'modlab', '1.1.0', '{"params":{"lokale_ai":false}}') RETURNING id`).Scan(&ml); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, events.User(user), &user, ml, "LAI_X", "waarde12345"); err != ErrNotFound {
		t.Fatalf("modlab zonder Lokale AI: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE clusters SET spec = '{"params":{"lokale_ai":true}}' WHERE id = $1`, ml); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cluster(ctx, ml); err != nil {
		t.Fatalf("modlab met Lokale AI: %v", err)
	}
	if hosts, _ := s.Hosts(ctx); len(hosts) != 2 {
		t.Fatalf("hosts met Lokale AI: %d", len(hosts))
	}

	// Een ander cluster: niet gevonden.
	var other uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment, template_name) VALUES ('rd', 'RD', 'generic', 'prod', 'rustdesk') RETURNING id`).Scan(&other); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(ctx, events.User(user), &user, other, "LAI_X", "waarde12345"); err != ErrNotFound {
		t.Fatalf("ander cluster: %v", err)
	}
}

func TestCheckInput(t *testing.T) {
	for _, name := range []string{"FREESOUND_API_KEY", "LAI_", "lai_x", "LAI_PORT", "LAI_MANAGED_BY", "LAI_ADMIN_PASSWORD", "LAI_A-B", ""} {
		if CheckName(name) == nil {
			t.Errorf("naam %q moet weigeren", name)
		}
	}
	if err := CheckName("LAI_OIDC_CLIENT_SECRET"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"", "a\nb", `it's`, `a"b`, `a\b`, " voor", "na ", strings.Repeat("x", MaxValue+1)} {
		if err := check(v); err == nil {
			t.Errorf("waarde %q moet weigeren", v)
		}
	}
	for _, v := range []string{"abc$DEF#ghi", "p@ss w0rd!", "Zx9-_.~"} {
		if err := check(v); err != nil {
			t.Errorf("check(%q): %v", v, err)
		}
	}
	if last4("abc") != "" || last4("abcdef") != "" || last4("abcdefgh") != "efgh" {
		t.Fatal("last4: kort geheim nooit (bijna) helemaal tonen")
	}
}

package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// What the agent reports decides the kinds of a node.
func TestKindsOf(t *testing.T) {
	for _, c := range []struct {
		name          string
		virt, pve     string
		pbs, opn, nas bool
		want          []string
	}{
		{"container", "lxc", "", false, false, false, []string{KindLXC}},
		{"virtual machine", "kvm", "", false, false, false, []string{KindVM}},
		{"hardware", "none", "", false, false, false, []string{KindPhysical}},
		{"old agent without the field", "", "", false, false, false, []string{KindPhysical}},
		{"application container", "docker", "", false, false, false, []string{KindPhysical}},
		{"Proxmox host", "none", "pve1", false, false, false, []string{KindProxmox}},
		{"nested Proxmox host", "kvm", "pve1", false, false, false, []string{KindProxmox, KindVM}},
		{"backup server in a container", "lxc", "", true, false, false, []string{KindPBS, KindLXC}},
		{"backup server on a Proxmox host", "none", "pve1", true, false, false, []string{KindProxmox, KindPBS}},
		{"firewall in a virtual machine", "kvm", "", false, true, false, []string{KindOPNsense}},
		{"TrueNAS", "none", "", false, false, true, []string{KindTrueNAS}},
	} {
		if got := kindsOf(c.virt, c.pve, c.pbs, c.opn, c.nas); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// Every kind has a name, and a shipped template where it names one.
	names := map[string]bool{}
	for _, st := range shippedTemplates() {
		names[st.input.Name] = true
	}
	for _, k := range NodeKinds() {
		if k.Name == "" || kindName(k.Kind) != k.Name || (k.Template != "" && !names[k.Template]) {
			t.Errorf("kind %+v", k)
		}
	}
}

// A template linked to a kind of node applies to every node of that kind,
// also to one that joins later, and a host without any template is counted.
func TestLinkByNodeKind(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	node := func(name string, f *protocol.Facts) uuid.UUID {
		t.Helper()
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ($1, 'app') RETURNING id`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if f != nil {
			raw, _ := json.Marshal(f)
			if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, $2, $3, now())`, id, name, raw); err != nil {
				t.Fatal(err)
			}
		}
		s.forgetKinds()
		return id
	}
	node("ct-01", &protocol.Facts{Virtualization: "lxc"})
	node("vm-01", &protocol.Facts{Virtualization: "kvm"})
	node("pve-01", &protocol.Facts{Virtualization: "none", Proxmox: &protocol.PVEFacts{Node: "pve-01"}})
	node("silent-01", nil) // the agent never reported: no kind

	tpl, err := s.CreateTemplate(ctx, admin, TemplateInput{Name: "Containers"})
	if err != nil {
		t.Fatal(err)
	}
	kind := func(k string) *string { return &k }
	for _, bad := range []LinkInput{
		{NodeKind: kind("mainframe")},
		{NodeKind: kind(KindLXC), Role: kind("app")},
		{},
	} {
		var ve *ValidationError
		if _, err := s.CreateLink(ctx, admin, tpl.ID, bad); !errors.As(err, &ve) {
			t.Errorf("accepted %+v: %v", bad, err)
		}
	}
	link, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{NodeKind: kind(KindLXC)})
	if err != nil {
		t.Fatal(err)
	}
	if link.NodeKind == nil || *link.NodeKind != KindLXC || link.Target != "elke LXC-container" {
		t.Fatalf("link %+v", link)
	}
	if _, err := s.CreateLink(ctx, admin, tpl.ID, LinkInput{NodeKind: kind(KindLXC)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("the same link twice: %v", err)
	}

	applied := func() map[string][]string {
		t.Helper()
		hosts, err := s.ListHosts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{}
		for _, h := range hosts {
			out[h.Name] = h.Templates
		}
		// The engine sees the same.
		cfg, err := s.loadConfig(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range cfg.hosts {
			if len(h.templates) != len(out[h.name]) {
				t.Errorf("%s: the engine applies %d templates, the list %v", h.name, len(h.templates), out[h.name])
			}
		}
		return out
	}
	got := applied()
	if !slices.Equal(got["ct-01"], []string{"Containers"}) || len(got["vm-01"]) != 0 || len(got["pve-01"]) != 0 || len(got["silent-01"]) != 0 {
		t.Fatalf("applied: %v", got)
	}
	// A container that joins later gets the template by itself.
	node("ct-02", &protocol.Facts{Virtualization: "lxc"})
	if got = applied(); !slices.Equal(got["ct-02"], []string{"Containers"}) {
		t.Fatalf("new node: %v", got)
	}

	// The item counts the hosts without a template and names them.
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r := s.newBuiltinRun(ctx, time.Now())
	r.cfg = cfg
	var ct *engHost
	for _, h := range cfg.hosts {
		if h.name == "ct-01" {
			ct = h
		}
	}
	for key, want := range map[string]string{"cf.mon.hosts.untemplated": "3", "cf.mon.hosts.untemplated.list": "pve-01, silent-01, vm-01"} {
		if v, err := r.value(ct, key); err != nil || v != want {
			t.Errorf("%s = %q (%v), want %q", key, v, err, want)
		}
	}
	if l := untemplatedList([]string{"a", "b", "c"}, 2); l != "a, b en nog 1 andere" {
		t.Errorf("long list: %q", l)
	}

	// Removing the link takes the template away again.
	if err := s.DeleteLink(ctx, admin, link.ID); err != nil {
		t.Fatal(err)
	}
	if got = applied(); len(got["ct-01"]) != 0 {
		t.Fatalf("after unlinking: %v", got)
	}
}

// A new installation links the shipped templates to their kind of node; an
// existing one keeps its own links until it asks for the defaults.
func TestDefaultKindLinks(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	s := NewService(pool, events.NewWriter(store.New(pool), log), log)
	admin := events.Actor{Type: "user", ID: uuid.NewString()}

	count := func() (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM mon_template_links WHERE node_kind IS NOT NULL`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	withTemplate := 0
	for _, k := range NodeKinds() {
		if k.Template != "" {
			withTemplate++
		}
	}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != withTemplate {
		t.Fatalf("new installation: %d links by kind, want %d", n, withTemplate)
	}
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO nodes (hostname, role) VALUES ('ct-01', 'app') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO node_facts (node_id, hash, facts, collected_at) VALUES ($1, 'x', '{"virtualization":"lxc"}', now())`, id); err != nil {
		t.Fatal(err)
	}
	s.forgetKinds()
	hosts, err := s.ListHosts(ctx)
	if err != nil || len(hosts) != 1 || !slices.Contains(hosts[0].Templates, "ClusterForge LXC-container") {
		t.Fatalf("new node on a new installation: %+v %v", hosts, err)
	}

	// Links that were removed stay removed when the templates are written
	// again, as after an update.
	if _, err := pool.Exec(ctx, `DELETE FROM mon_template_links`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE mon_templates SET version = '0'`); err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureShipped(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(); n != 0 {
		t.Fatalf("update: %d links came back", n)
	}
	// Asking for the defaults makes them once.
	made, err := s.LinkDefaults(ctx, admin)
	if err != nil || len(made) != withTemplate {
		t.Fatalf("defaults: %d links %v", len(made), err)
	}
	if made, err = s.LinkDefaults(ctx, admin); err != nil || len(made) != 0 {
		t.Fatalf("defaults twice: %d links %v", len(made), err)
	}
}

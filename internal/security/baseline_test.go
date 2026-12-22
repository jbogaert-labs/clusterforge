package security

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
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

// baselineBus speelt een agent met protocol 44 na: de audit volgt wat de
// fixes veranderden.
type baselineBus struct {
	mu       sync.Mutex
	audit    map[uuid.UUID]*protocol.SecurityAudit
	fixes    map[uuid.UUID][][]string
	confirms int
	rollback int
	pending  map[uuid.UUID]bool
}

func (b *baselineBus) Security(_ context.Context, id uuid.UUID, req protocol.SecurityRequest) (protocol.SecurityResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a := b.audit[id]
	switch req.Op {
	case protocol.SecurityOpAudit:
		cp := *a
		return protocol.SecurityResponse{Audit: &cp}, nil
	case protocol.SecurityOpFix:
		b.fixes[id] = append(b.fixes[id], req.Fix.Rules)
		res := &protocol.FixResult{}
		for _, r := range req.Fix.Rules {
			switch r {
			case "ssh-root-login":
				a.SSHD["permitrootlogin"] = "without-password"
				res.SSHPending = true
			case "net-redirects":
				a.Sysctl["net.ipv4.conf.all.accept_redirects"] = "0"
			}
			res.Outcomes = append(res.Outcomes, protocol.FixOutcome{Rule: r, OK: true, Changed: []string{"ok"}})
		}
		if res.SSHPending {
			at := time.Now().Add(5 * time.Minute)
			res.RollbackAt = &at
			b.pending[id] = true
		}
		return protocol.SecurityResponse{Fix: res}, nil
	case protocol.SecurityOpFixConfirm:
		b.confirms++
		b.pending[id] = false
		return protocol.SecurityResponse{}, nil
	case protocol.SecurityOpFixRollback:
		b.rollback++
		b.pending[id] = false
		a.SSHD["permitrootlogin"] = "yes"
		return protocol.SecurityResponse{}, nil
	}
	return protocol.SecurityResponse{Error: "?"}, nil
}

func setFacts(t *testing.T, s *Service, id uuid.UUID, f protocol.Facts) {
	t.Helper()
	raw, _ := json.Marshal(f)
	if _, err := s.pool.Exec(context.Background(), `UPDATE node_facts SET facts = $2 WHERE node_id = $1`, id, raw); err != nil {
		t.Fatal(err)
	}
}

func TestBaseline(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(store.New(pool), log)

	ct := seed(t, pool, "ct01", protocol.SecurityFixSince)
	pve := seed(t, pool, "pve01", protocol.SecurityFixSince)
	opn := seed(t, pool, "opnsense", protocol.SecurityFixSince)
	bad := func() *protocol.SecurityAudit {
		a := goodAudit()
		a.SSHD["permitrootlogin"] = "yes"
		a.SSHD["passwordauthentication"] = "yes"
		a.Sysctl["net.ipv4.conf.all.accept_redirects"] = "1"
		return a
	}
	bus := &baselineBus{audit: map[uuid.UUID]*protocol.SecurityAudit{ct: bad(), pve: bad(), opn: bad()},
		fixes: map[uuid.UUID][][]string{}, pending: map[uuid.UUID]bool{}}
	s := NewService(pool, ev, bus, log)
	s.BaselineSettle = 0
	reach := true
	dials := 0
	s.DialSSH = func(context.Context, string, string) (string, error) {
		dials++
		if !reach && dials > 1 {
			return "", errors.New("connection refused")
		}
		return "SSH-2.0-OpenSSH_10.0p2 Debian-7", nil
	}
	setFacts(t, s, ct, protocol.Facts{Hostname: "ct01", OS: protocol.OSInfo{ID: "debian", Codename: "trixie"}, Virtualization: "lxc"})
	setFacts(t, s, pve, protocol.Facts{Hostname: "pve01", OS: protocol.OSInfo{ID: "debian", Codename: "trixie"}, Proxmox: &protocol.PVEFacts{Node: "pve01"}})
	setFacts(t, s, opn, protocol.Facts{Hostname: "opnsense", OS: protocol.OSInfo{ID: "freebsd"}})

	// A new installation only proposes; the administrator switches LXC to
	// automatic.
	if _, err := s.SetBaseline(ctx, events.System(), nil, BaselineProfile{Scope: KindLXC, Mode: BaselineAuto, SSH: true, Sysctl: true,
		Files: true, Services: true}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.BaselineTick(ctx); err != nil {
		t.Fatal(err)
	}
	// Alleen de LXC: Proxmox-host is voorstel, OPNsense nooit.
	if len(bus.fixes[pve]) != 0 || len(bus.fixes[opn]) != 0 {
		t.Fatalf("pve/opnsense aangepast: %v %v", bus.fixes[pve], bus.fixes[opn])
	}
	if len(bus.fixes[ct]) != 1 {
		t.Fatalf("ct01: %v", bus.fixes[ct])
	}
	got := bus.fixes[ct][0]
	if !slices.Contains(got, "ssh-root-login") || !slices.Contains(got, "net-redirects") || slices.Contains(got, "ssh-password-auth") {
		t.Fatalf("regels = %v (wachtwoorden zijn opt-in)", got)
	}
	if bus.confirms != 1 || bus.rollback != 0 {
		t.Fatalf("bevestigd %d, teruggedraaid %d", bus.confirms, bus.rollback)
	}
	runs, err := s.FixRuns(ctx)
	if err != nil || len(runs) != 1 || !runs[0].Auto || runs[0].Status != FixConfirmed || !strings.Contains(runs[0].CheckNote, "poort 22 antwoordt") {
		t.Fatalf("runs: %v %+v", err, runs)
	}

	o, err := s.Baseline(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]BaselineNode{}
	for _, n := range o.Nodes {
		by[n.Hostname] = n
	}
	if by["ct01"].Kind != KindLXC || len(by["ct01"].Pending) != 0 {
		t.Errorf("ct01 = %+v", by["ct01"])
	}
	if by["pve01"].Kind != KindPVEHost || by["pve01"].Mode != BaselineSuggest || !slices.Contains(by["pve01"].Pending, "ssh-root-login") {
		t.Errorf("pve01 = %+v", by["pve01"])
	}
	if by["opnsense"].Kind != KindAppliance || by["opnsense"].Note == "" {
		t.Errorf("opnsense = %+v", by["opnsense"])
	}

	// Opt-in wachtwoorden en drift: iemand zet root weer aan; de controle
	// na het herladen ziet poort 22 niet meer → terugdraaien.
	if _, err := s.SetBaseline(ctx, events.System(), nil, BaselineProfile{Scope: KindLXC, Mode: BaselineAuto, SSH: true, Sysctl: true,
		Files: true, Services: true, PasswordAuth: true}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.pool.Exec(ctx, `UPDATE security_fix_runs SET created_at = now() - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	bus.mu.Lock()
	bus.audit[ct].SSHD["permitrootlogin"] = "yes"
	bus.mu.Unlock()
	if _, err := s.pool.Exec(ctx, `UPDATE security_hardening SET collected_at = now() - interval '2 hours'`); err != nil {
		t.Fatal(err)
	}
	reach, dials = false, 0
	if err := s.BaselineTick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(bus.fixes[ct]) != 2 || !slices.Contains(bus.fixes[ct][1], "ssh-password-auth") || bus.rollback != 1 {
		t.Fatalf("drift: fixes %v, teruggedraaid %d", bus.fixes[ct], bus.rollback)
	}
	o, err = s.Baseline(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range o.Nodes {
		if n.Hostname != "ct01" {
			continue
		}
		if len(n.Held) == 0 || !strings.Contains(n.Held[0].Cause, "antwoordt niet meer") {
			t.Fatalf("ct01 na terugdraaien = %+v", n)
		}
	}
	// Volgende ronde: in wachttijd, niet opnieuw proberen.
	if err := s.BaselineTick(ctx); err != nil {
		t.Fatal(err)
	}
	if len(bus.fixes[ct]) != 2 {
		t.Fatalf("opnieuw geprobeerd tijdens de wachttijd: %v", bus.fixes[ct])
	}

	// Cluster-profiel uit wint van de soort.
	var cl uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (name, slug, type, environment) VALUES ('Test', 'test', 'generic', 'lab') RETURNING id`).Scan(&cl); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE nodes SET cluster_id = $1 WHERE id = $2`, cl, ct); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetBaseline(ctx, events.System(), nil, BaselineProfile{ClusterID: &cl, Mode: BaselineOff}, false); err != nil {
		t.Fatal(err)
	}
	o, _ = s.Baseline(ctx)
	for _, n := range o.Nodes {
		if n.Hostname == "ct01" && (n.Mode != BaselineOff || n.Profile != "cluster:"+cl.String()) {
			t.Fatalf("cluster-profiel: %+v", n)
		}
	}
	if _, err := s.SetBaseline(ctx, events.System(), nil, BaselineProfile{Scope: "raar", Mode: BaselineAuto}, false); err == nil {
		t.Fatal("onbekende scope aanvaard")
	}
}

func TestHardeningOSExceptions(t *testing.T) {
	a := goodAudit()
	a.UID0 = []string{"root", "toor"}
	a.AppArmor = ""
	a.Services = map[string]string{"rpcbind": "active"}
	a.Mounts = map[string]string{"/dev/shm": "rw"}
	res, _, _ := EvaluateHardening(HardeningContext{Audit: a, FreeBSD: true, PVEHost: true, LXC: true})
	got := map[string]string{}
	for _, r := range res {
		got[r.ID] = r.Result
	}
	for id, want := range map[string]string{"acc-uid0": ResultPass, "kern-apparmor": ResultSkip, "svc-timesync": ResultSkip, "svc-auditd": ResultSkip,
		"svc-extra": ResultPass, "mnt-shm": ResultSkip} {
		if got[id] != want {
			t.Errorf("%s = %s, wil %s", id, got[id], want)
		}
	}
	// Zonder uitzondering: toor op Linux, rpcbind op een gewone node.
	res, _, _ = EvaluateHardening(HardeningContext{Audit: a})
	for _, r := range res {
		if (r.ID == "acc-uid0" || r.ID == "svc-extra" || r.ID == "mnt-shm") && r.Result != ResultFail {
			t.Errorf("%s = %s zonder uitzondering", r.ID, r.Result)
		}
	}
}

func TestBaselineRules(t *testing.T) {
	p := DefaultBaseline(KindVM)
	rules := p.BaselineRules()
	if slices.Contains(rules, "ssh-password-auth") || !slices.Contains(rules, "ssh-weak-crypto") || !slices.Contains(rules, "kern-aslr") {
		t.Fatalf("standaard = %v", rules)
	}
	p.PasswordAuth = true
	if !slices.Contains(p.BaselineRules(), "ssh-password-auth") {
		t.Fatal("opt-in wachtwoorden ontbreekt")
	}
	p.SSH = false
	if err := p.validate(); err == nil {
		t.Fatal("wachtwoorden zonder SSH aanvaard")
	}
	if DefaultBaseline(KindPVEHost).Mode != BaselineSuggest {
		t.Fatal("Proxmox-host moet voorstel zijn")
	}
}

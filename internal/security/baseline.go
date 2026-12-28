package security

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Baseline (plugin verharding-baseline: "kan je dat laten
// fixen door clusterforge? default door alle agents"). De veilige regels
// uit Kwetsbaarheden → Verharding (protocol.FixableRules) worden op elke
// node standaard afgedwongen en bewaakt, ook op nieuwe nodes, zonder per
// node aan te vinken. De baseline gebruikt de bestaande oplossingen van
// fase 27 M6 (protocol 44): geen agentupdate nodig.
//
// SSH houdt de terugdraaitimer van M6, maar in plaats van handmatig
// bevestigen controleert ClusterForge zelf: sshd -t (de agent weigert een
// config die sshd afkeurt), de agent antwoordt na het herladen, sshd -T
// geeft de nieuwe instellingen en, als ClusterForge poort 22 vooraf kon
// bereiken, antwoordt sshd daar nog. Slaagt één ervan niet, dan draait
// ClusterForge meteen terug; antwoordt de agent helemaal niet meer, dan
// doet de timer op de node het zelf.

// Standen van een profiel.
const (
	BaselineAuto    = "auto"
	BaselineSuggest = "voorstel"
	BaselineOff     = "uit"
)

// Soorten nodes met een eigen profiel. Een appliance (OPNsense, TrueNAS)
// doet nooit mee: die beheert zijn eigen configuratie.
const (
	KindLXC       = "lxc"
	KindVM        = "vm"
	KindPVEHost   = "pvehost"
	KindAppliance = "appliance"
)

// BaselineKinds zijn de soorten met een profiel, in schermvolgorde.
var BaselineKinds = []string{KindLXC, KindVM, KindPVEHost}

// BaselineProfile zegt wat de baseline op een soort node of een cluster
// doet.
type BaselineProfile struct {
	// Scope: lxc, vm, pvehost of cluster:<uuid>.
	Scope       string     `json:"scope"`
	ClusterID   *uuid.UUID `json:"cluster_id"`
	ClusterName string     `json:"cluster_name,omitempty"`
	Mode        string     `json:"mode"`
	SSH         bool       `json:"ssh"`
	Sysctl      bool       `json:"sysctl"`
	Files       bool       `json:"files"`
	Services    bool       `json:"services"`
	// PasswordAuth: ook PasswordAuthentication no (aparte opt-in; alleen
	// als er een authorized_keys is, zie de agent).
	PasswordAuth bool `json:"password_auth"`
	// Builtin: er is geen rij; dit is de ingebouwde standaard.
	Builtin   bool       `json:"builtin"`
	UpdatedBy string     `json:"updated_by,omitempty"`
	UpdatedAt *time.Time `json:"updated_at,omitempty"`
}

// DefaultBaseline is the built-in default: every safe rule, as a proposal.
// A new installation changes nothing on a node until an administrator sets
// a profile to automatic. Installations from before this default got
// explicit automatic profiles for LXC and VM in a migration, so they keep
// working as before.
func DefaultBaseline(kind string) BaselineProfile {
	return BaselineProfile{Scope: kind, Mode: BaselineSuggest, SSH: true, Sysctl: true, Files: true, Services: true, Builtin: true}
}

func nodeKind(n Node) string {
	switch {
	case n.appliance || n.freebsd:
		return KindAppliance
	case n.pve:
		return KindPVEHost
	case n.Virtualization == "lxc":
		return KindLXC
	}
	return KindVM
}

func (n Node) hardeningContext(a *protocol.SecurityAudit) HardeningContext {
	return HardeningContext{Audit: a, LXC: n.Virtualization == "lxc", Docker: n.docker, Router: n.router, FreeBSD: n.freebsd, PVEHost: n.pve}
}

// ruleEnabled: hoort een oplosbare regel bij dit profiel?
func (p BaselineProfile) ruleEnabled(rule string) bool {
	switch {
	case rule == "ssh-password-auth":
		return p.SSH && p.PasswordAuth
	case strings.HasPrefix(rule, "ssh-"):
		return p.SSH
	case strings.HasPrefix(rule, "file-"):
		return p.Files
	case strings.HasPrefix(rule, "net-"), strings.HasPrefix(rule, "kern-"):
		return p.Sysctl
	case strings.HasPrefix(rule, "svc-"):
		return p.Services
	}
	return false
}

// BaselineRules zijn de regels die het profiel afdwingt.
func (p BaselineProfile) BaselineRules() []string {
	var out []string
	for _, r := range protocol.FixableRules {
		if p.ruleEnabled(r) {
			out = append(out, r)
		}
	}
	return out
}

func (p BaselineProfile) validate() error {
	switch p.Mode {
	case BaselineAuto, BaselineSuggest, BaselineOff:
	default:
		return &FieldError{"Kies auto, voorstel of uit."}
	}
	if p.PasswordAuth && !p.SSH {
		return &FieldError{"Wachtwoorden uitzetten kan alleen als SSH in het profiel staat."}
	}
	return nil
}

// BaselineHold is een regel die de baseline even niet opnieuw probeert,
// met de oorzaak.
type BaselineHold struct {
	Rule  string    `json:"rule"`
	Cause string    `json:"cause"`
	Until time.Time `json:"until"`
}

// BaselineNode is de stand van de baseline op één node.
type BaselineNode struct {
	NodeID      uuid.UUID  `json:"node_id"`
	Hostname    string     `json:"hostname"`
	ClusterID   *uuid.UUID `json:"cluster_id"`
	ClusterName string     `json:"cluster_name"`
	Kind        string     `json:"kind"`
	// Profile is de scope van het profiel dat geldt.
	Profile string `json:"profile"`
	Mode    string `json:"mode"`
	// Pending: regels die nog fout staan en die de baseline oplost (of bij
	// voorstel zou oplossen).
	Pending []string       `json:"pending"`
	Held    []BaselineHold `json:"held"`
	LastRun *FixRun        `json:"last_run"`
	// Note zegt waarom de baseline hier niets doet.
	Note string `json:"note"`
}

// BaselineOverview is de kaart Baseline op Verharding.
type BaselineOverview struct {
	Profiles []BaselineProfile `json:"profiles"`
	Nodes    []BaselineNode    `json:"nodes"`
	Rules    []string          `json:"rules"`
}

type baselineProfiles struct {
	kinds    map[string]BaselineProfile
	clusters map[uuid.UUID]BaselineProfile
}

func (bp baselineProfiles) For(n Node) BaselineProfile {
	if n.ClusterID != nil {
		if p, ok := bp.clusters[*n.ClusterID]; ok {
			return p
		}
	}
	if p, ok := bp.kinds[n.Kind]; ok {
		return p
	}
	return DefaultBaseline(n.Kind)
}

func (s *Service) baselineProfiles(ctx context.Context) (baselineProfiles, error) {
	out := baselineProfiles{kinds: map[string]BaselineProfile{}, clusters: map[uuid.UUID]BaselineProfile{}}
	for _, k := range BaselineKinds {
		out.kinds[k] = DefaultBaseline(k)
	}
	rows, err := s.pool.Query(ctx, `
SELECT b.scope, b.cluster_id, coalesce(c.name, ''), b.mode, b.ssh, b.sysctl, b.files, b.services, b.password_auth,
       coalesce(u.username, ''), b.updated_at
FROM hardening_baseline b
LEFT JOIN clusters c ON c.id = b.cluster_id
LEFT JOIN users u ON u.id = b.updated_by
ORDER BY lower(coalesce(c.name, b.scope))`)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var p BaselineProfile
		var at time.Time
		if err := rows.Scan(&p.Scope, &p.ClusterID, &p.ClusterName, &p.Mode, &p.SSH, &p.Sysctl, &p.Files, &p.Services, &p.PasswordAuth,
			&p.UpdatedBy, &at); err != nil {
			return out, err
		}
		p.UpdatedAt = &at
		if p.ClusterID != nil {
			out.clusters[*p.ClusterID] = p
		} else {
			out.kinds[p.Scope] = p
		}
	}
	return out, rows.Err()
}

// SetBaseline bewaart een profiel. Voor een cluster met reset=true valt
// het cluster terug op het profiel van zijn soort node; voor een soort
// node op de ingebouwde standaard.
func (s *Service) SetBaseline(ctx context.Context, actor events.Actor, userID *uuid.UUID, p BaselineProfile, reset bool) (BaselineOverview, error) {
	var name string
	switch {
	case p.ClusterID != nil:
		if err := s.pool.QueryRow(ctx, `SELECT name FROM clusters WHERE id = $1`, *p.ClusterID).Scan(&name); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return BaselineOverview{}, ErrNotFound
			}
			return BaselineOverview{}, err
		}
		p.Scope = "cluster:" + p.ClusterID.String()
	case slices.Contains(BaselineKinds, p.Scope):
		name = p.Scope
	default:
		return BaselineOverview{}, &FieldError{"Kies een soort node (lxc, vm, pvehost) of een cluster."}
	}
	if reset {
		if _, err := s.pool.Exec(ctx, `DELETE FROM hardening_baseline WHERE scope = $1`, p.Scope); err != nil {
			return BaselineOverview{}, err
		}
	} else {
		if err := p.validate(); err != nil {
			return BaselineOverview{}, err
		}
		if _, err := s.pool.Exec(ctx, `
INSERT INTO hardening_baseline (scope, cluster_id, mode, ssh, sysctl, files, services, password_auth, updated_by, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())
ON CONFLICT (scope) DO UPDATE SET mode = $3, ssh = $4, sysctl = $5, files = $6, services = $7, password_auth = $8, updated_by = $9, updated_at = now()`,
			p.Scope, p.ClusterID, p.Mode, p.SSH, p.Sysctl, p.Files, p.Services, p.PasswordAuth, userID); err != nil {
			return BaselineOverview{}, err
		}
	}
	s.event(ctx, actor, "settings", "baseline-"+p.Scope, p.ClusterID, "security.baseline_changed", map[string]any{"scope": p.Scope, "name": name,
		"reset": reset, "mode": p.Mode, "ssh": p.SSH, "sysctl": p.Sysctl, "files": p.Files, "services": p.Services, "password_auth": p.PasswordAuth})
	s.mu.Lock()
	s.baselineNow = true
	s.mu.Unlock()
	return s.Baseline(ctx)
}

// results leest de laatste uitkomsten van de verharding van een node.
func (s *Service) results(ctx context.Context, id uuid.UUID) ([]RuleResult, *protocol.SecurityAudit, error) {
	var raw, audit []byte
	err := s.pool.QueryRow(ctx, `SELECT results, audit FROM security_hardening WHERE node_id = $1`, id).Scan(&raw, &audit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	var out []RuleResult
	_ = json.Unmarshal(raw, &out)
	var a *protocol.SecurityAudit
	if len(audit) > 0 {
		a = &protocol.SecurityAudit{}
		if json.Unmarshal(audit, a) != nil {
			a = nil
		}
	}
	return out, a, nil
}

// Wachttijden: na een mislukte of teruggedraaide poging probeert de
// baseline die regel BaselineBackoff niet opnieuw; na een geslaagde poging
// die de controle toch nog fout ziet BaselineRecheck.
const (
	BaselineBackoff = 12 * time.Hour
	BaselineRecheck = time.Hour
)

// holds zijn de regels die de baseline op deze node even laat rusten.
func (s *Service) holds(ctx context.Context, id uuid.UUID, now time.Time) (map[string]BaselineHold, *FixRun, error) {
	runs, err := s.fixRuns(ctx, "WHERE r.node_id = $1 AND r.auto AND r.created_at > $2", id, now.Add(-BaselineBackoff))
	if err != nil {
		return nil, nil, err
	}
	out := map[string]BaselineHold{}
	var last *FixRun
	if len(runs) > 0 {
		last = &runs[0]
	}
	// Oudste eerst, zodat de nieuwste poging de oorzaak bepaalt.
	for i := len(runs) - 1; i >= 0; i-- {
		f := runs[i]
		failedUntil, okUntil := f.CreatedAt.Add(BaselineBackoff), f.CreatedAt.Add(BaselineRecheck)
		byRule := map[string]protocol.FixOutcome{}
		for _, o := range f.Outcomes {
			byRule[o.Rule] = o
		}
		for _, r := range f.Rules {
			o, seen := byRule[r]
			switch {
			case f.Status == FixRolledBack || f.Status == FixExpired:
				if strings.HasPrefix(r, "ssh-") {
					cause := "SSH-wijziging teruggedraaid"
					if f.CheckNote != "" {
						cause += ": " + f.CheckNote
					}
					out[r] = BaselineHold{Rule: r, Cause: cause, Until: failedUntil}
				} else if now.Before(okUntil) {
					out[r] = BaselineHold{Rule: r, Cause: "toegepast; wacht op de volgende controle", Until: okUntil}
				}
			case f.Error != "":
				out[r] = BaselineHold{Rule: r, Cause: f.Error, Until: failedUntil}
			case seen && !o.OK:
				out[r] = BaselineHold{Rule: r, Cause: orDash(o.Error), Until: failedUntil}
			case now.Before(okUntil):
				out[r] = BaselineHold{Rule: r, Cause: "toegepast, maar de controle zag het nog niet; opnieuw na " + okUntil.Local().Format("15:04"),
					Until: okUntil}
			default:
				delete(out, r)
			}
		}
	}
	for r, h := range out {
		if !now.Before(h.Until) {
			delete(out, r)
		}
	}
	return out, last, nil
}

// baselineState rekent uit wat de baseline op een node zou doen.
func (s *Service) baselineState(ctx context.Context, n Node, p BaselineProfile, now time.Time) (BaselineNode, error) {
	bn := BaselineNode{NodeID: n.NodeID, Hostname: n.Hostname, ClusterID: n.ClusterID, ClusterName: n.ClusterName, Kind: n.Kind,
		Profile: p.Scope, Mode: p.Mode, Pending: []string{}, Held: []BaselineHold{}}
	switch {
	case n.Kind == KindAppliance:
		bn.Mode, bn.Note = BaselineOff, "OPNsense en TrueNAS beheren hun eigen configuratie; alleen tonen"
		return bn, nil
	case p.Mode == BaselineOff:
		bn.Note = "baseline staat uit voor dit profiel"
		return bn, nil
	case n.Protocol < protocol.SecurityFixSince:
		bn.Note = fmt.Sprintf("agent te oud (protocol %d, nodig %d): werk hem bij via Nodes → Agents bijwerken", n.Protocol, protocol.SecurityFixSince)
	case !n.Online:
		bn.Note = "offline"
	}
	results, _, err := s.results(ctx, n.NodeID)
	if err != nil {
		return bn, err
	}
	held, last, err := s.holds(ctx, n.NodeID, now)
	if err != nil {
		return bn, err
	}
	bn.LastRun = last
	for _, r := range results {
		if r.Result != ResultFail || !slices.Contains(protocol.FixableRules, r.ID) || !p.ruleEnabled(r.ID) {
			continue
		}
		if h, ok := held[r.ID]; ok {
			bn.Held = append(bn.Held, h)
			continue
		}
		bn.Pending = append(bn.Pending, r.ID)
	}
	if results == nil && bn.Note == "" {
		bn.Note = "nog niet gecontroleerd"
	}
	return bn, nil
}

// Baseline is de stand op alle nodes.
func (s *Service) Baseline(ctx context.Context) (BaselineOverview, error) {
	profs, err := s.baselineProfiles(ctx)
	if err != nil {
		return BaselineOverview{}, err
	}
	o := BaselineOverview{Profiles: []BaselineProfile{}, Nodes: []BaselineNode{}, Rules: protocol.FixableRules}
	for _, k := range BaselineKinds {
		o.Profiles = append(o.Profiles, profs.kinds[k])
	}
	for _, p := range profs.clusters {
		o.Profiles = append(o.Profiles, p)
	}
	slices.SortStableFunc(o.Profiles[len(BaselineKinds):], func(a, b BaselineProfile) int {
		return strings.Compare(strings.ToLower(a.ClusterName), strings.ToLower(b.ClusterName))
	})
	nodes, err := s.nodes(ctx, "")
	if err != nil {
		return o, err
	}
	now := s.Now()
	for _, n := range nodes {
		bn, err := s.baselineState(ctx, n, profs.For(n), now)
		if err != nil {
			return o, err
		}
		o.Nodes = append(o.Nodes, bn)
	}
	return o, nil
}

// BaselineLoop draait de baseline elke BaselineEvery (plugin
// verharding-baseline, lus "baseline").
func (s *Service) BaselineLoop(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(45 * time.Second):
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var last time.Time
	for {
		s.mu.Lock()
		now := s.baselineNow
		s.baselineNow = false
		s.mu.Unlock()
		if now || time.Since(last) >= s.BaselineEvery {
			last = time.Now()
			if err := s.BaselineTick(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("baseline round failed", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// BaselineTick is één ronde: verouderde controles opnieuw (drift zien),
// daarna per node de regels die fout staan oplossen, hoogstens
// BaselineBatch nodes per ronde en één node tegelijk.
func (s *Service) BaselineTick(ctx context.Context) error {
	s.baseMu.Lock()
	defer s.baseMu.Unlock()
	profs, err := s.baselineProfiles(ctx)
	if err != nil {
		return err
	}
	nodes, err := s.nodes(ctx, "")
	if err != nil {
		return err
	}
	now := s.Now()
	audits, changes := 0, 0
	for _, n := range nodes {
		p := profs.For(n)
		if n.Kind == KindAppliance || p.Mode == BaselineOff || !n.Online || n.Protocol < protocol.SecurityFixSince || !n.AuditSupported {
			continue
		}
		// Drift: de baseline houdt de controle vers (elk uur in plaats van
		// elke 6 uur), zodat een teruggezette instelling snel hersteld is.
		if n.AuditAt == nil || now.Sub(*n.AuditAt) >= s.BaselineAuditEvery {
			if n.auditErrorAt != nil && now.Sub(*n.auditErrorAt) < s.InventoryRetry {
				continue
			}
			if audits >= s.BaselineBatch*2 {
				continue
			}
			audits++
			if err := s.harden(ctx, n); err != nil {
				s.log.Debug("baseline: reading hardening failed", "node", n.Hostname, "err", err)
				continue
			}
		}
		if p.Mode != BaselineAuto {
			continue
		}
		bn, err := s.baselineState(ctx, n, p, now)
		if err != nil {
			return err
		}
		if len(bn.Pending) == 0 || bn.Note != "" {
			continue
		}
		if s.Freeze.Hold(ctx, n.Hostname) != "" {
			// The rules stay pending; Toepassen by hand still works.
			continue
		}
		if changes >= s.BaselineBatch {
			break
		}
		changes++
		if err := s.baselineApply(ctx, n, bn.Pending); err != nil {
			s.log.Warn("applying the baseline failed", "node", n.Hostname, "err", err)
		}
	}
	return nil
}

func sshPort(a *protocol.SecurityAudit) string {
	if a != nil && a.SSHD != nil {
		if p := strings.Fields(a.SSHD["port"]); len(p) > 0 && p[0] != "" {
			return p[0]
		}
	}
	return "22"
}

// dialSSH leest de banner van sshd.
func dialSSH(ctx context.Context, addr, port string) (string, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(addr, port))
	if err != nil {
		return "", err
	}
	defer func() { _ = c.Close() }()
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 255)
	k, err := c.Read(buf)
	if err != nil && k == 0 {
		return "", err
	}
	line := strings.TrimSpace(strings.SplitN(string(buf[:k]), "\n", 2)[0])
	if !strings.HasPrefix(line, "SSH-") {
		return "", fmt.Errorf("geen SSH-banner (%q)", line)
	}
	return line, nil
}

// baselineApply lost de regels op één node op; SSH met automatische
// controle in plaats van bevestigen.
func (s *Service) baselineApply(ctx context.Context, n Node, rules []string) error {
	ssh := slices.ContainsFunc(rules, func(r string) bool { return strings.HasPrefix(r, "ssh-") })
	port, reachable := "22", false
	if ssh {
		_, audit, err := s.results(ctx, n.NodeID)
		if err != nil {
			return err
		}
		port = sshPort(audit)
		if n.Address != "" {
			_, err := s.DialSSH(ctx, n.Address, port)
			reachable = err == nil
		}
	}
	run, err := s.applyFixes(ctx, events.System(), nil, n.NodeID, rules, s.BaselineRollback, true)
	if err != nil {
		return err
	}
	s.event(ctx, events.System(), "node", n.NodeID.String(), n.ClusterID, "security.baseline_applied", map[string]any{"hostname": n.Hostname,
		"rules": rules, "status": run.Status, "error": run.Error})
	if run.Status != FixWaiting {
		return nil
	}
	note, ok := s.sshCheck(ctx, n, port, reachable)
	if _, err := s.pool.Exec(ctx, `UPDATE security_fix_runs SET check_note = $2 WHERE id = $1`, run.ID, note); err != nil {
		return err
	}
	if _, err := s.FinishFix(ctx, events.System(), run.ID, ok); err != nil {
		return fmt.Errorf("SSH-controle %v, afronden mislukt (de timer op de node draait terug): %w", ok, err)
	}
	if ok {
		s.event(ctx, events.System(), "node", n.NodeID.String(), n.ClusterID, "security.baseline_ssh_kept", map[string]any{"hostname": n.Hostname,
			"check": note})
		if err := s.harden(ctx, n); err != nil {
			s.log.Debug("baseline: checking hardening after SSH failed", "node", n.Hostname, "err", err)
		}
	} else {
		s.event(ctx, events.System(), "node", n.NodeID.String(), n.ClusterID, "security.baseline_ssh_rolled_back", map[string]any{"hostname": n.Hostname,
			"check": note})
	}
	return nil
}

// sshCheck is de automatische controle na een SSH-wijziging. sshd -t
// deed de agent al vóór het herladen (anders was er niets gewijzigd).
func (s *Service) sshCheck(ctx context.Context, n Node, port string, reachable bool) (string, bool) {
	if s.BaselineSettle > 0 {
		select {
		case <-ctx.Done():
			return "server gestopt tijdens de controle", false
		case <-time.After(s.BaselineSettle):
		}
	}
	notes := []string{"sshd -t ok"}
	rctx, cancel := context.WithTimeout(ctx, protocol.SecurityRequestTimeout)
	res, err := s.bus.Security(rctx, n.NodeID, protocol.SecurityRequest{Op: protocol.SecurityOpAudit})
	cancel()
	if err == nil && res.Error != "" {
		err = errors.New(res.Error)
	}
	if err != nil {
		return "agent niet bereikbaar na herladen: " + err.Error(), false
	}
	notes = append(notes, "agent bereikbaar")
	if res.Audit == nil || len(res.Audit.SSHD) == 0 {
		return strings.Join(notes, ", ") + "; sshd -T gaf niets terug na herladen", false
	}
	notes = append(notes, "sshd -T ok")
	if !reachable {
		return strings.Join(notes, ", ") + "; poort " + port + " niet getest (ook vooraf niet bereikbaar vanaf ClusterForge)", true
	}
	banner, err := s.DialSSH(ctx, n.Address, port)
	if err != nil {
		return strings.Join(notes, ", ") + "; poort " + port + " antwoordt niet meer: " + err.Error(), false
	}
	return strings.Join(append(notes, "poort "+port+" antwoordt ("+banner+")"), ", "), true
}

package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Vangrails (Jonas 13/12: "is krachtig platform kan alles platleggen").
// De AI leest alleen en stelt voor; een beheerder drukt op Ja. Ook dan
// houden deze grenzen een fix tegen, voor elke bron (assistent, scan,
// diagnose, AI-API):
//
//   - de kill-switch: aan = niets van de AI gebeurt nog;
//   - nooit firewall of SSH: acties met Lockout staan niet in de lijst en
//     een shellcommando dat de firewall, SSH, gebruikers, het netwerk of de
//     agent raakt, wordt geweigerd;
//   - nooit meerdere clusterleden tegelijk: een storende actie (Disruptive)
//     op een heel cluster mag alleen als de knop zelf lid per lid werkt
//     (Rolling); op één lid alleen als de andere leden gezond zijn en er
//     geen andere taak of fix van de AI op het cluster loopt;
//   - eerst een snapshot: zie NeedsBackup en de HTTP-server.
//
// Elke weigering staat in het auditlog (kind guard) en in het logboek.

// GuardError is een fix die een vangrail tegenhoudt. Code: killed, lockout,
// cluster_wide, peer_unhealthy, busy, host_only.
type GuardError struct{ Code, Msg string }

func (e GuardError) Error() string { return e.Msg }

// lockoutRe herkent een shellcommando dat iemand kan buitensluiten of de
// machine onbereikbaar kan maken: firewall, SSH, gebruikers en wachtwoorden,
// het netwerk, de agent van ClusterForge, uitzetten, schijven wissen.
var lockoutRe = regexp.MustCompile(`(?i)(\b(ufw|iptables|ip6tables|nft|nftables|firewall-cmd|firewalld|ebtables|arptables|pfctl|shorewall|fail2ban-client|cscli\s+decisions\s+add)\b` +
	`|\bsshd?\b|\bssh\.(service|socket)\b|/etc/ssh|authorized_keys|\.ssh/` +
	`|\b(passwd|chpasswd|usermod|userdel|deluser|groupdel|chage|visudo|pam-auth-update)\b|/etc/(shadow|passwd|sudoers|pam\.d|hosts\.(allow|deny))` +
	`|\b(ifdown|ifup|netplan|nmcli|networkctl)\b|\bip\s+(link|addr|address|route|rule)\s+(set|del|delete|flush|add|replace)\b|/etc/network/|systemd-networkd|\bresolvectl\b|/etc/resolv\.conf` +
	`|\b(cf-agent|clusterforge-agent|keepalived)\b` +
	`|\b(shutdown|poweroff|halt|reboot|init\s+[06]|telinit)\b|systemctl\s+(poweroff|halt|reboot|kexec|isolate|rescue|emergency)` +
	`|\b(mkfs(\.\w+)?|wipefs|sgdisk|fdisk|parted|blkdiscard)\b|\bdd\b[^|;&]*\bof=/dev/|\brm\s+(-[a-z]*\s+)*(/|/\*|/etc|/var/lib)(\s|$)` +
	`|\b(pct|qm)\s+(stop|shutdown|destroy|reboot|set)\b|\bzfs\s+(destroy|rollback)\b|\bzpool\s+(destroy|offline|detach)\b)`)

// LockoutCommand geeft waarom een shellcommando niet mag, of "".
func LockoutCommand(script string) string {
	m := lockoutRe.FindString(script)
	if m == "" {
		return ""
	}
	return fmt.Sprintf("het commando raakt %q (firewall, SSH, gebruikers, netwerk, de agent, uitzetten of schijven); dat doet de AI nooit, ook niet na Ja. Doe het zelf via het juiste scherm", strings.TrimSpace(m))
}

var nodePathRe = regexp.MustCompile(`^/(?:nodes|docker/nodes|crowdsec/nodes|firewall/nodes)/([0-9a-fA-F-]{36})(?:/|$)`)
var jobPathRe = regexp.MustCompile(`^/jobs/([0-9a-fA-F-]{36})/retry$`)
var failoverPathRe = regexp.MustCompile(`^/failover-tests/([0-9a-fA-F-]{36})/runs$`)

// Targets is waar een actie op werkt.
type Targets struct {
	Nodes   []uuid.UUID
	Cluster *uuid.UUID
	// Whole: de actie werkt op een heel cluster (niet op één lid).
	Whole bool
}

func (a Action) body() map[string]any {
	var m map[string]any
	_ = json.Unmarshal(a.Body, &m)
	return m
}

// targets zoekt de nodes en het cluster van een actie: uit het pad, de body
// of (een taak, een failovertest, het herstel van een database) de
// database.
func (s *Service) targets(ctx context.Context, a Action) (Targets, error) {
	var t Targets
	if m := nodePathRe.FindStringSubmatch(a.Path); m != nil {
		if id, err := uuid.Parse(m[1]); err == nil {
			t.Nodes = append(t.Nodes, id)
		}
	}
	b := a.body()
	if ids, ok := b["node_ids"].([]any); ok {
		for _, v := range ids {
			if str, ok := v.(string); ok {
				if id, err := uuid.Parse(str); err == nil && !slices.Contains(t.Nodes, id) {
					t.Nodes = append(t.Nodes, id)
				}
			}
		}
	}
	if str, ok := b["cluster_id"].(string); ok {
		if id, err := uuid.Parse(str); err == nil {
			t.Cluster, t.Whole = &id, true
		}
	}
	switch {
	case jobPathRe.MatchString(a.Path):
		id, _ := uuid.Parse(jobPathRe.FindStringSubmatch(a.Path)[1])
		var node, cl *uuid.UUID
		err := s.pool.QueryRow(ctx, `SELECT node_id, cluster_id FROM jobs WHERE id = $1`, id).Scan(&node, &cl)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return t, err
		}
		if node != nil {
			t.Nodes = append(t.Nodes, *node)
		} else if cl != nil {
			t.Cluster, t.Whole = cl, true
		}
	case failoverPathRe.MatchString(a.Path):
		id, _ := uuid.Parse(failoverPathRe.FindStringSubmatch(a.Path)[1])
		var cl uuid.UUID
		if err := s.pool.QueryRow(ctx, `SELECT cluster_id FROM failover_tests WHERE id = $1`, id).Scan(&cl); err == nil {
			t.Cluster, t.Whole = &cl, true
		}
	case a.Path == "/heal/run":
		var args Args
		_ = json.Unmarshal(a.Args, &args)
		if name := args.Str("cluster"); name != "" {
			var cl uuid.UUID
			err := s.pool.QueryRow(ctx, `SELECT id FROM clusters WHERE id::text = $1 OR slug = $1 OR name = $1 ORDER BY (id::text = $1) DESC LIMIT 1`, name).Scan(&cl)
			if err == nil {
				t.Cluster = &cl
			}
		}
		t.Whole = true
	}
	// Het cluster van de nodes.
	if t.Cluster == nil && len(t.Nodes) > 0 {
		var cl *uuid.UUID
		if err := s.pool.QueryRow(ctx, `SELECT cluster_id FROM nodes WHERE id = $1`, t.Nodes[0]).Scan(&cl); err == nil && cl != nil {
			t.Cluster = cl
		}
	}
	if len(t.Nodes) > 1 {
		// Meerdere nodes in één actie: telt als het hele cluster.
		t.Whole = true
	}
	return t, nil
}

// disruptive zegt of deze actie een dienst kan stilleggen. Uit onderhoud
// halen kan dat niet.
func disruptive(spec ActionSpec, a Action) bool {
	if !spec.Disruptive {
		return false
	}
	if spec.Name == "node_onderhoud" {
		if act, _ := a.body()["action"].(string); act == "activate" {
			return false
		}
	}
	return true
}

// guardStatic zijn de vangrails die al bij het voorstellen gelden: de
// kill-switch, firewall en SSH, en een storende actie op een heel cluster.
func (s *Service) guardStatic(st Settings, spec ActionSpec, a Action, t Targets) error {
	if st.Killed() {
		return GuardError{"killed", ErrKilled.Error()}
	}
	if spec.Lockout {
		return GuardError{"lockout", spec.Label + ": firewall- en SSH-wijzigingen doet de AI nooit, ook niet na Ja; doe het zelf bij Firewall of CrowdSec"}
	}
	if spec.Commands {
		if why := LockoutCommand(fmt.Sprint(a.body()["script"])); why != "" {
			return GuardError{"lockout", why}
		}
	}
	if disruptive(spec, a) && t.Whole && !spec.Rolling {
		return GuardError{"cluster_wide", "nooit meerdere clusterleden tegelijk: deze fix werkt op een heel cluster; laat de AI hem per node voorstellen"}
	}
	return nil
}

// CheckAction controleert alle vangrails vlak voor een fix gebeurt: de
// statische en de stand van het cluster nu (de andere leden gezond, geen
// andere taak of fix van de AI op het cluster). Een weigering komt in het
// auditlog en het logboek.
func (s *Service) CheckAction(ctx context.Context, src Source, by *uuid.UUID, a Action) error {
	err := s.checkAction(ctx, a)
	var ge GuardError
	if errors.As(err, &ge) {
		s.audit(ctx, AuditEntry{Source: src.Kind, Kind: "guard", Tool: a.Tool, Args: a.Args, Error: ge.Msg, UserID: by, ActionID: &a.ID, IP: src.IP})
		actor := s.actorOf(by)
		s.event(ctx, actor, a.ID.String(), "ai.action_blocked", map[string]any{"title": a.Title, "tool": a.Tool, "code": ge.Code, "reason": clip(ge.Msg, 300)})
	}
	return err
}

func (s *Service) checkAction(ctx context.Context, a Action) error {
	st, err := s.Settings(ctx)
	if err != nil {
		// Kan ClusterForge de instellingen niet lezen, dan ook geen fix.
		return GuardError{"killed", "de instellingen van de AI zijn niet te lezen; geen fix tot dat weer lukt"}
	}
	spec, ok := FindAction(a.Tool)
	if !ok {
		return GuardError{"lockout", "deze actie bestaat niet meer in deze versie van ClusterForge"}
	}
	t, err := s.targets(ctx, a)
	if err != nil {
		return err
	}
	if err := s.guardStatic(st, spec, a, t); err != nil {
		return err
	}
	if disruptive(spec, a) {
		// Proxmox-hosts, PBS, OPNsense en TrueNAS beheert Jonas zelf: daar
		// alleen voorstellen, nooit een fix van de AI (Jonas 13/12).
		var host, kind string
		err := s.pool.QueryRow(ctx, `SELECT n.hostname, `+hostKindSQL+` AS kind FROM nodes n LEFT JOIN node_facts nf ON nf.node_id = n.id
			WHERE (n.id = ANY($1) OR ($2::uuid IS NOT NULL AND $3 AND n.cluster_id = $2)) AND n.lifecycle::text <> 'decommissioned'
			AND (`+hostKindSQL+`) = ANY($4) ORDER BY n.hostname LIMIT 1`,
			append([]uuid.UUID{}, t.Nodes...), t.Cluster, t.Whole, hostOnlyKinds).Scan(&host, &kind)
		switch {
		case err == nil:
			return GuardError{"host_only", host + " is een " + kind + "-machine: die beheer je zelf. De AI stelt daar alleen voor; voer het zelf uit als je akkoord bent."}
		case !errors.Is(err, pgx.ErrNoRows):
			return err
		}
	}
	if !disruptive(spec, a) || t.Cluster == nil {
		return nil
	}
	// Een lege lijst, geen NULL: id = ANY(NULL) is nooit waar.
	mine := append([]uuid.UUID{}, t.Nodes...)
	// De andere leden van het cluster moeten gezond zijn.
	rows, err := s.pool.Query(ctx, `SELECT hostname, status, lifecycle::text FROM nodes
		WHERE cluster_id = $1 AND NOT (id = ANY($2)) AND lifecycle::text <> 'decommissioned'
		AND (status IN ('down', 'unknown', 'split_brain') OR lifecycle::text IN ('maintenance', 'draining', 'provisioning'))
		ORDER BY hostname`, *t.Cluster, mine)
	if err != nil {
		return err
	}
	var bad []string
	for rows.Next() {
		var host, status, life string
		if err := rows.Scan(&host, &status, &life); err != nil {
			rows.Close()
			return err
		}
		if life != "active" {
			bad = append(bad, host+" ("+life+")")
		} else {
			bad = append(bad, host+" ("+status+")")
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(bad) > 0 && !spec.Repairs {
		return GuardError{"peer_unhealthy", "nooit meerdere clusterleden tegelijk: " + strings.Join(bad, ", ") +
			" is niet gezond of in onderhoud; herstel dat eerst, anders valt het cluster helemaal weg"}
	}
	// Geen andere taak op een ander lid of op het hele cluster.
	var title string
	err = s.pool.QueryRow(ctx, `SELECT title FROM jobs WHERE status IN ('queued', 'running')
		AND ((node_id IS NOT NULL AND node_id IN (SELECT id FROM nodes WHERE cluster_id = $1) AND NOT (node_id = ANY($2)))
		  OR (node_id IS NULL AND cluster_id = $1))
		ORDER BY created_at LIMIT 1`, *t.Cluster, mine).Scan(&title)
	switch {
	case err == nil:
		return GuardError{"busy", "nooit meerdere clusterleden tegelijk: op dit cluster loopt nog een taak (" + clip(title, 120) + "); wacht tot die klaar is"}
	case !errors.Is(err, pgx.ErrNoRows):
		return err
	}
	// Geen andere fix van de AI die op dit cluster loopt.
	others, err := s.pool.Query(ctx, `SELECT `+actionCols+` FROM ai_actions a LEFT JOIN api_tokens t ON t.id = a.token_id
		LEFT JOIN users u ON u.id = a.decided_by LEFT JOIN jobs j ON j.id = a.job_id
		WHERE a.id <> $1 AND (a.status = 'running' OR (a.status = 'done' AND j.status IN ('queued', 'running')))`, a.ID)
	if err != nil {
		return err
	}
	var running []Action
	for others.Next() {
		o, err := scanAction(others)
		if err != nil {
			others.Close()
			return err
		}
		running = append(running, o)
	}
	if err := others.Err(); err != nil {
		return err
	}
	others.Close()
	for _, o := range running {
		ot, err := s.targets(ctx, o)
		if err == nil && ot.Cluster != nil && *ot.Cluster == *t.Cluster {
			return GuardError{"busy", "nooit meerdere clusterleden tegelijk: er loopt al een fix van de AI op dit cluster (" + clip(o.Title, 120) + ")"}
		}
	}
	return nil
}

// Backup zegt welke kopie er vóór een fix moet komen.
type Backup struct {
	// Needed: een storende fix; zonder snapshot alleen als de beheerder
	// "zonder snapshot" aanvinkt.
	Needed bool
	// Node: de node waarvan de snapshot komt (nil: de fix werkt op een heel
	// cluster of op iets zonder Proxmox-gast).
	Node *uuid.UUID
	// Own: de knop neemt zelf een snapshot (updates).
	Own bool
}

// NeedsBackup zegt of een fix eerst een snapshot nodig heeft, en van welke
// node.
func (s *Service) NeedsBackup(ctx context.Context, a Action) (Backup, error) {
	spec, ok := FindAction(a.Tool)
	if !ok || !disruptive(spec, a) {
		return Backup{}, nil
	}
	if spec.OwnBackup {
		return Backup{Needed: true, Own: true}, nil
	}
	t, err := s.targets(ctx, a)
	if err != nil {
		return Backup{}, err
	}
	if len(t.Nodes) == 0 && t.Cluster == nil && !t.Whole {
		// Niets gevonden (zoals een onbekende taak): de knop zelf antwoordt.
		return Backup{}, nil
	}
	b := Backup{Needed: true}
	if len(t.Nodes) == 1 && !t.Whole {
		b.Node = &t.Nodes[0]
	}
	return b, nil
}

// SetBackup bewaart bij een voorstel welke snapshot er vooraf kwam.
func (s *Service) SetBackup(ctx context.Context, id uuid.UUID, info map[string]any) {
	if _, err := s.pool.Exec(ctx, `UPDATE ai_actions SET backup = $2 WHERE id = $1`, id, info); err != nil {
		s.log.WarnContext(ctx, "AI: snapshot bij voorstel bewaren", "err", err)
	}
}

func (s *Service) actorOf(by *uuid.UUID) events.Actor {
	if by != nil {
		return events.User(*by)
	}
	return events.System()
}

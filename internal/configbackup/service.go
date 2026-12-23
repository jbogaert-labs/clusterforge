// Package configbackup is de plugin config-back-up: de
// configuratie van de nodes via de agent (op een Proxmox-host /etc/pve,
// /etc/network/interfaces en zo verder) en van OPNsense-firewalls via de
// API, met versies, verschil, vastzetten en terugzetten. De inhoud staat
// versleuteld met de masterkey; een ongewijzigde configuratie geeft geen
// nieuwe versie.
//
// Een OPNsense met de agent erop heeft al zijn eigen back-ups (plugin
// opnsense, OPNsense → HA en firmware); die staan hier alleen in het
// overzicht.
package configbackup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/agentbus"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// FieldError is een fout in de invoer.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

var (
	ErrNotFound = errors.New("niet gevonden")
	ErrNoKey    = errors.New("deze server heeft geen masterkey; zonder bewaart ClusterForge geen config-back-ups")
)

// Bus is wat de plugin van de agentbus gebruikt.
type Bus interface {
	ConfigBackup(ctx context.Context, nodeID uuid.UUID, req protocol.ConfigBackupRequest) (protocol.ConfigBackupResponse, error)
}

var _ Bus = (*agentbus.Bus)(nil)

// Settings zijn de instellingen van de plugin.
type Settings struct {
	// EveryHours: hoe oud de laatste back-up mag zijn; 0 = alleen met de
	// hand.
	EveryHours int `json:"every_hours"`
	// Keep: zoveel niet-vastgezette versies per node of firewall blijven.
	Keep int `json:"keep"`
	// AllNodes: ook gewone Linux-nodes, niet alleen Proxmox- en PBS-hosts.
	AllNodes     bool     `json:"all_nodes"`
	LinuxPaths   []string `json:"linux_paths"`
	ProxmoxPaths []string `json:"proxmox_paths"`
	PBSPaths     []string `json:"pbs_paths"`
}

// DefaultSettings: elke dag, 60 versies, alle nodes.
func DefaultSettings() Settings {
	return Settings{
		EveryHours: 24, Keep: 60, AllNodes: true,
		LinuxPaths: []string{
			"/etc/network/interfaces", "/etc/network/interfaces.d", "/etc/hosts", "/etc/hostname", "/etc/resolv.conf",
			"/etc/fstab", "/etc/apt/sources.list", "/etc/apt/sources.list.d", "/etc/keepalived", "/etc/haproxy",
			"/etc/nginx", "/etc/ssh/sshd_config", "/etc/ssh/sshd_config.d", "/etc/crontab", "/etc/cron.d",
			"/var/spool/cron/crontabs", "/etc/sysctl.conf", "/etc/sysctl.d", "/etc/systemd/system", "/etc/docker/daemon.json",
			"/etc/default", "/etc/modules", "/etc/modprobe.d", "/etc/postfix/main.cf", "/etc/postfix/master.cf", "/etc/chrony",
		},
		ProxmoxPaths: []string{
			"/etc/pve", "/etc/vzdump.conf", "/etc/kernel/cmdline", "/etc/udev/rules.d", "/etc/lvm/lvm.conf",
			"/etc/iscsi/iscsid.conf", "/etc/multipath.conf", "/etc/frr", "/etc/corosync",
		},
		PBSPaths: []string{"/etc/proxmox-backup"},
	}
}

func cleanPaths(in []string, what string) ([]string, error) {
	out := []string{}
	for _, p := range in {
		p = strings.TrimSpace(p)
		if p == "" || slices.Contains(out, p) {
			continue
		}
		if msg := protocol.ValidConfigPath(p); msg != "" {
			return nil, &FieldError{what + ": " + msg}
		}
		out = append(out, p)
	}
	if len(out) > 100 {
		return nil, &FieldError{what + ": hoogstens 100 paden"}
	}
	return out, nil
}

func (st *Settings) validate() error {
	if st.EveryHours < 0 || st.EveryHours > 24*30 {
		return &FieldError{"om de hoeveel uur: 0 (alleen met de hand) tot 720"}
	}
	if st.Keep < 1 || st.Keep > 1000 {
		return &FieldError{"bewaren: 1 tot 1000 versies"}
	}
	var err error
	if st.LinuxPaths, err = cleanPaths(st.LinuxPaths, "alle nodes"); err != nil {
		return err
	}
	if st.ProxmoxPaths, err = cleanPaths(st.ProxmoxPaths, "Proxmox-hosts"); err != nil {
		return err
	}
	if st.PBSPaths, err = cleanPaths(st.PBSPaths, "PBS"); err != nil {
		return err
	}
	return nil
}

// Service is de plugin.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	bus  Bus
	box  *secrets.Box
	jobs *jobs.Runner
	log  *slog.Logger
	Now  func() time.Time
	// NewOPN maakt een client; tests vervangen hem.
	NewOPN func(url string, verifyTLS bool, key, secret string) (OPNClient, error)
}

// OPNClient is wat de plugin van een OPNsense vraagt.
type OPNClient interface {
	Test(ctx context.Context) error
	Download(ctx context.Context) ([]byte, error)
	History(ctx context.Context) ([]OPNHistoryItem, error)
	Revert(ctx context.Context, id string) error
	Reboot(ctx context.Context) error
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, bus Bus, box *secrets.Box, log *slog.Logger) *Service {
	return &Service{pool: pool, ev: ev, bus: bus, box: box, log: log, Now: time.Now,
		NewOPN: func(u string, v bool, k, s string) (OPNClient, error) { return newOPNClient(u, v, k, s) }}
}

func (s *Service) key() []byte { return s.box.Derive("configbackup") }

func (s *Service) event(ctx context.Context, actor events.Actor, subjectType, subject, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: subjectType, SubjectID: subject, Action: action, Payload: payload}); err != nil {
		s.log.Warn("writing an event failed", "err", err)
	}
}

// --- instellingen -------------------------------------------------------

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st := DefaultSettings()
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT settings FROM configbackup_settings WHERE id`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return DefaultSettings(), nil
	}
	return st, nil
}

func (s *Service) SetSettings(ctx context.Context, actor events.Actor, user *uuid.UUID, in Settings) (Settings, error) {
	if err := in.validate(); err != nil {
		return in, err
	}
	raw, _ := json.Marshal(in)
	if _, err := s.pool.Exec(ctx, `INSERT INTO configbackup_settings (id, settings, updated_by) VALUES (true, $1, $2)
		ON CONFLICT (id) DO UPDATE SET settings = $1, updated_at = now(), updated_by = $2`, raw, user); err != nil {
		return in, err
	}
	s.event(ctx, actor, "configbackup", "settings", "configbackup.settings_changed", map[string]any{"every_hours": in.EveryHours, "keep": in.Keep, "all_nodes": in.AllNodes})
	return in, nil
}

// --- nodes --------------------------------------------------------------

// Node is een node in het overzicht.
type Node struct {
	ID         uuid.UUID  `json:"id"`
	Hostname   string     `json:"hostname"`
	Cluster    string     `json:"cluster"`
	Kind       string     `json:"kind"` // proxmox, pbs, linux, opnsense, truenas
	Protocol   int        `json:"protocol"`
	Online     bool       `json:"online"`
	Supported  bool       `json:"supported"`
	Enabled    bool       `json:"enabled"`
	ExtraPaths []string   `json:"extra_paths"`
	SkipPaths  []string   `json:"skip_paths"`
	Paths      []string   `json:"paths"`
	TriedAt    *time.Time `json:"tried_at,omitempty"`
	Error      string     `json:"error,omitempty"`
	Versions   int        `json:"versions"`
	LastAt     *time.Time `json:"last_at,omitempty"`
	SeenAt     *time.Time `json:"seen_at,omitempty"`
	// Why: waarom deze node niet meedoet (OPNsense heeft eigen back-ups,
	// agent te oud, ...).
	Why string `json:"why,omitempty"`
}

const nodeSelect = `SELECT n.id, n.hostname, coalesce(c.name, ''), coalesce(a.protocol_version, 0), st.heartbeat_at,
		CASE WHEN jsonb_typeof(f.facts -> 'opnsense') = 'object' THEN 'opnsense'
		     WHEN jsonb_typeof(f.facts -> 'truenas') = 'object' THEN 'truenas'
		     WHEN jsonb_typeof(f.facts -> 'proxmox') = 'object' THEN 'proxmox'
		     WHEN jsonb_typeof(f.facts -> 'pbs') = 'object' THEN 'pbs'
		     ELSE 'linux' END,
		coalesce(cn.enabled, true), coalesce(cn.extra_paths, '{}'), coalesce(cn.skip_paths, '{}'), cn.tried_at, coalesce(cn.error, ''),
		(SELECT count(*) FROM configbackup_versions v WHERE v.node_id = n.id),
		(SELECT max(v.taken_at) FROM configbackup_versions v WHERE v.node_id = n.id),
		(SELECT max(v.seen_at) FROM configbackup_versions v WHERE v.node_id = n.id),
		CASE WHEN jsonb_typeof(f.facts -> 'opnsense') = 'object' THEN (SELECT count(*) FROM opnsense_backups b WHERE b.node_id = n.id) ELSE 0 END
	FROM nodes n
	JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
	LEFT JOIN clusters c ON c.id = n.cluster_id
	LEFT JOIN node_status st ON st.node_id = n.id
	LEFT JOIN node_facts f ON f.node_id = n.id
	LEFT JOIN configbackup_nodes cn ON cn.node_id = n.id`

func (s *Service) scanNodes(ctx context.Context, where string, args ...any) ([]Node, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, nodeSelect+" "+where+" ORDER BY lower(coalesce(c.name, '~')), lower(n.hostname)", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := s.Now()
	out := []Node{}
	for rows.Next() {
		var n Node
		var hb *time.Time
		var opnCount int
		if err := rows.Scan(&n.ID, &n.Hostname, &n.Cluster, &n.Protocol, &hb, &n.Kind, &n.Enabled, &n.ExtraPaths, &n.SkipPaths,
			&n.TriedAt, &n.Error, &n.Versions, &n.LastAt, &n.SeenAt, &opnCount); err != nil {
			return nil, err
		}
		n.Online = hb != nil && now.Sub(*hb) <= status.HeartbeatLate
		n.Supported = n.Protocol >= protocol.ConfigBackupSince
		switch {
		case n.Kind == "opnsense":
			n.Why = fmt.Sprintf("OPNsense met agent: eigen back-ups (%d) onder OPNsense → HA en firmware", opnCount)
			n.Versions = opnCount
		case n.Kind == "truenas":
			n.Why = "TrueNAS: configuratie via System → Advanced → Save config"
		case n.Kind == "linux" && !st.AllNodes:
			n.Why = "alleen Proxmox- en PBS-hosts (instelling)"
		case !n.Supported:
			n.Why = fmt.Sprintf("agent te oud (protocol %d, %d nodig): Nodes → Agents bijwerken", n.Protocol, protocol.ConfigBackupSince)
		}
		n.Paths = pathsFor(st, n)
		out = append(out, n)
	}
	return out, rows.Err()
}

// pathsFor zijn de paden die de agent van node n leest.
func pathsFor(st Settings, n Node) []string {
	var out []string
	add := func(ps []string) {
		for _, p := range ps {
			if !slices.Contains(out, p) && !slices.Contains(n.SkipPaths, p) {
				out = append(out, p)
			}
		}
	}
	add(st.LinuxPaths)
	if n.Kind == "proxmox" {
		add(st.ProxmoxPaths)
	}
	if n.Kind == "pbs" || n.Kind == "proxmox" {
		add(st.PBSPaths)
	}
	add(n.ExtraPaths)
	return out
}

func (s *Service) Nodes(ctx context.Context) ([]Node, error) { return s.scanNodes(ctx, "") }

func (s *Service) node(ctx context.Context, id uuid.UUID) (Node, error) {
	ns, err := s.scanNodes(ctx, "WHERE n.id = $1", id)
	if err != nil {
		return Node{}, err
	}
	if len(ns) == 0 {
		return Node{}, ErrNotFound
	}
	return ns[0], nil
}

// NodeInput zijn de instellingen per node.
type NodeInput struct {
	Enabled    bool     `json:"enabled"`
	ExtraPaths []string `json:"extra_paths"`
	SkipPaths  []string `json:"skip_paths"`
}

func (s *Service) SetNode(ctx context.Context, actor events.Actor, id uuid.UUID, in NodeInput) (Node, error) {
	n, err := s.node(ctx, id)
	if err != nil {
		return n, err
	}
	if in.ExtraPaths, err = cleanPaths(in.ExtraPaths, "extra paden"); err != nil {
		return n, err
	}
	if in.SkipPaths, err = cleanPaths(in.SkipPaths, "overslaan"); err != nil {
		return n, err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO configbackup_nodes (node_id, enabled, extra_paths, skip_paths) VALUES ($1, $2, $3, $4)
		ON CONFLICT (node_id) DO UPDATE SET enabled = $2, extra_paths = $3, skip_paths = $4`, id, in.Enabled, in.ExtraPaths, in.SkipPaths); err != nil {
		return n, err
	}
	s.event(ctx, actor, "node", id.String(), "configbackup.node_changed", map[string]any{"hostname": n.Hostname, "enabled": in.Enabled, "extra_paths": in.ExtraPaths, "skip_paths": in.SkipPaths})
	return s.node(ctx, id)
}

// --- versies ------------------------------------------------------------

// Version is één versie, zonder inhoud.
type Version struct {
	ID       uuid.UUID  `json:"id"`
	TakenAt  time.Time  `json:"taken_at"`
	SeenAt   time.Time  `json:"seen_at"`
	Reason   string     `json:"reason"`
	Format   string     `json:"format"` // tar.gz of xml
	Size     int        `json:"size"`
	Files    int        `json:"files"`
	Pinned   bool       `json:"pinned"`
	Note     string     `json:"note"`
	Manifest Manifest   `json:"manifest"`
	NodeID   *uuid.UUID `json:"node_id,omitempty"`
	OPNID    *uuid.UUID `json:"opnsense_id,omitempty"`
}

// Manifest is de leesbare lijst bij een versie.
type Manifest struct {
	Files    []FileEntry              `json:"files,omitempty"`
	Missing  []string                 `json:"missing,omitempty"`
	Skipped  []protocol.ConfigSkipped `json:"skipped,omitempty"`
	OPNsense *OPNInfo                 `json:"opnsense,omitempty"`
}

const versionCols = `id, taken_at, seen_at, reason, format, size, files, pinned, note, manifest, node_id, opnsense_id`

func scanVersion(row pgx.Row) (Version, error) {
	var v Version
	var raw []byte
	err := row.Scan(&v.ID, &v.TakenAt, &v.SeenAt, &v.Reason, &v.Format, &v.Size, &v.Files, &v.Pinned, &v.Note, &raw, &v.NodeID, &v.OPNID)
	if err != nil {
		return v, err
	}
	_ = json.Unmarshal(raw, &v.Manifest)
	return v, nil
}

// Versions geeft de versies van een node of OPNsense, nieuwste eerst.
func (s *Service) Versions(ctx context.Context, nodeID, opnID *uuid.UUID) ([]Version, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+versionCols+` FROM configbackup_versions
		WHERE ($1::uuid IS NOT NULL AND node_id = $1) OR ($2::uuid IS NOT NULL AND opnsense_id = $2)
		ORDER BY taken_at DESC LIMIT 1000`, nodeID, opnID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		v, err := scanVersion(rows)
		if err != nil {
			return nil, err
		}
		v.Manifest.Files = nil // alleen in de detailweergave
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Service) Version(ctx context.Context, id uuid.UUID) (Version, error) {
	v, err := scanVersion(s.pool.QueryRow(ctx, `SELECT `+versionCols+` FROM configbackup_versions WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return v, ErrNotFound
	}
	return v, err
}

func aad(id uuid.UUID) []byte { return []byte("configbackup:" + id.String()) }

// open geeft de ontsleutelde inhoud van een versie.
func (s *Service) open(ctx context.Context, id uuid.UUID) (Version, []byte, error) {
	if s.box == nil {
		return Version{}, nil, ErrNoKey
	}
	v, err := s.Version(ctx, id)
	if err != nil {
		return v, nil, err
	}
	var keyID string
	var data []byte
	if err := s.pool.QueryRow(ctx, `SELECT key_id, data FROM configbackup_versions WHERE id = $1`, id).Scan(&keyID, &data); err != nil {
		return v, nil, err
	}
	plain, err := s.box.Open(data, aad(id), keyID)
	if err != nil {
		return v, nil, fmt.Errorf("versie ontsleutelen mislukt: %w", err)
	}
	return v, plain, nil
}

// files pakt een versie uit tot bestanden (een config.xml is één bestand).
func (s *Service) files(ctx context.Context, id uuid.UUID) (Version, []file, error) {
	v, plain, err := s.open(ctx, id)
	if err != nil {
		return v, nil, err
	}
	if v.Format == "xml" {
		f := file{FileEntry: FileEntry{Path: "/conf/config.xml", Size: len(plain), Mode: 0o644, HMAC: mac(s.key(), plain)}, Data: plain}
		return v, []file{f}, nil
	}
	fs, err := unpack(plain, s.key())
	return v, fs, err
}

// store bewaart een nieuwe versie, of verzet seen_at als er niets
// veranderde. Het antwoord zegt of de versie nieuw is.
func (s *Service) store(ctx context.Context, nodeID, opnID *uuid.UUID, reason, format string, plain []byte, m Manifest, fingerprint string, files int) (Version, bool, error) {
	var lastID uuid.UUID
	var lastFP string
	err := s.pool.QueryRow(ctx, `SELECT id, fingerprint FROM configbackup_versions
		WHERE ($1::uuid IS NOT NULL AND node_id = $1) OR ($2::uuid IS NOT NULL AND opnsense_id = $2)
		ORDER BY taken_at DESC LIMIT 1`, nodeID, opnID).Scan(&lastID, &lastFP)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return Version{}, false, err
	}
	if err == nil && lastFP == fingerprint {
		if _, err := s.pool.Exec(ctx, `UPDATE configbackup_versions SET seen_at = now() WHERE id = $1`, lastID); err != nil {
			return Version{}, false, err
		}
		v, err := s.Version(ctx, lastID)
		return v, false, err
	}
	id := uuid.New()
	raw, _ := json.Marshal(m)
	sealed := s.box.Seal(plain, aad(id))
	if _, err := s.pool.Exec(ctx, `INSERT INTO configbackup_versions (id, node_id, opnsense_id, reason, format, fingerprint, size, files, manifest, key_id, data)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
		id, nodeID, opnID, reason, format, fingerprint, len(plain), files, raw, s.box.KeyID, sealed); err != nil {
		return Version{}, false, err
	}
	if err := s.prune(ctx, nodeID, opnID); err != nil {
		s.log.Warn("config backup: cleaning up old versions failed", "err", err)
	}
	v, err := s.Version(ctx, id)
	return v, true, err
}

// prune houdt de nieuwste Keep niet-vastgezette versies.
func (s *Service) prune(ctx context.Context, nodeID, opnID *uuid.UUID) error {
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM configbackup_versions WHERE id IN (
		SELECT id FROM configbackup_versions
		WHERE NOT pinned AND (($1::uuid IS NOT NULL AND node_id = $1) OR ($2::uuid IS NOT NULL AND opnsense_id = $2))
		ORDER BY taken_at DESC OFFSET $3)`, nodeID, opnID, st.Keep)
	return err
}

// Pin zet een versie vast (blijft altijd) en bewaart de notitie.
func (s *Service) Pin(ctx context.Context, actor events.Actor, id uuid.UUID, pinned bool, note string) (Version, error) {
	note = strings.TrimSpace(note)
	if len(note) > 500 {
		return Version{}, &FieldError{"notitie: hoogstens 500 tekens"}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE configbackup_versions SET pinned = $2, note = $3 WHERE id = $1`, id, pinned, note)
	if err != nil {
		return Version{}, err
	}
	if tag.RowsAffected() == 0 {
		return Version{}, ErrNotFound
	}
	s.event(ctx, actor, "configbackup", id.String(), "configbackup.pinned", map[string]any{"version": id.String(), "pinned": pinned})
	return s.Version(ctx, id)
}

// --- back-up van een node ----------------------------------------------

// BackupNode haalt de bestanden van een node en bewaart ze.
func (s *Service) BackupNode(ctx context.Context, actor events.Actor, id uuid.UUID, reason string) (Version, bool, error) {
	if s.box == nil {
		return Version{}, false, ErrNoKey
	}
	n, err := s.node(ctx, id)
	if err != nil {
		return Version{}, false, err
	}
	if n.Why != "" {
		return Version{}, false, &FieldError{n.Hostname + ": " + n.Why}
	}
	if len(n.Paths) == 0 {
		return Version{}, false, &FieldError{n.Hostname + ": geen paden"}
	}
	v, isNew, err := s.collect(ctx, n, reason)
	s.markTried(ctx, "configbackup_nodes", "node_id", id, n.Hostname, err)
	if err == nil && isNew {
		s.event(ctx, actor, "node", id.String(), "configbackup.taken", map[string]any{"hostname": n.Hostname, "reason": reason, "files": v.Files, "version": v.ID.String()})
	}
	return v, isNew, err
}

func (s *Service) collect(ctx context.Context, n Node, reason string) (Version, bool, error) {
	cctx, cancel := context.WithTimeout(ctx, protocol.ConfigBackupTimeout)
	defer cancel()
	res, err := s.bus.ConfigBackup(cctx, n.ID, protocol.ConfigBackupRequest{Op: protocol.ConfigBackupOpCollect, Paths: n.Paths})
	if err != nil {
		return Version{}, false, err
	}
	if res.Error != "" {
		return Version{}, false, errors.New(res.Error)
	}
	fs, err := unpack(res.Archive, s.key())
	if err != nil {
		return Version{}, false, err
	}
	entries, fp := manifestOf(fs, s.key())
	m := Manifest{Files: entries, Missing: res.Missing, Skipped: res.Skipped}
	return s.store(ctx, &n.ID, nil, reason, "tar.gz", res.Archive, m, fp, len(fs))
}

// markTried bewaart de laatste poging; bij de eerste fout van een reeks
// een event configbackup.failed (melding bij Mislukte acties).
func (s *Service) markTried(ctx context.Context, table, col string, id uuid.UUID, name string, err error) {
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	var failures int
	q := fmt.Sprintf(`INSERT INTO %s (%s, tried_at, error, failures) VALUES ($1, now(), $2, CASE WHEN $2 = '' THEN 0 ELSE 1 END)
		ON CONFLICT (%s) DO UPDATE SET tried_at = now(), error = $2,
			failures = CASE WHEN $2 = '' THEN 0 ELSE %s.failures + 1 END
		RETURNING failures`, table, col, col, table)
	if table == "configbackup_opnsense" {
		q = `UPDATE configbackup_opnsense SET tried_at = now(), error = $2,
			failures = CASE WHEN $2 = '' THEN 0 ELSE failures + 1 END WHERE id = $1 RETURNING failures`
	}
	if e := s.pool.QueryRow(ctx, q, id, msg).Scan(&failures); e != nil {
		s.log.Warn("config backup: saving the state failed", "err", e)
		return
	}
	if err != nil && failures == 1 {
		subject := "node"
		if table == "configbackup_opnsense" {
			subject = "configbackup"
		}
		s.event(ctx, events.System(), subject, id.String(), "configbackup.failed", map[string]any{"name": name, "error": msg})
	}
}

// --- lus ----------------------------------------------------------------

// Loop kijkt elke vijf minuten wat aan de beurt is.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTimer(3 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.tick(ctx)
		t.Reset(5 * time.Minute)
	}
}

func due(st Settings, last, tried *time.Time, failing bool, now time.Time) bool {
	if st.EveryHours == 0 {
		return false
	}
	if tried == nil {
		return true
	}
	// Na een fout een uur wachten.
	if failing {
		return now.Sub(*tried) >= time.Hour
	}
	ref := *tried
	if last != nil && last.After(ref) {
		ref = *last
	}
	return now.Sub(ref) >= time.Duration(st.EveryHours)*time.Hour
}

func (s *Service) tick(ctx context.Context) {
	if s.box == nil {
		return
	}
	st, err := s.Settings(ctx)
	if err != nil || st.EveryHours == 0 {
		return
	}
	// Eén server tegelijk (CF-HA): een advisory lock. The lock belongs to the
	// connection that took it, so that one is held until the lock is released.
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return
	}
	defer conn.Release()
	var got bool
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('configbackup'))`).Scan(&got); err != nil || !got {
		return
	}
	defer func() {
		uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(uctx, `SELECT pg_advisory_unlock(hashtext('configbackup'))`); err != nil {
			// Still locked: closing the connection lets go of it.
			_ = conn.Conn().Close(uctx)
		}
	}()
	now := s.Now()
	nodes, err := s.Nodes(ctx)
	if err != nil {
		s.log.Warn("config backup: reading nodes failed", "err", err)
		return
	}
	for _, n := range nodes {
		if ctx.Err() != nil {
			return
		}
		if n.Why != "" || !n.Enabled || !n.Online || !due(st, n.SeenAt, n.TriedAt, n.Error != "", now) {
			continue
		}
		if _, _, err := s.BackupNode(ctx, events.System(), n.ID, "gepland"); err != nil {
			s.log.Warn("config backup failed", "node", n.Hostname, "err", err)
		}
	}
	fws, err := s.Firewalls(ctx)
	if err != nil {
		return
	}
	for _, f := range fws {
		if !f.Enabled || !due(st, f.SeenAt, f.TriedAt, f.Error != "", now) {
			continue
		}
		if _, _, err := s.BackupOPN(ctx, events.System(), f.ID, "gepland"); err != nil {
			s.log.Warn("OPNsense config backup failed", "firewall", f.Name, "err", err)
		}
	}
}

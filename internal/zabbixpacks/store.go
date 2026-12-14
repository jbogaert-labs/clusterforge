package zabbixpacks

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// State is de stand van een pakket in de database.
type State struct {
	Deleted      bool       `json:"-"`
	ImportedHash string     `json:"-"`
	ImportedAt   *time.Time `json:"imported_at"`
	ImportError  string     `json:"import_error"`
	// Imported: de huidige template staat in Zabbix.
	Imported  bool       `json:"imported"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// Entry is een pakket met zijn stand.
type Entry struct {
	Pack
	State
	Nodes []NodeState `json:"nodes"`
	Hosts []HostState `json:"hosts"`
}

// NodeState is de stand van een pakket op een node.
type NodeState struct {
	NodeID      uuid.UUID  `json:"node_id"`
	Hostname    string     `json:"hostname"`
	ClusterName string     `json:"cluster_name"`
	Agent       bool       `json:"agent"`
	AppliedHash string     `json:"-"`
	AppliedAt   *time.Time `json:"applied_at"`
	ServerFiles []string   `json:"server_files"`
	Templates   []string   `json:"templates"`
	JobID       *uuid.UUID `json:"job_id"`
	Running     bool       `json:"running"`
	Error       string     `json:"error"`
	FailedAt    *time.Time `json:"failed_at"`
	// Wanted: de node hoort (nog) bij het pakket; Pending: nog toe te passen.
	Wanted  bool `json:"wanted"`
	Pending bool `json:"pending"`
}

// HostState is een hulphost per cluster.
type HostState struct {
	ClusterID   uuid.UUID `json:"cluster_id"`
	ClusterName string    `json:"cluster_name"`
	Host        string    `json:"host"`
	HostID      string    `json:"host_id"`
	Error       string    `json:"error"`
	AppliedHash string    `json:"-"`
}

// load leest alle pakketten: de ingebouwde met hun stand, en de eigen.
func (s *Service) load(ctx context.Context) ([]Entry, error) {
	rows, err := s.pool.Query(ctx, `SELECT key, name, description, builtin, enabled, deleted, template_yaml, cluster_templates,
		userparams, files, collector, collect_every, conf, match_all, match_templates, match_clusters, host_group,
		imported_hash, imported_at, import_error, updated_at FROM zabbix_packs`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	db := map[string]Entry{}
	for rows.Next() {
		var e Entry
		var files []byte
		var upd time.Time
		if err := rows.Scan(&e.Key, &e.Name, &e.Description, &e.Builtin, &e.Enabled, &e.Deleted, &e.TemplateYAML,
			&e.ClusterTemplates, &e.UserParams, &files, &e.Collector, &e.CollectEvery, &e.Conf, &e.MatchAll,
			&e.MatchTemplates, &e.MatchClusters, &e.HostGroup, &e.ImportedHash, &e.ImportedAt, &e.ImportError, &upd); err != nil {
			return nil, err
		}
		e.UpdatedAt = &upd
		_ = json.Unmarshal(files, &e.Files)
		db[e.Key] = e
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []Entry
	for _, b := range Builtin() {
		e := Entry{Pack: b}
		if r, ok := db[b.Key]; ok {
			e.Enabled, e.Conf, e.State = r.Enabled, r.Conf, r.State
			if r.hasMatch() {
				e.MatchAll, e.MatchTemplates, e.MatchClusters = r.MatchAll, r.MatchTemplates, r.MatchClusters
			}
			delete(db, b.Key)
		}
		if err := e.Normalize(); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	var keys []string
	for k := range db {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		e := db[k]
		e.Builtin = false
		if ts, err := ParseTemplates(e.TemplateYAML); err == nil {
			e.Templates = ts
		}
		out = append(out, e)
	}
	for i := range out {
		h := out[i].TemplateHash()
		out[i].Imported = h == "" || h == out[i].ImportedHash
		if out[i].Files == nil {
			out[i].Files = []File{}
		}
	}
	return out, nil
}

// ensureRow maakt de rij van een ingebouwd pakket als die er nog niet is.
func (s *Service) ensureRow(ctx context.Context, key string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO zabbix_packs (key, builtin) VALUES ($1, true) ON CONFLICT (key) DO NOTHING`, key)
	return err
}

func (s *Service) nodeStates(ctx context.Context) (map[string][]NodeState, error) {
	rows, err := s.pool.Query(ctx, `SELECT pn.pack_key, pn.node_id, n.hostname, coalesce(c.name, ''), pn.agent, pn.applied_hash,
		pn.applied_at, pn.server_files, pn.templates, pn.job_id, coalesce(j.status::text IN ('queued', 'running'), false),
		pn.error, pn.failed_at
		FROM zabbix_pack_nodes pn JOIN nodes n ON n.id = pn.node_id LEFT JOIN clusters c ON c.id = n.cluster_id
		LEFT JOIN jobs j ON j.id = pn.job_id ORDER BY lower(n.hostname)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]NodeState{}
	for rows.Next() {
		var k string
		var n NodeState
		if err := rows.Scan(&k, &n.NodeID, &n.Hostname, &n.ClusterName, &n.Agent, &n.AppliedHash, &n.AppliedAt,
			&n.ServerFiles, &n.Templates, &n.JobID, &n.Running, &n.Error, &n.FailedAt); err != nil {
			return nil, err
		}
		out[k] = append(out[k], n)
	}
	return out, rows.Err()
}

func (s *Service) hostStates(ctx context.Context) (map[string][]HostState, error) {
	rows, err := s.pool.Query(ctx, `SELECT h.pack_key, h.cluster_id, c.name, h.host, h.host_id, h.error, h.applied_hash
		FROM zabbix_pack_hosts h JOIN clusters c ON c.id = h.cluster_id ORDER BY lower(c.name)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]HostState{}
	for rows.Next() {
		var k string
		var h HostState
		if err := rows.Scan(&k, &h.ClusterID, &h.ClusterName, &h.Host, &h.HostID, &h.Error, &h.AppliedHash); err != nil {
			return nil, err
		}
		out[k] = append(out[k], h)
	}
	return out, rows.Err()
}

// Cluster is wat een pakket van een cluster nodig heeft.
type Cluster struct {
	ID       uuid.UUID
	Slug     string
	Name     string
	Template string
	// IPs zijn de parameters van het cluster die een IP-adres zijn (VIP's).
	IPs map[string]string
}

func (s *Service) clusters(ctx context.Context) (map[uuid.UUID]Cluster, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, slug, name, coalesce(template_name, ''), spec FROM clusters`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]Cluster{}
	for rows.Next() {
		var c Cluster
		var spec []byte
		if err := rows.Scan(&c.ID, &c.Slug, &c.Name, &c.Template, &spec); err != nil {
			return nil, err
		}
		c.IPs = specIPs(spec)
		out[c.ID] = c
	}
	return out, rows.Err()
}

// specIPs haalt de parameters die een IP-adres zijn uit clusters.spec.
// Geheimen staan niet in de spec.
func specIPs(spec []byte) map[string]string {
	out := map[string]string{}
	var s struct {
		Params map[string]any `json:"params"`
	}
	if len(spec) == 0 || json.Unmarshal(spec, &s) != nil {
		return out
	}
	for k, v := range s.Params {
		str, ok := v.(string)
		if !ok {
			continue
		}
		if a, err := netip.ParseAddr(strings.TrimSpace(str)); err == nil {
			out[k] = a.String()
		}
	}
	return out
}

// Save bewaart een eigen pakket of de stand van een ingebouwd.
func (s *Service) save(ctx context.Context, p Pack, userID *uuid.UUID) error {
	if p.Builtin {
		// Gekozen nodes alleen bewaren als ze van de standaard afwijken.
		all, tpls, cls := false, []string{}, []uuid.UUID{}
		if p.matchOverride {
			all, tpls, cls = p.MatchAll, p.MatchTemplates, p.MatchClusters
		}
		_, err := s.pool.Exec(ctx, `INSERT INTO zabbix_packs (key, builtin, enabled, conf, match_all, match_templates, match_clusters,
			updated_by, updated_at) VALUES ($1, true, $2, $3, $4, $5, $6, $7, now())
			ON CONFLICT (key) DO UPDATE SET enabled = $2, conf = $3, match_all = $4, match_templates = $5, match_clusters = $6,
			deleted = false, updated_by = $7, updated_at = now()`,
			p.Key, p.Enabled, p.Conf, all, tpls, cls, userID)
		return err
	}
	files, err := json.Marshal(p.Files)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `INSERT INTO zabbix_packs (key, name, description, builtin, enabled, template_yaml, cluster_templates,
		userparams, files, collector, collect_every, conf, match_all, match_templates, match_clusters, host_group, updated_by)
		VALUES ($1, $2, $3, false, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
		ON CONFLICT (key) DO UPDATE SET name = $2, description = $3, enabled = $4, template_yaml = $5, cluster_templates = $6,
		userparams = $7, files = $8, collector = $9, collect_every = $10, conf = $11, match_all = $12, match_templates = $13,
		match_clusters = $14, host_group = $15, updated_by = $16, deleted = false, updated_at = now()`,
		p.Key, p.Name, p.Description, p.Enabled, p.TemplateYAML, p.ClusterTemplates, p.UserParams, files, p.Collector,
		p.CollectEvery, p.Conf, p.MatchAll, p.MatchTemplates, p.MatchClusters, p.HostGroup, userID)
	return err
}

// ErrNotFound: geen pakket met die sleutel.
var ErrNotFound = errors.New("geen Zabbix-template met die sleutel")

var errNoRows = pgx.ErrNoRows

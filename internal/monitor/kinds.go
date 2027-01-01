package monitor

import (
	"context"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Node kinds: what a node is, read from the facts its agent sends. A template
// linked to a kind applies to every node of that kind, also to one that joins
// later, so a new node is monitored without anyone linking it.
const (
	KindLXC      = "lxc"
	KindVM       = "vm"
	KindPhysical = "physical"
	KindProxmox  = "proxmox"
	KindPBS      = "pbs"
	KindOPNsense = "opnsense"
	KindTrueNAS  = "truenas"
)

// NodeKind is a kind with its name for a person and the shipped template
// that fits it ("" without one).
type NodeKind struct {
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Template string `json:"template"`
}

// NodeKinds lists the kinds a template can be linked to.
func NodeKinds() []NodeKind {
	return []NodeKind{
		{KindLXC, "elke LXC-container", "ClusterForge LXC-container"},
		{KindVM, "elke virtuele machine", "ClusterForge VM"},
		{KindPhysical, "elke Linux-node op eigen hardware", "ClusterForge Linux-node"},
		{KindProxmox, "elke Proxmox-host", "ClusterForge Proxmox VE"},
		{KindPBS, "elke Proxmox Backup Server", "ClusterForge PBS"},
		{KindOPNsense, "elke OPNsense-firewall", "ClusterForge OPNsense"},
		{KindTrueNAS, "elke TrueNAS-server", TemplateTrueNAS},
	}
}

func kindName(kind string) string {
	for _, k := range NodeKinds() {
		if k.Kind == kind {
			return k.Name
		}
	}
	return kind
}

// systemContainers are the virtualization types (systemd-detect-virt) of a
// container that runs a whole system, as a Proxmox CT does.
var systemContainers = []string{"lxc", "lxc-libvirt", "openvz", "systemd-nspawn"}

// kindsOf gives the kinds of a node. A firewall or a TrueNAS server is only
// that; a Linux node is a container, a virtual machine or hardware, and can
// be a Proxmox host or a backup server on top. A Proxmox host on hardware is
// not "physical": its own template brings the Linux checks along.
func kindsOf(virt, pveNode string, pbs, opnsense, truenas bool) []string {
	switch {
	case opnsense:
		return []string{KindOPNsense}
	case truenas:
		return []string{KindTrueNAS}
	}
	var out []string
	if pveNode != "" {
		out = append(out, KindProxmox)
	}
	if pbs {
		out = append(out, KindPBS)
	}
	switch {
	case slices.Contains(systemContainers, virt):
		out = append(out, KindLXC)
	case virt != "" && virt != "none" && !slices.Contains(containerVirt, virt):
		out = append(out, KindVM)
	case pveNode == "":
		out = append(out, KindPhysical)
	}
	return out
}

// kindCache keeps the kinds per host. Reading them means opening the facts
// of every node, which are large, so one answer serves a minute.
type kindCache struct {
	mu    sync.Mutex
	at    time.Time
	kinds map[uuid.UUID][]string
}

const kindCacheFor = time.Minute

// hostKinds gives the kinds of every host whose node has sent facts.
func (s *Service) hostKinds(ctx context.Context) (map[uuid.UUID][]string, error) {
	s.kinds.mu.Lock()
	defer s.kinds.mu.Unlock()
	if s.kinds.kinds != nil && time.Since(s.kinds.at) < kindCacheFor {
		return s.kinds.kinds, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT h.id, coalesce(f.facts->>'virtualization', ''), coalesce(f.facts->'proxmox'->>'node', ''),
		coalesce(jsonb_typeof(f.facts->'pbs') = 'object', false), coalesce(jsonb_typeof(f.facts->'opnsense') = 'object', false),
		coalesce(jsonb_typeof(f.facts->'truenas') = 'object', false)
		FROM mon_hosts h JOIN node_facts f ON f.node_id = h.node_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]string{}
	for rows.Next() {
		var id uuid.UUID
		var virt, pve string
		var pbs, opn, nas bool
		if err := rows.Scan(&id, &virt, &pve, &pbs, &opn, &nas); err != nil {
			return nil, err
		}
		out[id] = kindsOf(virt, pve, pbs, opn, nas)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.kinds.kinds, s.kinds.at = out, time.Now()
	return out, nil
}

// forgetKinds makes the next reader look at the facts again.
func (s *Service) forgetKinds() {
	s.kinds.mu.Lock()
	s.kinds.kinds = nil
	s.kinds.mu.Unlock()
}

// LinkDefaults links every shipped template that fits a kind of node to that
// kind, where that link does not exist yet, and gives the links it made. A
// new installation gets them by itself; an existing one asks for them once.
func (s *Service) LinkDefaults(ctx context.Context, actor events.Actor) ([]Link, error) {
	out := []Link{}
	for _, k := range NodeKinds() {
		if k.Template == "" {
			continue
		}
		var tid uuid.UUID
		err := s.pool.QueryRow(ctx, `SELECT id FROM mon_templates WHERE name = $1 AND source = 'builtin'`, k.Template).Scan(&tid)
		if err != nil {
			if dbErr(err) == ErrNotFound {
				continue // replaced by a template of the user with the same name
			}
			return nil, err
		}
		l, made, err := s.linkKind(ctx, tid, k.Kind)
		if err != nil {
			return nil, err
		}
		if made {
			s.audit(ctx, actor, "mon_template", tid, EventLinkSaved, map[string]any{"target": l.Target})
			out = append(out, l)
		}
	}
	return out, nil
}

// linkKind links a template to a kind unless it already is.
func (s *Service) linkKind(ctx context.Context, templateID uuid.UUID, kind string) (Link, bool, error) {
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `INSERT INTO mon_template_links (template_id, node_kind) VALUES ($1, $2)
		ON CONFLICT DO NOTHING RETURNING id`, templateID, kind).Scan(&id)
	if err != nil {
		if dbErr(err) == ErrNotFound {
			return Link{}, false, nil
		}
		return Link{}, false, dbErr(err)
	}
	s.forgetKinds()
	return Link{ID: id, TemplateID: templateID, NodeKind: &kind, Target: kindName(kind)}, true, nil
}

// untemplated names the hosts of a configuration that no template applies
// to: ClusterForge checks nothing on them.
func untemplated(cfg *engConfig) []string {
	var out []string
	for _, h := range cfg.hosts {
		if len(h.templates) == 0 {
			out = append(out, h.name)
		}
	}
	sort.Strings(out)
	return out
}

// untemplatedList is the list for an item: at most max names, then how many
// more.
func untemplatedList(names []string, max int) string {
	if len(names) <= max {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:max], ", ") + " en nog " + strconv.Itoa(len(names)-max) + " andere"
}

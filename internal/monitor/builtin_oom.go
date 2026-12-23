package monitor

import (
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// OOM kills as items. The agent reports every kill by the kernel's OOM
// killer as a change in the journal of its node. A container on Proxmox does
// not see the kernel log, so its host reports the kill, with the VMID of the
// guest. The items count such a kill on the guest when that is a node of
// ClusterForge, and on the Proxmox host otherwise. A kill because the host
// itself ran out of memory counts on the host as well.

const (
	// oomDefault is how many minutes an item looks back without a
	// parameter, oomMax the longest it can.
	oomDefault = 60
	oomMax     = 24 * 60
)

type oomKill struct {
	// node is the node whose agent reported the kill.
	node    uuid.UUID
	at      time.Time
	process string
	// guest is the VMID of the Proxmox guest the process ran in, "" for a
	// process of the node itself; unit is its systemd unit. wholeNode says
	// that the node itself ran out of memory, not a container or a service
	// with a limit of its own.
	guest, unit string
	wholeNode   bool
	// pveNode is the name of the reporting node in Proxmox, "" when it is
	// not a Proxmox host.
	pveNode string
}

// oomKills gives the kills of at least the last minutes, newest first. A
// round reads them once, and again only for an item that looks back further.
func (r *builtinRun) oomKills(minutes int) ([]oomKill, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.oomMinutes >= minutes || r.errs["oom"] != nil {
		return r.oom, r.errs["oom"]
	}
	r.oom, r.oomMinutes = nil, minutes
	rows, err := r.s.pool.Query(r.ctx, `SELECT c.node_id, c.ts, c.subject, coalesce(c.detail->>'guest', ''), coalesce(c.detail->>'unit', ''),
		coalesce(c.detail->>'limit', '') = 'node', coalesce(f.facts->'proxmox'->>'node', '')
		FROM node_changes c LEFT JOIN node_facts f ON f.node_id = c.node_id
		WHERE c.kind = 'oom' AND c.ts > $1 ORDER BY c.ts DESC, c.id DESC`, r.now.Add(-time.Duration(minutes)*time.Minute))
	if err != nil {
		r.errs["oom"] = err
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k oomKill
		if err := rows.Scan(&k.node, &k.at, &k.process, &k.guest, &k.unit, &k.wholeNode, &k.pveNode); err != nil {
			r.errs["oom"] = err
			return nil, err
		}
		r.oom = append(r.oom, k)
	}
	if err := rows.Err(); err != nil {
		r.errs["oom"] = err
		return nil, err
	}
	return r.oom, nil
}

// guestNode says whether the guest with this VMID on this Proxmox node is a
// node of ClusterForge, which then reports the kill itself.
func (r *builtinRun) guestNode(pveNode, vmid string) bool {
	d, err := r.proxmox()
	if err != nil || pveNode == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range r.nodes {
		if n.vmid == nil || strconv.Itoa(int(*n.vmid)) != vmid {
			continue
		}
		for i := range d.resources {
			x := &d.resources[i]
			if (x.typ == "qemu" || x.typ == "lxc") && x.vmid != nil && *x.vmid == *n.vmid && x.node == pveNode &&
				(n.proxmoxID == nil || x.conn == *n.proxmoxID) {
				return true
			}
		}
	}
	return false
}

// oomFor gives the kills of the last minutes that belong to a host: those
// on its own node, those its Proxmox host reported for it, and on a Proxmox
// host those in a guest that is no node of ClusterForge or that the host
// stopped because it ran out of memory itself.
func (r *builtinRun) oomFor(h *engHost, p []string) ([]oomKill, error) {
	if _, err := r.node(h); err != nil {
		return nil, err
	}
	minutes := oomDefault
	if v := param(p, 0); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > oomMax {
			return nil, invalid("geef het aantal minuten, van 1 tot %d", oomMax)
		}
		minutes = n
	}
	kills, err := r.oomKills(minutes)
	if err != nil {
		return nil, err
	}
	// Where this host runs as a guest, when Proxmox knows it.
	var hostNode, vmid string
	if g, err := r.pveGuest(h, nil); err == nil && g.vmid != nil {
		hostNode, vmid = g.node, strconv.Itoa(int(*g.vmid))
	}
	since := r.now.Add(-time.Duration(minutes) * time.Minute)
	var out []oomKill
	for _, k := range kills {
		if k.at.Before(since) {
			break
		}
		switch {
		case k.node == *h.nodeID && k.guest == "":
			out = append(out, k)
		case k.node == *h.nodeID:
			// In a guest: the host counts it when it ran out of memory
			// itself, or when the guest is no node that reports it.
			if k.wholeNode || !r.guestNode(k.pveNode, k.guest) {
				out = append(out, k)
			}
		case k.guest != "" && k.guest == vmid && k.pveNode == hostNode:
			k.guest = "" // on this host it is a process of its own
			out = append(out, k)
		}
	}
	return out, nil
}

// oomList names the processes, newest first, each once with how often.
func oomList(kills []oomKill) string {
	var order []string
	count := map[string]int{}
	for _, k := range kills {
		name := k.process
		switch {
		case k.guest != "":
			name += " (VMID " + k.guest + ")"
		case k.unit != "" && strings.TrimSuffix(k.unit, ".service") != k.process:
			name += " (" + k.unit + ")"
		}
		if count[name] == 0 {
			order = append(order, name)
		}
		count[name]++
	}
	for i, name := range order {
		if n := count[name]; n > 1 {
			order[i] = name + " " + strconv.Itoa(n) + "×"
		}
	}
	return strings.Join(order, ", ")
}

func init() {
	const g = "agent-data"
	addBuiltin("cf.oom.kills", "cf.oom.kills[<minuten>]", g, "Aantal processen dat de kernel stopte wegens geheugentekort (OOM-kill), in het laatste uur of het opgegeven aantal minuten. Een container op Proxmox krijgt de kills die zijn host voor hem meldt", "", "unsigned",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			kills, err := r.oomFor(h, p)
			return itoa(len(kills)), err
		})
	addBuiltin("cf.oom.list", "cf.oom.list[<minuten>]", g, "De processen die de kernel stopte wegens geheugentekort, de nieuwste eerst, met hun dienst en hoe vaak. Op een Proxmox-host staat het VMID erbij van een gast die geen node van ClusterForge is", "", "text",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			kills, err := r.oomFor(h, p)
			return oomList(kills), err
		})
}

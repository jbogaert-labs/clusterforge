package pvehost

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
)

// The cluster group of the Proxmox hosts: a ClusterForge cluster of type
// proxmox that holds the hosts as members. ClusterForge deploys nothing on
// it (it has no template); it exists so that everything that works per
// cluster knows which hosts belong together. The firewall plan opens the
// cluster ports of Proxmox VE (corosync, rpcbind) only to the other members
// of the cluster, and to the whole LAN while a host has no cluster.

// GroupType is the cluster type of the group.
const GroupType = "proxmox"

// GroupSlug and GroupName name a group that does not exist yet.
const (
	GroupSlug = "proxmox-hosts"
	GroupName = "Proxmox-hosts"
)

// GroupCluster is a ClusterForge cluster as the group plan sees it.
type GroupCluster struct {
	ID       uuid.UUID
	Slug     string
	Name     string
	Type     string
	Template string
	// Nodes are the ids of the cluster's nodes.
	Nodes []uuid.UUID
}

// GroupMember is one Proxmox host in the plan.
type GroupMember struct {
	NodeID   uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
	PVENode  string    `json:"pve_node"`
	Online   bool      `json:"online"`
	// State: member (already in the group), add (joins the group) or
	// other (in another cluster; stays there).
	State        string `json:"state"`
	OtherCluster string `json:"other_cluster,omitempty"`
}

// GroupPlan says what making or updating the group does.
type GroupPlan struct {
	ClusterID *uuid.UUID `json:"cluster_id,omitempty"`
	Slug      string     `json:"slug"`
	Name      string     `json:"name"`
	// Create: the cluster does not exist yet. Convert: an existing cluster
	// of Proxmox hosts only gets the type proxmox.
	Create  bool          `json:"create"`
	Convert bool          `json:"convert"`
	Members []GroupMember `json:"members"`
	// Missing are hosts that a Proxmox connection knows but that have no
	// agent: ClusterForge has no node for them, so they cannot join.
	Missing []string `json:"missing"`
	// Changes says whether applying the plan changes anything.
	Changes bool `json:"changes"`
}

// Adds gives the hosts that join the group.
func (p GroupPlan) Adds() []GroupMember {
	var out []GroupMember
	for _, m := range p.Members {
		if m.State == "add" {
			out = append(out, m)
		}
	}
	return out
}

// MissingError is the reason to refuse the group while hosts have no agent;
// empty when none is missing.
func (p GroupPlan) MissingError() string {
	if len(p.Missing) == 0 {
		return ""
	}
	return fmt.Sprintf("%s heeft geen agent: ClusterForge kent die host niet als node, dus het firewallplan van de andere hosts zou corosync voor hem sluiten. Installeer eerst de agent, of maak de groep toch (force) als de host niet in een Proxmox-cluster zit",
		strings.Join(p.Missing, ", "))
}

// PlanGroup works out the group for these hosts. nodeCluster gives the
// cluster of each host's node (absent when it has none).
func PlanGroup(hosts []Host, missing []Missing, clusters []GroupCluster, nodeCluster map[uuid.UUID]uuid.UUID) GroupPlan {
	isHost := map[uuid.UUID]bool{}
	for _, h := range hosts {
		isHost[h.NodeID] = true
	}
	byID := map[uuid.UUID]GroupCluster{}
	for _, c := range clusters {
		byID[c.ID] = c
	}
	group := pickGroup(clusters, isHost)
	p := GroupPlan{Slug: GroupSlug, Name: GroupName, Members: []GroupMember{}, Missing: []string{}}
	if group == nil {
		p.Create = true
	} else {
		id := group.ID
		p.ClusterID, p.Slug, p.Name = &id, group.Slug, group.Name
		p.Convert = group.Type != GroupType
	}
	for _, h := range hosts {
		m := GroupMember{NodeID: h.NodeID, Hostname: h.Hostname, PVENode: h.PVENode, Online: h.Online, State: "add"}
		if cid, ok := nodeCluster[h.NodeID]; ok {
			switch {
			case group != nil && cid == group.ID:
				m.State = "member"
			default:
				m.State = "other"
				m.OtherCluster = byID[cid].Name
			}
		}
		p.Members = append(p.Members, m)
	}
	sort.Slice(p.Members, func(i, j int) bool { return p.Members[i].PVENode < p.Members[j].PVENode })
	for _, m := range missing {
		if !slices.Contains(p.Missing, m.PVENode) {
			p.Missing = append(p.Missing, m.PVENode)
		}
	}
	sort.Strings(p.Missing)
	p.Changes = p.Convert || len(p.Adds()) > 0
	return p
}

// pickGroup chooses the cluster that is the group: one of type proxmox,
// otherwise a cluster without a template that holds only Proxmox hosts (one
// made by hand before the type existed). Nil when there is none.
func pickGroup(clusters []GroupCluster, isHost map[uuid.UUID]bool) *GroupCluster {
	sorted := slices.Clone(clusters)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Slug < sorted[j].Slug })
	for i := range sorted {
		if sorted[i].Type == GroupType {
			return &sorted[i]
		}
	}
	for i := range sorted {
		c := sorted[i]
		if c.Template != "" || len(c.Nodes) == 0 {
			continue
		}
		only := true
		for _, n := range c.Nodes {
			if !isHost[n] {
				only = false
				break
			}
		}
		if only {
			return &sorted[i]
		}
	}
	return nil
}

package httpapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/inventory"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// pveGroupPlan reads the hosts, clusters and nodes and works out the
// cluster group of the Proxmox hosts.
func (s *Server) pveGroupPlan(ctx context.Context) (pvehost.GroupPlan, error) {
	hosts, missing, err := s.pvehosts.Hosts(ctx)
	if err != nil {
		return pvehost.GroupPlan{}, err
	}
	rows, err := s.q.ListClusters(ctx)
	if err != nil {
		return pvehost.GroupPlan{}, err
	}
	nodes, err := s.q.ListNodes(ctx)
	if err != nil {
		return pvehost.GroupPlan{}, err
	}
	members := map[uuid.UUID][]uuid.UUID{}
	nodeCluster := map[uuid.UUID]uuid.UUID{}
	for _, n := range nodes {
		if n.Node.ClusterID != nil {
			members[*n.Node.ClusterID] = append(members[*n.Node.ClusterID], n.Node.ID)
			nodeCluster[n.Node.ID] = *n.Node.ClusterID
		}
	}
	clusters := make([]pvehost.GroupCluster, 0, len(rows))
	for _, r := range rows {
		c := r.Cluster
		clusters = append(clusters, pvehost.GroupCluster{ID: c.ID, Slug: c.Slug, Name: c.Name, Type: c.Type, Template: deref(c.TemplateName), Nodes: members[c.ID]})
	}
	return pvehost.PlanGroup(hosts, missing, clusters, nodeCluster), nil
}

func (s *Server) GetPveHostGroup(w http.ResponseWriter, r *http.Request) {
	p, err := s.pveGroupPlan(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// ApplyPveHostGroup makes the group or brings it up to date: it creates the
// cluster (or gives an existing cluster of Proxmox hosts the type proxmox)
// and puts the hosts without a cluster in it. It only changes the
// inventory; nothing runs on the hosts. Hosts in another cluster stay
// there.
func (s *Server) ApplyPveHostGroup(w http.ResponseWriter, r *http.Request) {
	pr, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.PveHostGroupInput
	if !decode(w, r, &in) {
		return
	}
	plan, err := s.pveGroupPlan(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if why := plan.MissingError(); why != "" && !deref(in.Force) {
		writeError(w, http.StatusBadRequest, "validation", why)
		return
	}
	actor := events.User(pr.User.ID)
	ctx := r.Context()
	var id uuid.UUID
	switch {
	case plan.Create:
		c, err := s.inv.CreateCluster(ctx, actor, inventory.ClusterFields{
			Slug: plan.Slug, Name: plan.Name, Type: pvehost.GroupType, Environment: store.EnvironmentProd,
			Description: "Proxmox VE-hosts. ClusterForge rolt hier niets op uit; de groep beperkt de clusterpoorten van Proxmox (corosync, rpcbind) tot de leden.",
		})
		if s.inventoryError(w, r, err) {
			return
		}
		id = c.ID
	default:
		id = *plan.ClusterID
		if plan.Convert {
			_, err := s.inv.UpdateCluster(ctx, actor, id, func(f *inventory.ClusterFields) { f.Type = pvehost.GroupType })
			if s.inventoryError(w, r, err) {
				return
			}
		}
	}
	for _, m := range plan.Adds() {
		cid := id
		if _, err := s.inv.UpdateNode(ctx, actor, m.NodeID, func(f *inventory.NodeFields) { f.ClusterID = &cid }); s.inventoryError(w, r, err) {
			return
		}
	}
	after, err := s.pveGroupPlan(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, after)
}

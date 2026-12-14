package httpapi

import (
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/commands"
	"github.com/Jonasz1996/clusterforge/internal/docs"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Herstelknoppen in het draaiboek (backlog 1). De stappen komen uit het
// draaiboek van de template en uit wat ClusterForge van het cluster weet;
// het scherm toont het script en vraagt bevestiging, en draait de stap als
// eenmalig commando (POST /commands/once) met de gewone prodcontrole.

type runbookStepOut struct {
	Key      string `json:"key"`
	Section  string `json:"section"`
	Title    string `json:"title"`
	Script   string `json:"script"`
	On       string `json:"on"`
	ReadOnly bool   `json:"read_only"`
	// NodeIDs zijn de nodes waarop de stap draait; leeg bij een node naar
	// keuze of als geen node het VIP heeft.
	NodeIDs []uuid.UUID `json:"node_ids"`
	Note    string      `json:"note,omitempty"`
}

type runbookNodeOut struct {
	ID        uuid.UUID `json:"id"`
	Hostname  string    `json:"hostname"`
	Online    bool      `json:"online"`
	VIPHolder bool      `json:"vip_holder"`
}

type runbookStepsOut struct {
	ClusterID uuid.UUID        `json:"cluster_id"`
	Slug      string           `json:"slug"`
	Prod      bool             `json:"prod"`
	Steps     []runbookStepOut `json:"steps"`
	Nodes     []runbookNodeOut `json:"nodes"`
}

func (s *Server) ListRunbookSteps(w http.ResponseWriter, r *http.Request, params gen.ListRunbookStepsParams) {
	id := params.Cluster
	ctx := r.Context()
	c, err := s.docs.GatherCluster(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, docs.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "cluster niet gevonden")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	all, err := s.updates.Overview(ctx)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := runbookStepsOut{ClusterID: c.ID, Slug: c.Slug, Prod: c.Env == "prod", Steps: []runbookStepOut{}, Nodes: []runbookNodeOut{}}
	var online, holders []uuid.UUID
	for _, n := range all {
		if n.ClusterID == nil || *n.ClusterID != id {
			continue
		}
		ok := n.Online && n.Supported
		out.Nodes = append(out.Nodes, runbookNodeOut{ID: n.NodeID, Hostname: n.Hostname, Online: ok, VIPHolder: n.VIPHolder})
		if ok {
			online = append(online, n.NodeID)
			if n.VIPHolder {
				holders = append(holders, n.NodeID)
			}
		}
	}
	for _, st := range docs.Steps(&c) {
		o := runbookStepOut{Key: st.Key, Section: st.Section, Title: st.Title, Script: st.Script, On: st.On,
			ReadOnly: commands.ReadOnly(st.Script), NodeIDs: []uuid.UUID{}}
		switch st.On {
		case "all":
			o.NodeIDs = append(o.NodeIDs, online...)
		case "vip":
			if len(holders) == 1 {
				o.NodeIDs = append(o.NodeIDs, holders...)
			} else {
				o.Note = "ClusterForge ziet nu niet één node met het VIP; kies zelf een node."
			}
		}
		out.Steps = append(out.Steps, o)
	}
	writeJSON(w, http.StatusOK, out)
}

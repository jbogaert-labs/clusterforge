package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Update-snapshots (backlog 3): de snapshots die het update-venster nam.
// ClusterForge verwijdert ze nooit vanzelf; hier zie je ze en ruim je ze
// op, altijd met bevestiging in het scherm.

// updateSnapshotOld is vanaf wanneer een update-snapshot op het overzicht
// komt: een oude snapshot groeit mee en remt de schijf.
const updateSnapshotOld = 14 * 24 * time.Hour

type updateSnapshotOut struct {
	ID           uuid.UUID  `json:"id"`
	NodeID       uuid.UUID  `json:"node_id"`
	Hostname     string     `json:"hostname"`
	Cluster      string     `json:"cluster"`
	Host         string     `json:"host"`
	Type         string     `json:"type"`
	VMID         int        `json:"vmid"`
	Name         string     `json:"name"`
	JobID        *uuid.UUID `json:"job_id"`
	TakenAt      time.Time  `json:"taken_at"`
	RolledBackAt *time.Time `json:"rolled_back_at"`
}

func (s *Server) ListUpdateSnapshots(w http.ResponseWriter, r *http.Request) {
	rows, err := s.q.ListUpdateSnapshots(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := []updateSnapshotOut{}
	for _, x := range rows {
		out = append(out, updateSnapshotOut{
			ID: x.ID, NodeID: x.NodeID, Hostname: x.Hostname, Cluster: x.ClusterName, Host: x.HostHostname, Type: x.GuestType,
			VMID: int(x.Vmid), Name: x.Name, JobID: x.JobID, TakenAt: x.TakenAt, RolledBackAt: x.RolledBackAt,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"snapshots": out})
}

func (s *Server) DeleteUpdateSnapshots(w http.ResponseWriter, r *http.Request) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		IDs []uuid.UUID `json:"ids"`
	}
	if !decode(w, r, &in) {
		return
	}
	if len(in.IDs) == 0 || len(in.IDs) > 50 {
		writeError(w, http.StatusBadRequest, "invalid", "kies 1 tot 50 snapshots")
		return
	}
	uid := p.User.ID
	var started []store.Job
	var failed []string
	for _, id := range in.IDs {
		j, err := s.pvehosts.DeleteUpdateSnapshot(r.Context(), events.User(uid), &uid, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			failed = append(failed, id.String()+": niet gevonden of al verwijderd")
		case err != nil:
			failed = append(failed, err.Error())
		case j.ID != uuid.Nil:
			started = append(started, j)
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"job_ids": jobIDs(started), "failed": failed})
}

// RollbackUpdateSnapshot zet de gast terug naar de snapshot (backlog 270).
func (s *Server) RollbackUpdateSnapshot(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	j, err := s.pvehosts.StartSnapshotRollback(r.Context(), events.User(p.User.ID), id)
	if err != nil {
		s.pveHostError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toAPIJob(j, &p.User.Username))
}

// updateSnapshotAttention: update-snapshots ouder dan twee weken.
func (s *Server) updateSnapshotAttention(ctx context.Context) []gen.AttentionItem {
	rows, err := s.q.ListUpdateSnapshots(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "update-snapshots lezen", "err", err)
		return nil
	}
	// Backlog 299: de oudste eerst, met hun leeftijd.
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].TakenAt.Before(rows[j].TakenAt) })
	var old []string
	for _, x := range rows {
		if age := time.Since(x.TakenAt); age >= updateSnapshotOld {
			old = append(old, fmt.Sprintf("%s (%s, %d dagen)", x.Hostname, x.Name, int(age/(24*time.Hour))))
		}
	}
	if len(old) == 0 {
		return nil
	}
	return []gen.AttentionItem{{
		Id: "update-snapshots", Tone: gen.AttentionItemToneAmber, Count: len(old), Href: "/updates/snapshots",
		Title:  plural(len(old), "update-snapshot is", "update-snapshots zijn") + " ouder dan twee weken",
		Detail: names(old),
		Help:   ptr("ClusterForge nam deze snapshots vóór een update of vóór Toepassen. Het verwijdert ze nooit vanzelf; een oude snapshot neemt steeds meer ruimte in. Ruim ze op bij Updates → Snapshots als de update goed is: per snapshot, of met Alles van deze taak verwijderen, telkens met bevestiging."),
	}}
}

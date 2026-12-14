package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/databases"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// GetDbSelfHeal: hoe ClusterForge een vastgelopen MariaDB in dit cluster
// behandelt (opdracht Jonas 1/12).
func (s *Server) GetDbSelfHeal(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID) {
	ctx := r.Context()
	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM clusters WHERE id = $1)`, clusterID).Scan(&exists); err != nil {
		s.internalError(w, r, err)
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "not_found", "cluster niet gevonden")
		return
	}
	mode, err := databases.SelfHealMode(ctx, s.pool, clusterID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	recent, err := s.dbSelfHealRecent(ctx, clusterID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, gen.DbSelfHeal{Mode: gen.DbSelfHealMode(mode), Recent: &recent})
}

// dbSelfHealRecent (backlog 358): de laatste ingrepen van het zelfherstel,
// zodat het Herstel-paneel ze toont zonder het logboek te doorzoeken.
func (s *Server) dbSelfHealRecent(ctx context.Context, clusterID uuid.UUID) ([]gen.DbSelfHealEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT e.ts, coalesce(e.payload->>'hostname', ''), e.action,
			coalesce(nullif(e.payload->>'error', ''), nullif(e.payload->>'query', ''), e.payload->>'reason', '')
		FROM events e
		WHERE e.cluster_id = $1 AND e.ts > now() - interval '30 days' AND e.action IN ('cluster.database_stuck', 'cluster.database_stuck_killed',
			'cluster.database_stuck_restarted', 'cluster.database_stuck_alarm', 'cluster.database_stuck_resolved',
			'cluster.database_auto_upgrade_off', 'cluster.database_upgrade_ran', 'cluster.database_upgrade_failed')
		ORDER BY e.ts DESC, e.id DESC LIMIT 10`, clusterID)
	if err != nil {
		return nil, err
	}
	kinds := map[string]gen.DbSelfHealEventKind{
		"cluster.database_stuck": "detected", "cluster.database_stuck_killed": "killed", "cluster.database_stuck_restarted": "restarted",
		"cluster.database_stuck_alarm": "alarm", "cluster.database_stuck_resolved": "resolved", "cluster.database_auto_upgrade_off": "auto_upgrade_off",
		"cluster.database_upgrade_ran": "upgrade_ran", "cluster.database_upgrade_failed": "upgrade_failed",
	}
	out := []gen.DbSelfHealEvent{}
	for rows.Next() {
		var ev gen.DbSelfHealEvent
		var action string
		if err := rows.Scan(&ev.Ts, &ev.Node, &action, &ev.Detail); err != nil {
			rows.Close()
			return nil, err
		}
		ev.Kind = kinds[action]
		if r := []rune(ev.Detail); len(r) > 200 {
			ev.Detail = string(r[:200]) + "…"
		}
		out = append(out, ev)
	}
	rows.Close()
	return out, rows.Err()
}

// SetDbSelfHeal zet de stand van een cluster (admin).
func (s *Server) SetDbSelfHeal(w http.ResponseWriter, r *http.Request, clusterID uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.SetDbSelfHealJSONRequestBody
	if !decode(w, r, &in) {
		return
	}
	mode := string(in.Mode)
	if mode != databases.SelfHealAuto && mode != databases.SelfHealNotify && mode != databases.SelfHealOff {
		writeError(w, http.StatusBadRequest, "validation", "kies auto, notify of off")
		return
	}
	err := s.databases.SetSelfHealMode(r.Context(), events.User(p.User.ID), clusterID, mode)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, http.StatusNotFound, "not_found", "cluster niet gevonden")
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, gen.DbSelfHeal{Mode: in.Mode})
}

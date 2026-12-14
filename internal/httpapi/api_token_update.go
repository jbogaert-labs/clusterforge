package httpapi

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// UpdateApiToken wijzigt naam, clusters, scopes of rem van een API-token
// zonder nieuw geheim (backlog 91): een dashboard dat het token gebruikt,
// blijft gewoon werken.
func (s *Server) UpdateApiToken(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in gen.ApiTokenUpdate
	if !decode(w, r, &in) {
		return
	}
	names, err := s.clusterNames(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var bad string
	var t store.ApiToken
	err = pgx.BeginFunc(r.Context(), s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetAPIToken(r.Context(), id)
		if err != nil {
			return err
		}
		upd := store.UpdateAPITokenParams{ID: id, Name: cur.Name, ClusterIds: cur.ClusterIds, Scopes: cur.Scopes, Rate: cur.Rate}
		var changed []string
		if in.Name != nil {
			n := strings.TrimSpace(*in.Name)
			if n == "" || len(n) > 100 {
				bad = "geef het token een naam van hoogstens 100 tekens"
				return nil
			}
			if n != cur.Name {
				changed = append(changed, "name")
			}
			upd.Name = n
		}
		if in.ClusterIds != nil {
			ids := make([]uuid.UUID, 0, len(*in.ClusterIds))
			for _, c := range *in.ClusterIds {
				if _, ok := names[c]; !ok {
					bad = "onbekend cluster"
					return nil
				}
				if !slices.Contains(ids, c) {
					ids = append(ids, c)
				}
			}
			if !sameSet(ids, cur.ClusterIds) {
				changed = append(changed, "cluster_ids")
			}
			upd.ClusterIds = ids
		}
		if in.Scopes != nil {
			scopes := make([]string, 0, len(*in.Scopes))
			for _, sc := range *in.Scopes {
				if !sc.Valid() {
					bad = "onbekende scope: " + string(sc)
					return nil
				}
				if !slices.Contains(scopes, string(sc)) {
					scopes = append(scopes, string(sc))
				}
			}
			if !sameSet(scopes, cur.Scopes) {
				changed = append(changed, "scopes")
			}
			upd.Scopes = scopes
		}
		if hasAIScopes(upd.Scopes) && len(upd.ClusterIds) > 0 {
			bad = aiScopeClusterMsg
			return nil
		}
		if in.Rate != nil {
			if !in.Rate.Valid() {
				bad = "rem moet normal of high zijn"
				return nil
			}
			if string(*in.Rate) != cur.Rate {
				changed = append(changed, "rate")
			}
			upd.Rate = string(*in.Rate)
		}
		if t, err = q.UpdateAPIToken(r.Context(), upd); err != nil {
			return err
		}
		if len(changed) == 0 {
			return nil
		}
		return s.ev.Write(r.Context(), q, events.Event{
			Actor: events.User(p.User.ID), SubjectType: "api_token", SubjectID: id.String(), Action: "api_token.updated",
			Payload: map[string]any{"name": t.Name, "prefix": t.Prefix, "changed": changed, "cluster_ids": t.ClusterIds,
				"scopes": t.Scopes, "rate": t.Rate, "old_name": cur.Name},
		})
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeError(w, http.StatusNotFound, "not_found", "API-token niet gevonden")
		return
	case err != nil:
		s.internalError(w, r, err)
		return
	case bad != "":
		writeError(w, http.StatusBadRequest, "validation", bad)
		return
	}
	by := ""
	if t.CreatedBy != nil {
		_ = s.pool.QueryRow(r.Context(), `SELECT username FROM users WHERE id = $1`, *t.CreatedBy).Scan(&by)
	}
	writeJSON(w, http.StatusOK, toAPIToken(t, by, names))
}

// sameSet: dezelfde waarden, los van de volgorde.
func sameSet[T comparable](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	for _, x := range a {
		if !slices.Contains(b, x) {
			return false
		}
	}
	return true
}

// ClearApiTokenKnownIps wist de gekende adressen van een token (backlog
// 106), bv. na een verhuis van het dashboard. Het volgende gebruik staat
// dan weer als "voor het eerst" in het logboek.
func (s *Server) ClearApiTokenKnownIps(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	found := false
	err := pgx.BeginFunc(r.Context(), s.pool, func(tx pgx.Tx) error {
		var name string
		var n int
		err := tx.QueryRow(r.Context(), `UPDATE api_tokens t SET known_ips = '{}' FROM (SELECT id, cardinality(known_ips) AS n FROM api_tokens WHERE id = $1 FOR UPDATE) o
			WHERE t.id = o.id RETURNING t.name, o.n`, id).Scan(&name, &n)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return s.ev.Write(r.Context(), s.q.WithTx(tx), events.Event{Actor: events.User(p.User.ID), SubjectType: "api_token", SubjectID: id.String(),
			Action: "api_token.known_ips_cleared", Payload: map[string]any{"name": name, "count": n}})
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "API-token niet gevonden")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

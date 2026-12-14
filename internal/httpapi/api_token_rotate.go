package httpapi

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// rotateAPIToken geeft een API-token (cfa_) een nieuw geheim met dezelfde
// naam, scope en clusters (backlog 77). Het oude geheim werkt meteen niet
// meer; ttl_days zet een nieuwe termijn (0 = verloopt niet).
func (s *Server) RotateApiToken(w http.ResponseWriter, r *http.Request, id uuid.UUID) {
	p, ok := requireAdmin(w, r)
	if !ok {
		return
	}
	var in struct {
		TTLDays int `json:"ttl_days"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.TTLDays < 0 || in.TTLDays > 3650 {
		writeError(w, http.StatusBadRequest, "validation", "geldigheid moet tussen 0 (nooit verlopen) en 3650 dagen liggen")
		return
	}
	var expires *time.Time
	if in.TTLDays > 0 {
		e := time.Now().Add(time.Duration(in.TTLDays) * 24 * time.Hour)
		expires = &e
	}
	token, err := newAPIToken()
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	hash := hashAPIToken(token)
	var t store.ApiToken
	found := false
	err = pgx.BeginFunc(r.Context(), s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE api_tokens SET token_hash = $2, prefix = $3, expires_at = $4, last_used_at = NULL, last_used_ip = ''
			WHERE id = $1`, id, hash, token[:len(apiTokenPrefix)+6], expires)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		found = true
		q := s.q.WithTx(tx)
		if t, err = q.GetAPITokenByHash(r.Context(), hash); err != nil {
			return err
		}
		return s.ev.Write(r.Context(), q, events.Event{
			Actor: events.User(p.User.ID), SubjectType: "api_token", SubjectID: t.ID.String(), Action: "api_token.rotated",
			Payload: map[string]any{"name": t.Name, "prefix": t.Prefix, "expires_at": t.ExpiresAt},
		})
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "API-token niet gevonden")
		return
	}
	names, err := s.clusterNames(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	by := ""
	if t.CreatedBy != nil {
		_ = s.pool.QueryRow(r.Context(), `SELECT username FROM users WHERE id = $1`, *t.CreatedBy).Scan(&by)
	}
	writeJSON(w, http.StatusOK, gen.NewApiToken{Token: token, Item: toAPIToken(t, by, names)})
}

package monitor

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Access per host group: a read-only user (viewer) can be limited to the
// hosts with certain tags (such as hostgroup=Network) or of certain
// clusters, and may be allowed to acknowledge and close the problems of
// those hosts. A viewer without a limit sees everything, as before; an
// administrator always sees and changes everything.

// EventAccessSaved is written when the access of a user changes.
const EventAccessSaved = "monitor.access_saved"

// UserAccess is the monitoring access of one user.
type UserAccess struct {
	UserID   uuid.UUID `json:"user_id"`
	Username string    `json:"username"`
	Role     string    `json:"role"`
	// Restricted says the user sees only the hosts below.
	Restricted bool        `json:"restricted"`
	HostTags   []Tag       `json:"host_tags"`
	ClusterIDs []uuid.UUID `json:"cluster_ids"`
	// CanAck lets the user acknowledge and close problems of the hosts it
	// sees.
	CanAck    bool       `json:"can_ack"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// UserAccessInput changes the access of a user. Without tags and
// clusters the user sees every host.
type UserAccessInput struct {
	HostTags   []Tag       `json:"host_tags"`
	ClusterIDs []uuid.UUID `json:"cluster_ids"`
	CanAck     bool        `json:"can_ack"`
}

// Scope is what one user may see; nil means everything.
type Scope struct {
	HostTags   []Tag
	ClusterIDs []uuid.UUID
	CanAck     bool
	restricted bool
}

// Restricted says the scope limits the hosts.
func (sc *Scope) Restricted() bool { return sc != nil && sc.restricted }

// AllowsHost says whether the scope covers a host: one of its tags, or its
// cluster.
func (sc *Scope) AllowsHost(h Host) bool {
	if !sc.Restricted() {
		return true
	}
	if h.ClusterID != nil && slices.Contains(sc.ClusterIDs, *h.ClusterID) {
		return true
	}
	for _, want := range sc.HostTags {
		if slices.ContainsFunc(h.Tags, func(t Tag) bool {
			return strings.EqualFold(t.Tag, want.Tag) && (want.Value == "" || t.Value == want.Value)
		}) {
			return true
		}
	}
	return false
}

// allowsCluster says whether the scope covers a whole cluster.
func (sc *Scope) allowsCluster(id uuid.UUID) bool {
	return !sc.Restricted() || slices.Contains(sc.ClusterIDs, id)
}

// allowsProblem says whether the scope covers a problem: its host, or for
// a cluster problem the cluster.
func (sc *Scope) allowsProblem(p Problem, hosts map[uuid.UUID]Host) bool {
	if !sc.Restricted() {
		return true
	}
	if p.HostID != nil {
		h, ok := hosts[*p.HostID]
		return ok && sc.AllowsHost(h)
	}
	return p.ClusterID != nil && sc.allowsCluster(*p.ClusterID)
}

// ClusterScope is the scope of an API token that is limited to clusters: the
// hosts and problems of those clusters. Without clusters it is nil, which is
// everything.
func ClusterScope(ids []uuid.UUID) *Scope {
	if len(ids) == 0 {
		return nil
	}
	return &Scope{ClusterIDs: ids, restricted: true}
}

// allowsEngine is AllowsHost for a host of the engine.
func (sc *Scope) allowsEngine(h *engHost) bool {
	return sc.AllowsHost(Host{ClusterID: h.clusterID, Tags: h.tags})
}

// ScopeFor gives the scope of a user; nil for everything.
func (s *Service) ScopeFor(ctx context.Context, userID uuid.UUID) (*Scope, error) {
	var tags []byte
	sc := &Scope{}
	err := s.pool.QueryRow(ctx, `SELECT host_tags, cluster_ids, can_ack FROM mon_user_access WHERE user_id = $1`, userID).Scan(&tags, &sc.ClusterIDs, &sc.CanAck)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	unjs(tags, &sc.HostTags)
	sc.restricted = len(sc.HostTags) > 0 || len(sc.ClusterIDs) > 0
	return sc, nil
}

// HostsIn gives the hosts a scope covers.
func (s *Service) HostsIn(ctx context.Context, sc *Scope) ([]Host, error) {
	all, err := s.ListHosts(ctx)
	if err != nil || !sc.Restricted() {
		return all, err
	}
	out := []Host{}
	for _, h := range all {
		if sc.AllowsHost(h) {
			out = append(out, h)
		}
	}
	return out, nil
}

// ProblemsIn is ListProblems limited to a scope.
func (s *Service) ProblemsIn(ctx context.Context, sc *Scope, resolved bool, limit int) ([]Problem, error) {
	list, err := s.ListProblems(ctx, resolved, limit)
	if err != nil || !sc.Restricted() {
		return list, err
	}
	hosts, err := s.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]Host, len(hosts))
	for _, h := range hosts {
		byID[h.ID] = h
	}
	out := []Problem{}
	for _, p := range list {
		if sc.allowsProblem(p, byID) {
			out = append(out, p)
		}
	}
	return out, nil
}

// HostAllowed says whether a scope covers the host with this id; a host
// that is not there counts as not allowed (ErrNotFound).
func (s *Service) HostAllowed(ctx context.Context, sc *Scope, id uuid.UUID) error {
	if !sc.Restricted() {
		return nil
	}
	h, err := s.host(ctx, id)
	if err != nil {
		return err
	}
	if !sc.AllowsHost(h) {
		return ErrNotFound
	}
	return nil
}

// ProblemAllowed says whether a scope covers a problem.
func (s *Service) ProblemAllowed(ctx context.Context, sc *Scope, id uuid.UUID) error {
	list, err := s.listProblems(ctx, `p.id = $1`, id)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return ErrNotFound
	}
	if !sc.Restricted() {
		return nil
	}
	hosts := map[uuid.UUID]Host{}
	if h := list[0].HostID; h != nil {
		if host, err := s.host(ctx, *h); err == nil {
			hosts[*h] = host
		}
	}
	if !sc.allowsProblem(list[0], hosts) {
		return ErrNotFound
	}
	return nil
}

// ListAccess gives the access of every active user.
func (s *Service) ListAccess(ctx context.Context) ([]UserAccess, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.id, u.username, u.role::text, coalesce(a.host_tags, '[]'), coalesce(a.cluster_ids, '{}'),
		coalesce(a.can_ack, false), a.updated_at
		FROM users u LEFT JOIN mon_user_access a ON a.user_id = u.id
		WHERE u.disabled_at IS NULL ORDER BY lower(u.username)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UserAccess{}
	for rows.Next() {
		var a UserAccess
		var tags []byte
		if err := rows.Scan(&a.UserID, &a.Username, &a.Role, &tags, &a.ClusterIDs, &a.CanAck, &a.UpdatedAt); err != nil {
			return nil, err
		}
		a.HostTags = []Tag{}
		unjs(tags, &a.HostTags)
		a.Restricted = a.Role != "admin" && (len(a.HostTags) > 0 || len(a.ClusterIDs) > 0)
		out = append(out, a)
	}
	return out, rows.Err()
}

// SaveAccess sets the access of a user; no tags, clusters or ack right
// removes the limit.
func (s *Service) SaveAccess(ctx context.Context, actor events.Actor, userID uuid.UUID, in UserAccessInput) (UserAccess, error) {
	var role string
	err := s.pool.QueryRow(ctx, `SELECT role::text FROM users WHERE id = $1 AND disabled_at IS NULL`, userID).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return UserAccess{}, ErrNotFound
	}
	if err != nil {
		return UserAccess{}, err
	}
	if role == "admin" {
		return UserAccess{}, invalid("een beheerder ziet altijd alles; beperk alleen kijkers")
	}
	tags := []Tag{}
	for _, t := range in.HostTags {
		t.Tag, t.Value = strings.TrimSpace(t.Tag), strings.TrimSpace(t.Value)
		if t.Tag != "" {
			tags = append(tags, t)
		}
	}
	if in.ClusterIDs == nil {
		in.ClusterIDs = []uuid.UUID{}
	}
	if len(tags) == 0 && len(in.ClusterIDs) == 0 && !in.CanAck {
		_, err = s.pool.Exec(ctx, `DELETE FROM mon_user_access WHERE user_id = $1`, userID)
	} else {
		_, err = s.pool.Exec(ctx, `INSERT INTO mon_user_access (user_id, host_tags, cluster_ids, can_ack) VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id) DO UPDATE SET host_tags = $2, cluster_ids = $3, can_ack = $4, updated_at = now()`,
			userID, js(tags), in.ClusterIDs, in.CanAck)
	}
	if err != nil {
		return UserAccess{}, dbErr(err)
	}
	s.audit(ctx, actor, "user", userID, EventAccessSaved, map[string]any{"tags": len(tags), "clusters": len(in.ClusterIDs), "can_ack": in.CanAck})
	list, err := s.ListAccess(ctx)
	if err != nil {
		return UserAccess{}, err
	}
	for _, a := range list {
		if a.UserID == userID {
			return a, nil
		}
	}
	return UserAccess{}, ErrNotFound
}

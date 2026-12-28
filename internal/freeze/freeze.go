// Package freeze is the change freeze (plugin wijzigingsstop): a period in
// which ClusterForge starts no planned change by itself. Someone who is away
// for two weeks does not want an automatic update, a maintenance round or a
// failover test to go wrong while nobody is there to look.
//
// A freeze holds back what ClusterForge plans by itself: automatic updates
// and security updates, automatic maintenance, updating agents, planned
// failover tests, and applying settings automatically (firewall, CrowdSec,
// hardening baseline, OPNsense, Zabbix, Docker subnets). Each of those asks
// its Gate before it starts and leaves the work for later while a freeze is
// on.
//
// Everything else goes on: monitoring and notifications, back-ups and their
// checks, self-healing, blocking attackers, and whatever a person starts by
// hand. A task that already runs when the freeze starts runs to its end.
package freeze

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Plugin is the key of the plugin.
const Plugin = "wijzigingsstop"

// The automatic changes a freeze holds back. The value goes into the table
// and the API.
const (
	Updates      = "updates"
	SecUpdates   = "security-updates"
	KEVUpdates   = "kev-updates"
	Upkeep       = "upkeep"
	Agents       = "agents"
	FailoverTest = "failover-tests"
	Firewall     = "firewall"
	CrowdSec     = "crowdsec"
	Baseline     = "baseline"
	OPNsense     = "opnsense"
	ZabbixAgent  = "zabbix-agent"
	ZabbixPacks  = "zabbix-templates"
	DockerNet    = "docker-subnets"
)

// Kind is one sort of automatic change a freeze holds back.
type Kind struct {
	What  string `json:"what"`
	Label string `json:"label"`
	// Allowed: a new freeze lets this kind through unless the admin says
	// otherwise.
	Allowed bool `json:"allowed"`
}

// Kinds are the automatic changes a freeze holds back, in the order the page
// shows them.
var Kinds = []Kind{
	{What: Updates, Label: "Automatisch bijwerken van clusters en nodes"},
	{What: SecUpdates, Label: "Beveiligingsupdates in het updatevenster"},
	// A vulnerability that is being exploited does not wait for the end of
	// a holiday, unless the admin wants that too.
	{What: KEVUpdates, Label: "Beveiligingsupdates voor actief misbruikte lekken (KEV)", Allowed: true},
	{What: Upkeep, Label: "Automatisch onderhoud in het onderhoudsvenster"},
	{What: Agents, Label: "Agents vanzelf bijwerken"},
	{What: FailoverTest, Label: "Geplande failovertests"},
	{What: Firewall, Label: "Firewall automatisch toepassen"},
	{What: CrowdSec, Label: "CrowdSec automatisch toepassen"},
	{What: Baseline, Label: "Hardening-baseline automatisch toepassen"},
	{What: OPNsense, Label: "OPNsense automatisch bijhouden (aliassen, DNS, DHCP)"},
	{What: ZabbixAgent, Label: "Zabbix-agent automatisch toepassen"},
	{What: ZabbixPacks, Label: "Zabbix-templates per app automatisch toepassen"},
	{What: DockerNet, Label: "Docker-subnetten automatisch aanpassen"},
}

// Label gives the name of a kind.
func Label(what string) string {
	for _, k := range Kinds {
		if k.What == what {
			return k.Label
		}
	}
	return what
}

// DefaultAllow are the kinds a new freeze lets through when the admin does
// not choose.
func DefaultAllow() []string {
	out := []string{}
	for _, k := range Kinds {
		if k.Allowed {
			out = append(out, k.What)
		}
	}
	return out
}

func known(what string) bool {
	return slices.ContainsFunc(Kinds, func(k Kind) bool { return k.What == what })
}

const (
	// MaxDays is the longest freeze: longer than this without updates is a
	// risk of its own.
	MaxDays = 90
	// MaxReason is the longest reason.
	MaxReason = 200
	// refresh is how often the freezes are read again (another server of an
	// HA pair may have changed them).
	refresh = 30 * time.Second
	// stale is how old the freezes in memory may be before a Gate reads
	// them again itself. The loop reads every refresh; this covers a loop
	// that does not run.
	stale = 2 * refresh
	// noteEvery is how often one held change is written down again.
	noteEvery = 10 * time.Minute
	// pastShown is how many freezes that are over the page shows.
	pastShown = 10
)

// States of a freeze.
const (
	StatePlanned   = "planned"
	StateActive    = "active"
	StateEnded     = "ended"
	StateWithdrawn = "withdrawn"
)

// Freeze is one period without automatic changes.
type Freeze struct {
	ID       uuid.UUID `json:"id"`
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Reason   string    `json:"reason"`
	// Allow are the kinds that still go during this freeze.
	Allow     []string   `json:"allow"`
	CreatedBy string     `json:"created_by"`
	CreatedAt time.Time  `json:"created_at"`
	EndedAt   *time.Time `json:"ended_at,omitempty"`
	EndedBy   string     `json:"ended_by,omitempty"`
	State     string     `json:"state"`
	Held      []Held     `json:"held"`
}

// Held is an automatic change a freeze held back.
type Held struct {
	What    string    `json:"what"`
	Label   string    `json:"label"`
	Target  string    `json:"target"`
	FirstAt time.Time `json:"first_at"`
	LastAt  time.Time `json:"last_at"`
}

// Until is the moment the freeze stops: its end, or earlier when someone
// ended it.
func (f Freeze) Until() time.Time {
	if f.EndedAt != nil && f.EndedAt.Before(f.EndsAt) {
		return *f.EndedAt
	}
	return f.EndsAt
}

// StateAt gives the state of the freeze at now.
func (f Freeze) StateAt(now time.Time) string {
	switch {
	case f.EndedAt != nil && !f.EndedAt.After(f.StartsAt):
		return StateWithdrawn
	case now.Before(f.StartsAt):
		return StatePlanned
	case now.Before(f.Until()):
		return StateActive
	}
	return StateEnded
}

// Text is what an automatic change that waits says about it.
func (f Freeze) Text() string {
	return fmt.Sprintf("wijzigingsstop tot %s", f.Until().Local().Format("2-1-2006 15:04"))
}

// Overview is what the page shows.
type Overview struct {
	Now     time.Time `json:"now"`
	Active  *Freeze   `json:"active,omitempty"`
	Planned []Freeze  `json:"planned"`
	Past    []Freeze  `json:"past"`
	Kinds   []Kind    `json:"kinds"`
	MaxDays int       `json:"max_days"`
}

// Input is a new freeze.
type Input struct {
	// StartsAt: nil or a moment in the past starts the freeze now.
	StartsAt *time.Time
	EndsAt   time.Time
	Reason   string
	// Allow: the kinds that still go; nil is DefaultAllow.
	Allow []string
}

// FieldError is a wrong field in the input.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// ErrNotFound: no freeze with that id.
var ErrNotFound = errors.New("wijzigingsstop niet gevonden")

// ErrOver: the freeze is over already.
var ErrOver = errors.New("deze wijzigingsstop is al voorbij")

// Service keeps the freezes.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	// On says whether the plugin is on; nil is on.
	On  func() bool
	Now func() time.Time

	mu     sync.Mutex
	list   []Freeze // the freezes that are not over, as last read
	readAt time.Time
	noted  map[string]time.Time
}

// NewService makes the service.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	return &Service{pool: pool, ev: ev, log: log, Now: time.Now, noted: map[string]time.Time{}}
}

func (s *Service) on() bool { return s != nil && (s.On == nil || s.On()) }

// Gate is what one kind of automatic change asks before it starts. The zero
// Gate holds nothing back, so a service works the same without the plugin.
type Gate struct {
	s    *Service
	what string
}

// Gate gives the gate for one kind of automatic change.
func (s *Service) Gate(what string) Gate { return Gate{s: s, what: what} }

// Wire gives each service its gate: gates maps a kind to the field of the
// service that starts that kind of change. Every kind needs one, because a
// kind the page promises to hold back but that nothing asks is a promise the
// freeze does not keep.
func (s *Service) Wire(gates map[string]*Gate) error {
	for _, k := range Kinds {
		g := gates[k.What]
		if g == nil {
			return fmt.Errorf("change freeze: nothing asks about %q", k.What)
		}
		*g = s.Gate(k.What)
	}
	for what := range gates {
		if !known(what) {
			return fmt.Errorf("change freeze: unknown kind %q", what)
		}
	}
	return nil
}

// Hold says whether the change on target has to wait: the reason while a
// freeze holds this kind back, "" when it may go ahead. It writes down that
// the change waited, so the page shows it afterwards. Call it at the point
// where the change would otherwise start.
func (g Gate) Hold(ctx context.Context, target string) string {
	f := g.active(ctx)
	if f == nil {
		return ""
	}
	g.s.note(ctx, f.ID, g.what, target)
	return f.Text()
}

// Reason is Hold without writing anything down: for a page that shows why
// something waits.
func (g Gate) Reason(ctx context.Context) string {
	if f := g.active(ctx); f != nil {
		return f.Text()
	}
	return ""
}

// active gives the freeze that holds this kind back now. Two freezes can be
// on at once; the kind waits as long as one of them does not let it through.
func (g Gate) active(ctx context.Context) *Freeze {
	return g.s.longest(ctx, func(f Freeze) bool { return !slices.Contains(f.Allow, g.what) })
}

const columns = `f.id, f.starts_at, f.ends_at, f.reason, f.allow, coalesce(c.username, ''), f.created_at, f.ended_at, coalesce(e.username, '')`

const from = ` FROM change_freezes f LEFT JOIN users c ON c.id = f.created_by LEFT JOIN users e ON e.id = f.ended_by`

// open selects the freezes that are not over at $1.
const open = ` WHERE f.ends_at > $1 AND (f.ended_at IS NULL OR f.ended_at > $1)`

func scan(row pgx.Row) (Freeze, error) {
	f := Freeze{Held: []Held{}}
	err := row.Scan(&f.ID, &f.StartsAt, &f.EndsAt, &f.Reason, &f.Allow, &f.CreatedBy, &f.CreatedAt, &f.EndedAt, &f.EndedBy)
	if f.Allow == nil {
		f.Allow = []string{}
	}
	return f, err
}

// load reads the freezes that are not over yet.
func (s *Service) load(ctx context.Context) error {
	now := s.Now()
	rows, err := s.pool.Query(ctx, `SELECT `+columns+from+open+` ORDER BY f.starts_at, f.id`, now)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Freeze, error) { return scan(r) })
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.list, s.readAt = list, now
	// Notes of freezes that are over are of no use any more.
	for key := range s.noted {
		id, _, _ := strings.Cut(key, "\x00")
		if !slices.ContainsFunc(list, func(f Freeze) bool { return f.ID.String() == id }) {
			delete(s.noted, key)
		}
	}
	s.mu.Unlock()
	return nil
}

// Active gives the freeze that is on now, or nil: of several the one that
// lasts longest. With the plugin off there is never one.
func (s *Service) Active(ctx context.Context) *Freeze {
	return s.longest(ctx, func(Freeze) bool { return true })
}

// longest gives, of the freezes that are on now and that keep says count,
// the one that lasts longest.
func (s *Service) longest(ctx context.Context, keep func(Freeze) bool) *Freeze {
	if !s.on() {
		return nil
	}
	now := s.Now()
	s.mu.Lock()
	old := s.readAt.IsZero() || now.Sub(s.readAt) > stale || now.Before(s.readAt)
	s.mu.Unlock()
	if old {
		if err := s.load(ctx); err != nil {
			// Not knowing is no reason to hold everything back, and no
			// reason to let go of a freeze that was on a minute ago
			// either: what is in memory stays.
			s.log.Warn("reading the change freezes failed", "err", err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *Freeze
	for i := range s.list {
		f := s.list[i]
		if f.StateAt(now) != StateActive || !keep(f) {
			continue
		}
		if best == nil || f.Until().After(best.Until()) {
			best = &f
		}
	}
	return best
}

// note writes down that the freeze held a change back, at most once every
// noteEvery for the same change.
func (s *Service) note(ctx context.Context, id uuid.UUID, what, target string) {
	now := s.Now()
	key := id.String() + "\x00" + what + "\x00" + target
	s.mu.Lock()
	last, seen := s.noted[key]
	if seen && now.Sub(last) < noteEvery && !now.Before(last) {
		s.mu.Unlock()
		return
	}
	s.noted[key] = now
	s.mu.Unlock()
	// The change that waits may be the last thing its round does before
	// its context ends; the note still has to land.
	nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(nctx, `INSERT INTO change_freeze_held (freeze_id, what, target, first_at, last_at) VALUES ($1, $2, $3, $4, $4)
		ON CONFLICT (freeze_id, what, target) DO UPDATE SET last_at = excluded.last_at`, id, what, target, now); err != nil {
		s.log.Warn("noting a held change failed", "what", what, "target", target, "err", err)
		s.mu.Lock()
		delete(s.noted, key)
		s.mu.Unlock()
	}
}

func userID(actor events.Actor) *uuid.UUID {
	if actor.Type != store.ActorTypeUser {
		return nil
	}
	if id, err := uuid.Parse(actor.ID); err == nil {
		return &id
	}
	return nil
}

// Plan makes a new freeze.
func (s *Service) Plan(ctx context.Context, actor events.Actor, in Input) (Freeze, error) {
	now := s.Now()
	start := now
	if in.StartsAt != nil && in.StartsAt.After(now) {
		start = *in.StartsAt
	}
	reason := strings.TrimSpace(in.Reason)
	allow := in.Allow
	if allow == nil {
		allow = DefaultAllow()
	}
	// Each kind once, in a fixed order; an empty list is not NULL.
	allow = append([]string{}, slices.Compact(slices.Sorted(slices.Values(allow)))...)
	switch {
	case in.EndsAt.IsZero():
		return Freeze{}, &FieldError{"kies tot wanneer de wijzigingsstop duurt"}
	case !in.EndsAt.After(now):
		return Freeze{}, &FieldError{"het einde van de wijzigingsstop ligt in het verleden"}
	case !in.EndsAt.After(start):
		return Freeze{}, &FieldError{"het einde van de wijzigingsstop ligt voor het begin"}
	case in.EndsAt.Sub(start) > MaxDays*24*time.Hour:
		return Freeze{}, &FieldError{fmt.Sprintf("een wijzigingsstop duurt hoogstens %d dagen", MaxDays)}
	case len([]rune(reason)) > MaxReason:
		return Freeze{}, &FieldError{fmt.Sprintf("de reden is hoogstens %d tekens", MaxReason)}
	}
	for _, a := range allow {
		if !known(a) {
			return Freeze{}, &FieldError{fmt.Sprintf("onbekende soort wijziging: %s", a)}
		}
	}
	if len(allow) == len(Kinds) {
		return Freeze{}, &FieldError{"een wijzigingsstop die alles doorlaat, houdt niets tegen"}
	}
	var id uuid.UUID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// A freeze that starts now needs no second line for its start.
		if err := tx.QueryRow(ctx, `INSERT INTO change_freezes (starts_at, ends_at, reason, allow, created_by, created_at, start_logged)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, start, in.EndsAt, reason, allow, userID(actor), now, !start.After(now)).Scan(&id); err != nil {
			return err
		}
		return s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "change_freeze", SubjectID: id.String(), Action: "change_freeze.planned",
			Payload: map[string]any{"starts_at": start, "ends_at": in.EndsAt, "reason": reason, "allow": allow, "now": !start.After(now)}})
	})
	if err != nil {
		return Freeze{}, err
	}
	if err := s.load(ctx); err != nil {
		return Freeze{}, err
	}
	return s.Get(ctx, id)
}

// End ends a freeze that is on, or withdraws one that has not started.
func (s *Service) End(ctx context.Context, actor events.Actor, id uuid.UUID) (Freeze, error) {
	now := s.Now()
	var f Freeze
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if f, err = scan(tx.QueryRow(ctx, `SELECT `+columns+from+` WHERE f.id = $1 FOR UPDATE OF f`, id)); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		state := f.StateAt(now)
		if state != StateActive && state != StatePlanned {
			return ErrOver
		}
		var held int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM change_freeze_held WHERE freeze_id = $1`, id).Scan(&held); err != nil {
			return err
		}
		// A freeze that someone ends needs no line for running out, and one
		// that never started none for its start.
		if _, err := tx.Exec(ctx, `UPDATE change_freezes SET ended_at = $2, ended_by = $3, end_logged = true, start_logged = true WHERE id = $1`,
			id, now, userID(actor)); err != nil {
			return err
		}
		p := map[string]any{"starts_at": f.StartsAt, "ends_at": f.EndsAt, "reason": f.Reason, "held": held}
		if state == StatePlanned {
			return s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "change_freeze", SubjectID: id.String(), Action: "change_freeze.withdrawn", Payload: p})
		}
		return s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "change_freeze", SubjectID: id.String(), Action: "change_freeze.ended", Payload: p})
	})
	if err != nil {
		return Freeze{}, err
	}
	if err := s.load(ctx); err != nil {
		return Freeze{}, err
	}
	return s.Get(ctx, id)
}

// Get gives one freeze with what it held back.
func (s *Service) Get(ctx context.Context, id uuid.UUID) (Freeze, error) {
	f, err := scan(s.pool.QueryRow(ctx, `SELECT `+columns+from+` WHERE f.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Freeze{}, ErrNotFound
	}
	if err != nil {
		return Freeze{}, err
	}
	f.State = f.StateAt(s.Now())
	held, err := s.held(ctx, []uuid.UUID{id})
	if err != nil {
		return Freeze{}, err
	}
	if h := held[id]; h != nil {
		f.Held = h
	}
	return f, nil
}

func (s *Service) held(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]Held, error) {
	out := map[uuid.UUID][]Held{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT freeze_id, what, target, first_at, last_at FROM change_freeze_held
		WHERE freeze_id = ANY($1) ORDER BY first_at, what, target`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var h Held
		if err := rows.Scan(&id, &h.What, &h.Target, &h.FirstAt, &h.LastAt); err != nil {
			return nil, err
		}
		h.Label = Label(h.What)
		out[id] = append(out[id], h)
	}
	return out, rows.Err()
}

// Overview gives the freeze that is on, the planned ones and the last ones
// that are over.
func (s *Service) Overview(ctx context.Context) (Overview, error) {
	now := s.Now()
	ov := Overview{Now: now, Planned: []Freeze{}, Past: []Freeze{}, Kinds: Kinds, MaxDays: MaxDays}
	rows, err := s.pool.Query(ctx, `(SELECT `+columns+from+open+` ORDER BY f.starts_at, f.id)
		UNION ALL
		(SELECT `+columns+from+` WHERE NOT (f.ends_at > $1 AND (f.ended_at IS NULL OR f.ended_at > $1))
		 ORDER BY coalesce(f.ended_at, f.ends_at) DESC LIMIT $2)`, now, pastShown)
	if err != nil {
		return ov, err
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Freeze, error) { return scan(r) })
	if err != nil {
		return ov, err
	}
	ids := make([]uuid.UUID, 0, len(all))
	for _, f := range all {
		ids = append(ids, f.ID)
	}
	held, err := s.held(ctx, ids)
	if err != nil {
		return ov, err
	}
	for _, f := range all {
		f.State = f.StateAt(now)
		if h := held[f.ID]; h != nil {
			f.Held = h
		}
		switch f.State {
		case StateActive:
			// Of two freezes that are on at once the page shows the one
			// that lasts longest as the active one; the other follows it.
			switch {
			case ov.Active == nil:
				g := f
				ov.Active = &g
			case f.Until().After(ov.Active.Until()):
				ov.Planned = append([]Freeze{*ov.Active}, ov.Planned...)
				g := f
				ov.Active = &g
			default:
				ov.Planned = append(ov.Planned, f)
			}
		case StatePlanned:
			ov.Planned = append(ov.Planned, f)
		default:
			ov.Past = append(ov.Past, f)
		}
	}
	return ov, nil
}

// Loop reads the freezes every half minute and writes the line in the log
// when one starts and when one runs out.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(refresh)
	defer t.Stop()
	for {
		if s.on() {
			if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("change freeze round failed", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick is one round of Loop.
func (s *Service) Tick(ctx context.Context) error {
	now := s.Now()
	type line struct {
		id       uuid.UUID
		from, to time.Time
		reason   string
		held     int
	}
	// The row is the claim: with two servers each line is written once. The
	// claim and the line go in one transaction, so a line is never lost.
	log := func(claim, action string) error {
		return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, claim, now)
			if err != nil {
				return err
			}
			lines, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (line, error) {
				var l line
				return l, r.Scan(&l.id, &l.from, &l.to, &l.reason, &l.held)
			})
			if err != nil {
				return err
			}
			for _, l := range lines {
				p := map[string]any{"starts_at": l.from, "ends_at": l.to, "reason": l.reason}
				if action == "change_freeze.finished" {
					p["held"] = l.held
				}
				if err := s.ev.Write(ctx, store.New(tx), events.Event{Actor: events.System(), SubjectType: "change_freeze", SubjectID: l.id.String(), Action: action, Payload: p}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err := log(`UPDATE change_freezes SET start_logged = true
		WHERE NOT start_logged AND starts_at <= $1 AND ended_at IS NULL RETURNING id, starts_at, ends_at, reason, 0`, "change_freeze.started"); err != nil {
		return err
	}
	if err := log(`UPDATE change_freezes f SET end_logged = true
		WHERE NOT end_logged AND ends_at <= $1 AND ended_at IS NULL
		RETURNING id, starts_at, ends_at, reason, (SELECT count(*)::int FROM change_freeze_held h WHERE h.freeze_id = f.id)`, "change_freeze.finished"); err != nil {
		return err
	}
	return s.load(ctx)
}

package drp

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// The plan assumes a duration for work nobody can time beforehand: waiting
// for Proxmox HA, repairing a host, getting new hardware. It proposes a
// number for each kind of such work. That number is the plan's guess, not
// the site's: how long new hardware takes depends on who orders it where.
// So an administrator replaces it with what holds for them, and every
// scenario counts with that from then on.

// The keys of the assumptions.
const (
	// AssumeHA: Proxmox HA notices the host is gone, fences it and the
	// guest boots.
	AssumeHA = "ha"
	// AssumeMove: a guest with shared disks is started on another host.
	AssumeMove = "move"
	// AssumeRepair: a host is repaired or replaced when no other host can
	// take its guests.
	AssumeRepair   = "repair"
	AssumeNetwork  = "network"
	AssumeBridge   = "bridge"
	AssumeBoot     = "boot"
	AssumeStop     = "stop"
	AssumeIsolate  = "isolate"
	AssumeInstall  = "install"
	AssumeHardware = "hardware"
	AssumeOffsite  = "offsite"
	AssumeSelf     = "self"
)

// MaxAssumedMinutes is the longest an assumed step may take: a year.
const MaxAssumedMinutes = 365 * 24 * 60

// Assumption is the assumed duration of one kind of work.
type Assumption struct {
	Key string `json:"key"`
	// Label says which work it is.
	Label string `json:"label"`
	// Minutes is what the plan counts with and DefaultMinutes what it
	// proposes. Changed says that an administrator chose Minutes.
	Minutes        int  `json:"minutes"`
	DefaultMinutes int  `json:"default_minutes"`
	Changed        bool `json:"changed"`
}

// proposed lists the assumptions with what the plan proposes, in the order
// of the scenarios that use them.
var proposed = []Assumption{
	{Key: AssumeHA, Label: "Proxmox HA merkt de uitval en herstart zijn gasten", DefaultMinutes: 5},
	{Key: AssumeMove, Label: "Een gast met schijven op gedeelde opslag op een andere host starten", DefaultMinutes: 10},
	{Key: AssumeRepair, Label: "Een host herstellen of vervangen als geen andere host zijn gasten kan overnemen", DefaultMinutes: 240},
	{Key: AssumeStop, Label: "Een app stilleggen waarvan de data beschadigd is", DefaultMinutes: 5},
	{Key: AssumeNetwork, Label: "Het netwerk herstellen", DefaultMinutes: 60},
	{Key: AssumeBridge, Label: "Een bridge op een host herstellen", DefaultMinutes: 30},
	{Key: AssumeBoot, Label: "De hosts en de opslag starten na een stroompanne", DefaultMinutes: 15},
	{Key: AssumeIsolate, Label: "Alles loskoppelen na ransomware", DefaultMinutes: 15},
	{Key: AssumeHardware, Label: "Voor nieuwe hardware zorgen", DefaultMinutes: 4320},
	{Key: AssumeInstall, Label: "De hosts installeren", DefaultMinutes: 120},
	{Key: AssumeOffsite, Label: "De kopie buitenshuis van de back-ups koppelen", DefaultMinutes: 30},
	{Key: AssumeSelf, Label: "ClusterForge opnieuw installeren en de dump van zijn database terugzetten", DefaultMinutes: 60},
}

// Assumptions holds the durations an administrator chose, in minutes by
// key. A key it does not hold takes what the plan proposes, so nil is the
// plan's own table.
type Assumptions map[string]int

// minutes is what the plan counts with for a kind of work.
func (a Assumptions) minutes(key string) int {
	if m := a[key]; m > 0 {
		return m
	}
	for _, p := range proposed {
		if p.Key == key {
			return p.DefaultMinutes
		}
	}
	return 0
}

// List gives every assumption with what the plan counts with.
func (a Assumptions) List() []Assumption {
	out := slices.Clone(proposed)
	for i := range out {
		out[i].Minutes = a.minutes(out[i].Key)
		_, out[i].Changed = a[out[i].Key]
	}
	return out
}

// AssumptionsView is what the page shows of the assumptions.
type AssumptionsView struct {
	Assumptions []Assumption `json:"assumptions"`
	MaxMinutes  int          `json:"max_minutes"`
}

// ErrNoAssumption: the plan assumes nothing under that key.
var ErrNoAssumption = errors.New("deze aanname bestaat niet")

// readAssumptions reads what was chosen. A row of a key the plan no longer
// knows, or equal to what the plan proposes, is no choice.
func readAssumptions(ctx context.Context, q querier) (Assumptions, error) {
	rows, err := q.Query(ctx, `SELECT key, minutes FROM drp_assumptions`)
	if err != nil {
		return nil, err
	}
	a := Assumptions{}
	var key string
	var minutes int
	if _, err := pgx.ForEachRow(rows, []any{&key, &minutes}, func() error {
		if i := slices.IndexFunc(proposed, func(p Assumption) bool { return p.Key == key }); i >= 0 && minutes != proposed[i].DefaultMinutes {
			a[key] = minutes
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return a, nil
}

// Assumptions gives the durations the plan counts with for work nobody can
// time.
func (s *Service) Assumptions(ctx context.Context) (AssumptionsView, error) {
	a, err := readAssumptions(ctx, s.pool)
	if err != nil {
		return AssumptionsView{}, err
	}
	return AssumptionsView{Assumptions: a.List(), MaxMinutes: MaxAssumedMinutes}, nil
}

// SetAssumption keeps the duration an administrator chose for a kind of
// work. The number the plan proposes is not kept: the assumption then
// follows the plan again. It changes nothing outside the plan.
func (s *Service) SetAssumption(ctx context.Context, actor events.Actor, key string, minutes int) (AssumptionsView, error) {
	i := slices.IndexFunc(proposed, func(p Assumption) bool { return p.Key == key })
	if i < 0 {
		return AssumptionsView{}, ErrNoAssumption
	}
	if minutes < 1 || minutes > MaxAssumedMinutes {
		return AssumptionsView{}, &FieldError{"een aanname is minstens 1 minuut en hoogstens 365 dagen"}
	}
	var out AssumptionsView
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := writing(ctx, tx); err != nil {
			return err
		}
		a, err := readAssumptions(ctx, tx)
		if err != nil {
			return err
		}
		if before := a.minutes(key); before != minutes {
			if minutes == proposed[i].DefaultMinutes {
				_, err = tx.Exec(ctx, `DELETE FROM drp_assumptions WHERE key = $1`, key)
				delete(a, key)
			} else {
				_, err = tx.Exec(ctx, `INSERT INTO drp_assumptions (key, minutes, updated_by) VALUES ($1, $2, $3)
					ON CONFLICT (key) DO UPDATE SET minutes = EXCLUDED.minutes, updated_by = EXCLUDED.updated_by, updated_at = now()`,
					key, minutes, userID(actor))
				a[key] = minutes
			}
			if err != nil {
				return err
			}
			if err := s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "drp", SubjectID: "assumptions",
				Action: "drp.assumption_updated", Payload: map[string]any{"key": key, "label": proposed[i].Label,
					"minutes": minutes, "previous": before, "proposed": minutes == proposed[i].DefaultMinutes}}); err != nil {
				return err
			}
		}
		out = AssumptionsView{Assumptions: a.List(), MaxMinutes: MaxAssumedMinutes}
		return nil
	})
	return out, err
}

// ResetAssumption sets an assumption back to what the plan proposes.
func (s *Service) ResetAssumption(ctx context.Context, actor events.Actor, key string) (AssumptionsView, error) {
	i := slices.IndexFunc(proposed, func(p Assumption) bool { return p.Key == key })
	if i < 0 {
		return AssumptionsView{}, ErrNoAssumption
	}
	return s.SetAssumption(ctx, actor, key, proposed[i].DefaultMinutes)
}

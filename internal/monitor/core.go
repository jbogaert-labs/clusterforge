package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// One list of problems (plugin kernproblemen). ClusterForge itself
// alerts about a service that is down, split-brain, a disk fault, a VIP
// that cannot be reached and more. Those alerts had their own path and
// their own list, apart from the problems of the monitoring. With the
// plugin on, the engine follows them and keeps a problem for each in the
// list of the monitoring (external.go), on the host or the cluster it is
// about.
//
// ClusterForge keeps sending the alert itself, and the message that it is
// over: nothing about that path changes, so no alert can get lost. What the
// problem adds is the list, the acknowledgement, the SLA of a service, and
// the later steps of the alert actions: an escalation after some minutes,
// a reminder every half hour until someone acknowledges it.

// SourceCore marks the problems behind the alerts of ClusterForge itself.
const SourceCore = "core"

// CorePlugin is the plugin that puts those problems in the list.
const CorePlugin = "kernproblemen"

// coreStateKey is the row of mon_settings that says where the plugin is.
const coreStateKey = "core_problems"

// Prefixes of the key of a core problem, by where it comes from.
const (
	// coreEvent: an event opened it, and another one will end it.
	coreEvent = "event:"
	// coreAlarm: an event opened it, and nothing will say that it is over.
	coreAlarm = "alarm:"
	// coreDown: it is in the list of what is down now.
	coreDown = "down:"
)

// alertKey gives the key that the alerts of ClusterForge itself use for the
// problem behind an external problem, or "" for another source.
func alertKey(source, key string) string {
	if source != SourceCore {
		return ""
	}
	for _, p := range []string{coreEvent, coreAlarm, coreDown} {
		if k, ok := strings.CutPrefix(key, p); ok {
			return k
		}
	}
	return ""
}

// joinAlert puts that key in the event of a reminder, an acknowledgement
// or the end of an external problem. The notifications then file the
// message under the first alert of its source: one problem with one
// number, and the message that it is over closes it for both.
func joinAlert(payload map[string]any, source, key string) {
	if k := alertKey(source, key); k != "" {
		payload["alert_key"] = k
	}
}

// CoreAlert is one alert of ClusterForge itself about a problem with a
// fixed key.
type CoreAlert struct {
	Key string
	// Resolve: this alert says that the problem of Key is over.
	Resolve bool
	// NoEnd: an alarm. ClusterForge says that something happened and
	// never that it is over.
	NoEnd bool
	// Name and Detail are the title and the text of the alert.
	Name, Detail string
	// Severity is that of the monitoring, 1 (information) to 5 (disaster).
	Severity int
	// Node or Cluster is what the alert is about, when it knows.
	Node, Cluster *uuid.UUID
	// Quiet is why ClusterForge sent no alert for it (muted, a rule that is
	// off); empty when it did. On an alert that says the problem is over,
	// it is why ClusterForge does not send that message.
	Quiet string
}

// CoreSource gives the alerts of ClusterForge itself.
type CoreSource interface {
	// Since gives the alerts of the events after cursor, oldest first, and
	// the cursor for the next round. With cursor 0 it gives no alerts, only
	// where to start: the history is not replayed.
	Since(ctx context.Context, cursor int64) ([]CoreAlert, int64, error)
	// Down gives everything that is down now. Those problems have no
	// events: one is over when it is no longer in the list. told says
	// whether ClusterForge then sends a message that it works again.
	Down(ctx context.Context) (list []CoreAlert, told bool, err error)
}

// coreHook is the source and whether the plugin is on.
type coreHook struct {
	mu  sync.Mutex
	src CoreSource
	on  func() bool
	// live: a round followed the source since the engine started; checked:
	// the engine looked once whether problems were left from before.
	live, checked bool
}

// SetCore sets where the alerts of ClusterForge itself come from; on says
// whether the plugin is on.
func (s *Service) SetCore(src CoreSource, on func() bool) {
	s.core.mu.Lock()
	defer s.core.mu.Unlock()
	s.core.src, s.core.on = src, on
}

// coreState is where the plugin is: the last event it saw and what was
// down in its last round.
type coreState struct {
	Cursor int64    `json:"cursor"`
	Down   []string `json:"down"`
}

func (s *Service) coreState(ctx context.Context) (coreState, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1`, coreStateKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return coreState{}, nil
	}
	if err != nil {
		return coreState{}, err
	}
	var st coreState
	unjs(raw, &st)
	return st, nil
}

func (s *Service) saveCoreState(ctx context.Context, st coreState) error {
	if st.Down == nil {
		st.Down = []string{}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, coreStateKey, js(st))
	return err
}

// CoreRound brings the problems of ClusterForge itself up to date. It runs
// in the engine, so on one server at a time.
func (s *Service) CoreRound(ctx context.Context, now time.Time) error {
	s.core.mu.Lock()
	src, on := s.core.src, s.core.on
	s.core.mu.Unlock()
	if src == nil || on == nil || !on() {
		return s.coreOff(ctx)
	}
	st, err := s.coreState(ctx)
	if err != nil {
		return err
	}
	alerts, next, err := src.Since(ctx, st.Cursor)
	if err != nil {
		return err
	}
	for _, a := range alerts {
		if a.Key == "" {
			continue
		}
		if a.Resolve {
			// The key says nothing about how it was opened.
			for _, p := range []string{coreEvent, coreAlarm} {
				if _, err := s.ResolveExternal(ctx, SourceCore, p+a.Key, "ClusterForge meldt dat het voorbij is", "", a.Quiet != ""); err != nil {
					return err
				}
			}
			continue
		}
		prefix := coreEvent
		if a.NoEnd {
			prefix = coreAlarm
		}
		if err := s.openCore(ctx, prefix, a); err != nil {
			return err
		}
	}
	// The events are done: a later failure must not bring them back, or a
	// problem that is over would open and close once more.
	if next != st.Cursor {
		st.Cursor = next
		if err := s.saveCoreState(ctx, st); err != nil {
			return err
		}
	}
	s.core.mu.Lock()
	s.core.live, s.core.checked = true, true
	s.core.mu.Unlock()

	open, err := s.ExternalProblems(ctx, SourceCore)
	if err != nil {
		return err
	}
	// What is down now. A source that fails says nothing: what it reported
	// stays open.
	if down, told, err := src.Down(ctx); err != nil {
		s.log.Warn("monitoring: reading what is down failed", "err", err)
	} else {
		keys := make([]string, 0, len(down))
		for _, a := range down {
			if a.Key == "" || slices.Contains(keys, a.Key) {
				continue
			}
			keys = append(keys, a.Key)
			// It went down, or what ClusterForge says about it changed:
			// other words, or an administrator who muted it for a while.
			// Muted, it is only listed; when the mute ends and it is still
			// down, the reminders go on.
			changed := !slices.Contains(st.Down, a.Key)
			if i := slices.IndexFunc(open, func(p ExternalOpen) bool { return p.Key == coreDown+a.Key }); i >= 0 {
				changed = !open[i].Same(a.external(coreDown))
			}
			if changed {
				if err := s.openCore(ctx, coreDown, a); err != nil {
					return err
				}
			}
		}
		for _, p := range open {
			if k, ok := strings.CutPrefix(p.Key, coreDown); ok && !slices.Contains(keys, k) {
				if _, err := s.ResolveExternal(ctx, SourceCore, p.Key, "ClusterForge meldt dat het weer werkt", "", !told); err != nil {
					return err
				}
			}
		}
		slices.Sort(keys)
		if !slices.Equal(keys, st.Down) {
			st.Down = keys
			if err := s.saveCoreState(ctx, st); err != nil {
				return err
			}
		}
	}
	// Planned maintenance covers these problems like any other.
	if err := s.externalContext(ctx, SourceCore, now); err != nil {
		return err
	}
	// A problem that did not change for a long time closes by itself, like
	// any problem of the monitoring: an alarm that nothing ends, and one
	// whose end never came (ClusterForge was down when it was over).
	set, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if set.AutocloseDays > 0 {
		limit := time.Duration(set.AutocloseDays) * 24 * time.Hour
		for _, p := range open {
			if now.Sub(p.Changed) > limit {
				why := fmt.Sprintf("vanzelf gesloten na %d dagen zonder nieuwe melding", set.AutocloseDays)
				if _, err := s.ResolveExternal(ctx, SourceCore, p.Key, why, why, true); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// external gives the problem of a core alert; prefix says where it comes
// from.
func (a CoreAlert) external(prefix string) External {
	return External{Source: SourceCore, Key: prefix + a.Key, Name: a.Name, Detail: a.Detail,
		Severity: a.Severity, Node: a.Node, Cluster: a.Cluster, NoEnd: a.NoEnd, Quiet: a.Quiet}
}

func (s *Service) openCore(ctx context.Context, prefix string, a CoreAlert) error {
	_, _, err := s.OpenExternal(ctx, a.external(prefix))
	return err
}

// coreOff ends the problems of ClusterForge itself when the plugin is off:
// nothing follows them any more, so they would stay open for ever. It
// forgets where the plugin was, so turning it on again starts from then.
func (s *Service) coreOff(ctx context.Context) error {
	s.core.mu.Lock()
	look := s.core.live || !s.core.checked
	s.core.mu.Unlock()
	if !look {
		return nil
	}
	open, err := s.ExternalProblems(ctx, SourceCore)
	if err != nil {
		return err
	}
	// Without a message: the problems are not over, the list only stops
	// following them.
	const why = "de plugin Eén probleemlijst staat uit"
	for _, p := range open {
		if _, err := s.ResolveExternal(ctx, SourceCore, p.Key, why, why, false); err != nil {
			return err
		}
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_settings WHERE key = $1`, coreStateKey); err != nil {
		return err
	}
	s.core.mu.Lock()
	s.core.live, s.core.checked = false, true
	s.core.mu.Unlock()
	return nil
}

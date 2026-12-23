// Package kernproblemen is the plugin kernproblemen: the alerts of
// ClusterForge itself (a service or a cluster that is down, split-brain, a
// systemd service that failed for an hour, a disk fault, a VIP that does
// not answer from outside) as problems in the list of the monitoring.
//
// The notifications know which events open and end a problem and what the
// alert of each says (notify.ProblemsSince, notify.DownNow). The engine of
// the monitoring follows a source of such alerts and keeps a problem for
// each (monitor.CoreSource). This package sits between the two: it gives
// every alert its severity from the fixed priority table and says whether
// ClusterForge sent it.
package kernproblemen

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/meldcentrum"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// Plugin is the key in the catalog of the plugins.
const Plugin = monitor.CorePlugin

// Alerts are the notifications of ClusterForge.
type Alerts interface {
	ProblemsSince(ctx context.Context, cursor int64) ([]notify.ProblemAlert, int64, error)
	DownNow(ctx context.Context) ([]notify.ProblemAlert, bool, error)
}

// Source gives the alerts of ClusterForge itself to the monitoring.
type Source struct {
	Alerts Alerts
	// Central says whether the plugin centrale-meldingen is on. It then
	// sets the level of every alert from the priority table, and only the
	// highest priority is critical.
	Central func() bool
}

// Since implements monitor.CoreSource.
func (s Source) Since(ctx context.Context, cursor int64) ([]monitor.CoreAlert, int64, error) {
	list, next, err := s.Alerts.ProblemsSince(ctx, cursor)
	if err != nil {
		return nil, cursor, err
	}
	return s.alerts(list), next, nil
}

// Down implements monitor.CoreSource.
func (s Source) Down(ctx context.Context) ([]monitor.CoreAlert, bool, error) {
	list, told, err := s.Alerts.DownNow(ctx)
	if err != nil {
		return nil, false, err
	}
	return s.alerts(list), told, nil
}

func (s Source) alerts(list []notify.ProblemAlert) []monitor.CoreAlert {
	out := make([]monitor.CoreAlert, 0, len(list))
	for _, a := range list {
		if c, ok := s.alert(a); ok {
			out = append(out, c)
		}
	}
	return out
}

// own are the keys of problems that have a list of their own: those of the
// monitoring itself and of Zabbix.
var own = []string{"monitor:", "monitorgroup:", "zabbix:"}

func (s Source) alert(a notify.ProblemAlert) (monitor.CoreAlert, bool) {
	if a.Key == "" {
		return monitor.CoreAlert{}, false
	}
	for _, p := range own {
		if strings.HasPrefix(a.Key, p) {
			return monitor.CoreAlert{}, false
		}
	}
	c := monitor.CoreAlert{Key: a.Key, Resolve: a.Resolve, NoEnd: !a.Resolvable, Name: a.Title, Detail: a.Body,
		Node: id(a.Node), Cluster: id(a.Cluster)}
	// The priorities 1-5 of the fixed table are the severities of the
	// monitoring: 5 disaster, 4 high, 3 average, 2 warning, 1 information.
	// The message that a problem is over has none.
	prio := meldcentrum.Priority(a.Message)
	if !a.Resolve {
		c.Severity = prio
	}
	// Quiet: ClusterForge does not send this one, so for a message that
	// the problem is over, the monitoring tells whoever it reminded.
	c.Quiet = a.Off
	if c.Quiet == "" && a.Muted {
		// A mute holds back everything but a critical alert.
		level := a.Level
		if s.Central != nil && s.Central() {
			level = meldcentrum.LevelOf(prio)
		}
		if level != "critical" {
			c.Quiet = notify.OffMuted
		}
	}
	return c, true
}

func id(v string) *uuid.UUID {
	u, err := uuid.Parse(v)
	if err != nil {
		return nil
	}
	return &u
}

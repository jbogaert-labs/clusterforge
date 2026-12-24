package notify

import (
	"context"
	"slices"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/events"
)

// The problems behind the alerts of ClusterForge itself, for the plugin
// kernproblemen of the monitoring: which events open or end a problem,
// what the alert of each says, and whether it goes out with the rules as
// they are set. Nothing here sends anything.

// ProblemActions are the events that open or end a problem with a fixed
// key (ProblemKey). The problems of the monitoring plugin and of Zabbix are
// not among them: those have their own lists. ProblemsSince also follows
// the ends of silentEnds.
var ProblemActions = []string{
	"incident.opened", "incident.escalated", "incident.resolved",
	"node.ufw_repair_failed", "node.ufw_repaired",
	"node.service_failed_long", "node.service_failed_recovered",
	"cluster.database_replica_alarm", "cluster.database_replica_reinit_failed", "cluster.database_replica_healed",
	"cluster.database_start_alarm", "cluster.database_start_fixed",
	"seaweed.fsck_lost", "seaweed.fsck_lost_resolved",
	"seaweed.fsck_partial", "seaweed.fsck_partial_resolved",
	"ntfy.auth_drift", "ntfy.auth_ok",
	"vipreach.unreachable", "vipreach.reachable", "vipreach.garp_fixed",
	"seaweed.mount_404_storm", "seaweed.mount_404_ok",
	"cluster.database_stuck_alarm", "cluster.database_orphan_alarm", "cluster.database_conns_alarm",
	"zfs.arc_prune_alarm", "node.service_crashloop", "vip.flapping", "disk.smart_failed", "disk.wear_high",
	"clusterforge.server_behind", "clusterforge.standby_not_ready", "crowdsec.parser_silent", "configbackup.failed", "security.tool_timeout",
	"seaweed.fsck_failed", "seaweed.mount_restarted",
}

// silentEnds are the events that say a problem is over while ClusterForge
// has no alert for them: the end is in the logbook only. Each names an
// event that opens the problem; the end carries the same node, cluster and
// payload, so it has the key of that event. Without them such a problem
// would stay in the list until someone closed it.
var silentEnds = map[string]string{
	"cluster.database_conns_resolved":   "cluster.database_conns_alarm",
	"cluster.database_stuck_resolved":   "cluster.database_stuck_alarm",
	"cluster.database_replica_resolved": "cluster.database_replica_alarm",
	"cluster.database_start_resolved":   "cluster.database_start_alarm",
	"clusterforge.standby_ready":        "clusterforge.standby_not_ready",
	"crowdsec.parser_ok":                "crowdsec.parser_silent",
	"node.service_crashloop_over":       "node.service_crashloop",
	"zfs.arc_prune_resolved":            "zfs.arc_prune_alarm",
}

// endsSilently says whether the problem that action opens has an end in
// silentEnds.
func endsSilently(action string) bool {
	for _, opens := range silentEnds {
		if opens == action {
			return true
		}
	}
	return false
}

// Why an alert about a problem does not go out.
const (
	// OffByRule: a rule of the notifications is off, or the plugin of the
	// alert is.
	OffByRule = "staat uit bij Instellingen → Meldingen"
	// OffMuted: an administrator muted it.
	OffMuted = "gedempt bij de meldingen"
	// OffNoAlert: ClusterForge has no alert for this event.
	OffNoAlert = "alleen in het logboek"
)

// ProblemAlert is the alert about a problem as it reads with every rule
// on.
type ProblemAlert struct {
	Message
	// Off is why the rules as they are set do not send it; empty when they
	// do. That goes for a message that a problem is over as well.
	Off string
	// Muted: its kind, its title or its cluster is muted now. A critical
	// alert goes out all the same.
	Muted bool
}

// ProblemsSince gives the alerts of the problem events after cursor,
// oldest first, and the last event that is settled: the cursor for the
// next call. With cursor 0 it gives only that, so a history is not read
// again.
func (s *Service) ProblemsSince(ctx context.Context, cursor int64) ([]ProblemAlert, int64, error) {
	last, err := events.Settled(ctx, s.pool, cursor)
	if err != nil || cursor == 0 || last <= cursor {
		return nil, last, err
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, cursor, err
	}
	actions := slices.Clone(ProblemActions)
	for end := range silentEnds {
		actions = append(actions, end)
	}
	items, err := s.eventsSince(ctx, cursor, last, actions)
	if err != nil {
		return nil, cursor, err
	}
	// Every rule on: the list shows a problem whether or not it alerts.
	all := st.Rules
	all.Incidents, all.Resolved, all.Lab, all.Failures = IncidentsAll, true, true, true
	sent := s.eventActions(st)
	envs := map[string]string{}
	var out []ProblemAlert
	for i := len(items) - 1; i >= 0; i-- {
		e := items[i]
		if opens, ok := silentEnds[e.Action]; ok {
			// The key is that of the event that opened the problem.
			as := e
			as.Action = opens
			if key, _, _ := ProblemKey(as); key != "" {
				out = append(out, ProblemAlert{Message: Message{Title: e.Summary, At: e.Ts, Level: "info", Event: e.Action,
					Key: key, Resolvable: true, Resolve: true}, Off: OffNoAlert})
			}
			continue
		}
		m, ok := s.message(ctx, all, e, envs)
		if !ok || m.Key == "" {
			continue
		}
		// ClusterForge knows when this one is over, although it does not
		// say so: for the list it is a problem with an end.
		if endsSilently(e.Action) {
			m.Resolvable = true
		}
		// Also for a message that says a problem is over: the list has to
		// know whether ClusterForge tells that itself.
		out = append(out, ProblemAlert{Message: m, Off: s.problemOff(ctx, st, sent, e, envs), Muted: s.mutedNow(st.Rules, m)})
	}
	return out, last, nil
}

// problemOff says why the event of a problem gives no alert with the rules
// as they are set.
func (s *Service) problemOff(ctx context.Context, st Settings, sent []string, e audit.Entry, envs map[string]string) string {
	if !slices.Contains(sent, e.Action) || s.Muted != nil && s.Muted(e.Action) {
		return OffByRule
	}
	if _, ok := s.eventMessage(ctx, st.Rules, e, envs); !ok {
		return OffByRule
	}
	return ""
}

// mutedNow says whether an administrator muted the kind, the title or the
// cluster of m for now.
func (s *Service) mutedNow(r Rules, m Message) bool {
	now := s.Now()
	return r.MutedAt(m.Event, now) || r.MutedAt(msgKey(m), now) || m.Cluster != "" && r.MutedAt(ClusterMuteKey(m.Cluster), now)
}

// DownNow gives what is down now as the alerts "Dienst plat" would read:
// a cluster that does not work, a guest that should run, an Authentik
// outpost that is gone. Each has the key of its storing; it is over when it
// is no longer in the list. told says whether ClusterForge then sends
// "Werkt weer" itself.
func (s *Service) DownNow(ctx context.Context) (out []ProblemAlert, told bool, err error) {
	if s.Down == nil {
		return nil, false, nil
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, false, err
	}
	list, err := s.Down(ctx)
	if err != nil {
		return nil, false, err
	}
	told = st.Rules.ServiceDown && st.Rules.Resolved && len(st.Channels) > 0 &&
		!s.mutedNow(st.Rules, Message{Title: "Werkt weer", Event: "service.up"})
	out = make([]ProblemAlert, 0, len(list))
	for _, d := range list {
		if d.Key == "" {
			continue
		}
		a := ProblemAlert{Message: Message{Title: "Dienst plat: " + d.Title, Body: d.Body, Level: "critical", Event: "service.down",
			At: s.Now(), Cluster: d.Cluster, Node: d.Node, Key: d.Key, Resolvable: true}}
		switch {
		case !st.Rules.ServiceDown, d.Lab && !st.Rules.Lab:
			a.Off = OffByRule
		case d.Muted:
			a.Off = OffMuted
		}
		a.Muted = s.mutedNow(st.Rules, a.Message)
		out = append(out, a)
	}
	return out, told, nil
}

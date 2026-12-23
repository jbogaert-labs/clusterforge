package notify

import (
	"context"

	"github.com/Jonasz1996/clusterforge/internal/audit"
)

// Central is de haak van de plugin centrale-meldingen (8/12): één centraal
// meldingsysteem met een kanaal per app, een vaste probleem-ID met een
// Opgelost-bericht, en de vaste prioriteitentabel. De plugin zelf staat in
// internal/meldcentrum; de meldingen kennen hem alleen via deze interface.
// Zonder haak (of met de plugin uit) werkt alles zoals voorheen.
type Central interface {
	// Prepare geeft elke melding haar kanaal, prioriteit en probleem-ID en
	// houdt herhalingen van een open probleem tegen (die worden geteld).
	// keep gaat naar de kanalen, repeat niet.
	Prepare(ctx context.Context, msgs []Message) (keep, repeat []Message)
	// Sent zegt hoe één aflevering naar één kanaal afliep (vangnet: lukt
	// ntfy niet, dan gaat een zware melding via mail).
	Sent(ctx context.Context, c Channel, m Message, err error)
	// OwnsZabbix: de plugin stuurt de Zabbix-problemen zelf (alleen wat
	// ClusterForge niet ziet); de gewone Zabbix-meldingen vallen dan weg.
	OwnsZabbix() bool
}

// SetCentral zet de haak; on zegt of de plugin aan staat.
func (s *Service) SetCentral(c Central, on func() bool) {
	s.centralMu.Lock()
	defer s.centralMu.Unlock()
	s.central, s.centralOn = c, on
}

// centralHook geeft de haak als de plugin aan staat, anders nil.
func (s *Service) centralHook() Central {
	s.centralMu.Lock()
	c, on := s.central, s.centralOn
	s.centralMu.Unlock()
	if c == nil || (on != nil && !on()) {
		return nil
	}
	return c
}

// Push stuurt meldingen die niet uit het logboek komen (de bronnen van de
// centrale meldingen: Zabbix, ntfy zelf) langs dezelfde weg: stille uren,
// dempen, grens per uur. Zonder kanalen gebeurt er niets.
func (s *Service) Push(ctx context.Context, msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	s.tick.Lock()
	defer s.tick.Unlock()
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if len(st.Channels) == 0 {
		return nil
	}
	sec, err := s.secrets(st)
	if err != nil {
		return err
	}
	s.deliver(ctx, st, sec, msgs)
	return nil
}

// Channels geeft de kanalen zonder geheim, met hun laatste aflevering.
func (s *Service) Channels(ctx context.Context) ([]Channel, map[string]ChannelStatus, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, nil, err
	}
	return st.Channels, st.Status, nil
}

// ChannelURL geeft het (ontsleutelde) adres van een kanaal, voor de
// centrale meldingen: welke ntfy-server en welk topic.
func (s *Service) ChannelURL(ctx context.Context, id string) (string, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return "", err
	}
	sec, err := s.secrets(st)
	if err != nil {
		return "", err
	}
	return sec[id].URL, nil
}

// ProblemKey geeft de vaste sleutel van het probleem achter een event, of
// ClusterForge zelf meldt als het voorbij is, en of dit event het sluit.
// Leeg: de centrale meldingen nemen soort + titel.
func ProblemKey(e audit.Entry) (key string, resolvable, resolve bool) {
	node := ""
	if e.Node != nil {
		node = e.Node.ID
	} else if e.Subject.Type == "node" {
		node = e.Subject.ID
	}
	cluster := ""
	if e.Cluster != nil {
		cluster = e.Cluster.ID
	}
	str := func(k string) string { v, _ := e.Payload[k].(string); return v }
	switch e.Action {
	case "incident.opened", "incident.escalated", "incident.resolved":
		return "incident:" + e.Subject.ID, true, e.Action == "incident.resolved"
	case "zabbix.problem_started", "zabbix.problem_resolved":
		return "zabbix:" + str("eventid"), true, e.Action == "zabbix.problem_resolved"
	case "node.ufw_repair_failed", "node.ufw_repaired":
		return "ufw:" + node, true, e.Action == "node.ufw_repaired"
	case "node.service_failed_long", "node.service_failed_recovered":
		return "unit:" + node + ":" + str("unit"), true, e.Action == "node.service_failed_recovered"
	case "cluster.database_replica_alarm", "cluster.database_replica_reinit_failed", "cluster.database_replica_healed":
		return "replica:" + cluster + ":" + str("hostname"), true, e.Action == "cluster.database_replica_healed"
	case "cluster.database_start_alarm", "cluster.database_start_fixed":
		return "dbstart:" + cluster + ":" + str("hostname"), true, e.Action == "cluster.database_start_fixed"
	case "monitor.problem_escalated":
		// The escalation of a group belongs to the alert of the group.
		if g := str("group"); g != "" {
			return "monitorgroup:" + g, true, false
		}
		// A reminder about a problem that an alert of ClusterForge itself
		// opened (plugin kernproblemen) belongs to that alert.
		if k := str("alert_key"); k != "" {
			return k, true, false
		}
		return "monitor:" + str("problem_id"), true, false
	case "monitor.problem_opened", "monitor.problem_acked", "monitor.problem_resolved":
		// A person who closes the problem by hand ends it too.
		closed, _ := e.Payload["closed"].(bool)
		over := e.Action == "monitor.problem_resolved" || e.Action == "monitor.problem_acked" && closed
		if k := str("alert_key"); k != "" {
			return k, true, over
		}
		return "monitor:" + str("problem_id"), true, over
	case "monitor.problem_grouped", "monitor.group_resolved":
		return "monitorgroup:" + str("group"), true, e.Action == "monitor.group_resolved"
	case "seaweed.fsck_lost", "seaweed.fsck_lost_resolved":
		return "seaweedlost:" + cluster, true, e.Action == "seaweed.fsck_lost_resolved"
	case "seaweed.fsck_partial", "seaweed.fsck_partial_resolved":
		return "seaweedpartial:" + cluster, true, e.Action == "seaweed.fsck_partial_resolved"
	case "ntfy.auth_drift", "ntfy.auth_ok":
		return "ntfyauth:" + cluster, true, e.Action == "ntfy.auth_ok"
	case "vipreach.unreachable", "vipreach.reachable", "vipreach.garp_fixed":
		return "vipreach:" + e.Subject.ID, true, e.Action != "vipreach.unreachable"
	case "seaweed.mount_404_storm", "seaweed.mount_404_ok":
		return "seaweed404:" + node + ":" + str("unit"), true, e.Action == "seaweed.mount_404_ok"
	case "cluster.database_stuck_alarm", "cluster.database_orphan_alarm", "cluster.database_conns_alarm",
		"zfs.arc_prune_alarm", "node.service_crashloop", "vip.flapping", "disk.smart_failed", "disk.wear_high",
		"clusterforge.server_behind", "clusterforge.standby_not_ready", "crowdsec.parser_silent", "configbackup.failed", "security.tool_timeout",
		"seaweed.fsck_failed", "seaweed.mount_restarted":
		// Een alarm zonder eigen "voorbij"-event: één probleem per plek.
		where := node
		if where == "" {
			where = cluster
		}
		if where == "" {
			where = e.Subject.Type + ":" + e.Subject.ID
		}
		extra := str("unit") + str("disk") + str("address") + str("name") + str("source") + str("tool")
		return e.Action + ":" + where + ":" + extra, false, false
	}
	return "", false, false
}

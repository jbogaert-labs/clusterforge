package meldcentrum

import (
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// De vaste prioriteitentabel dezelfde voor alle apps:
//
//	5 dienst plat of dataverlies (ook 's nachts met geluid)
//	4 degraded of back-up mislukt
//	3 waarschuwing
//	2 info (ook Opgelost)
//	1 gelukt of ruis (zoals "back-up gelukt")
const (
	PrioDown     = 5
	PrioDegraded = 4
	PrioWarning  = 3
	PrioInfo     = 2
	PrioNoise    = 1
)

// Level is een rij van de tabel, voor de webinterface en de documentatie.
type Level struct {
	Priority int      `json:"priority"`
	Meaning  string   `json:"meaning"`
	Examples []string `json:"examples"`
}

// Table is de prioriteitentabel met voorbeelden uit ClusterForge.
var Table = []Level{
	{PrioDown, "Dienst plat of dataverlies: ook 's nachts met geluid", []string{"dienst of cluster plat", "systemd-dienst al een uur gefaald", "MariaDB start niet of zit vast", "PostgreSQL-verbindingen op", "SMART-fout", "ntfy zelf plat", "Zabbix: ramp"}},
	{PrioDegraded, "Degraded of back-up mislukt", []string{"replica repliceert niet", "standby kan niet overnemen", "VIP wisselt vaak", "crashlus", "dump of config-back-up mislukt", "bijwerken mislukt", "Zabbix: hoog"}},
	{PrioWarning, "Waarschuwing", []string{"schijf slijt", "login vanaf nieuw adres", "certificaten verlopen binnen een week", "agentupdate mislukt", "Zabbix: gemiddeld"}},
	{PrioInfo, "Info", []string{"Opgelost", "ClusterForge herstelde zelf iets", "dag- en weekoverzicht", "Zabbix: waarschuwing"}},
	{PrioNoise, "Gelukt of ruis", []string{"back-up gelukt", "Zabbix: informatie"}},
}

// eventPriority zijn de soorten met een vaste plek in de tabel; de rest
// volgt het niveau (kritiek 5, waarschuwing 3, info 2).
var eventPriority = map[string]int{
	"service.down":                  PrioDown,
	"node.service_failed_long":      PrioDown,
	"node.ufw_repair_failed":        PrioDown,
	"cluster.database_stuck_alarm":  PrioDown,
	"cluster.database_start_alarm":  PrioDown,
	"cluster.database_orphan_alarm": PrioDown,
	"cluster.database_conns_alarm":  PrioDown,
	"disk.smart_failed":             PrioDown,
	"seaweed.fsck_lost":             PrioDown,
	"seaweed.mount_404_storm":       PrioDegraded,
	"seaweed.mount_restarted":       PrioWarning,
	"seaweed.fsck_partial":          PrioWarning,
	"seaweed.fsck_failed":           PrioWarning,
	"vipreach.unreachable":          PrioDown,

	"auth.break_glass_login":                 PrioDown,
	"zabbix.problem_escalated":               PrioDown,
	EventNtfyDown:                            PrioDown,
	"cluster.database_replica_alarm":         PrioDegraded,
	"cluster.database_replica_reinit_failed": PrioDegraded,
	"clusterforge.server_behind":             PrioDegraded,
	"clusterforge.standby_not_ready":         PrioDegraded,
	"clusterforge.standby_image_failed":      PrioDegraded,
	"zfs.arc_prune_alarm":                    PrioDegraded,
	"vip.flapping":                           PrioDegraded,
	"ntfy.auth_drift":                        PrioDegraded,
	"node.service_crashloop":                 PrioDegraded,
	"backup.db_dump_failed":                  PrioDegraded,
	"configbackup.failed":                    PrioDegraded,
	"clusterforge.update_failed":             PrioDegraded,
	"cluster.heal_failed":                    PrioDegraded,
	"node.heal_failed":                       PrioDegraded,
	"node.software_update_failed":            PrioDegraded,
	"job.failed":                             PrioDegraded,
	"node.disk_alarm":                        PrioDegraded,
	EventNtfyRefused:                         PrioDegraded,
	"disk.wear_high":                         PrioWarning,
	"auth.login_new_ip":                      PrioWarning,
	"auth.login_blocked":                     PrioWarning,
	"crowdsec.parser_silent":                 PrioWarning,
	"security.cve_critical":                  PrioDegraded,
	"security.tool_timeout":                  PrioWarning,
	"gitops.change_failed":                   PrioWarning,
	"firewall.apply_failed":                  PrioWarning,
	"crowdsec.apply_failed":                  PrioWarning,
	"node.agent_upgrade_failed":              PrioWarning,
	"node.upkeep_failed":                     PrioWarning,
	"auto.stopped":                           PrioWarning,
	"clusterforge.move_failed":               PrioWarning,
	"remind":                                 PrioWarning,
	"test":                                   PrioWarning,
	"daily":                                  PrioInfo,
	"weekly":                                 PrioInfo,
	"game_mode.reminder":                     PrioInfo,
	"cluster.database_conns_role_timeout":    PrioInfo,
	"cluster.database_replica_reinit":        PrioInfo,
	"cluster.database_stuck_killed":          PrioInfo,
	"cluster.database_stuck_restarted":       PrioInfo,
	"cluster.database_orphan_stopped":        PrioInfo,
}

// Priority geeft de plek van een melding in de tabel. Een melding die al
// een prioriteit heeft (zoals een Zabbix-probleem), houdt die.
func Priority(m notify.Message) int {
	if m.Resolve {
		return PrioInfo
	}
	if m.Priority >= 1 && m.Priority <= 5 {
		return m.Priority
	}
	switch m.Event {
	case "incident.opened", "incident.escalated":
		switch {
		case m.Level == "critical":
			return PrioDown
		case strings.Contains(m.Title, "(hoog)"):
			return PrioDegraded
		}
		return PrioWarning
	case "zabbix.problem_started":
		if m.Level == "critical" {
			return PrioDown
		}
		return PrioDegraded
	case "certificates":
		// Een verlopen certificaat zit in de lijst: degraded.
		if m.Level == "critical" {
			return PrioDegraded
		}
		return PrioWarning
	}
	if p, ok := eventPriority[m.Event]; ok {
		return p
	}
	switch m.Level {
	case "critical":
		return PrioDown
	case "warning":
		return PrioWarning
	}
	return PrioInfo
}

// LevelOf zet een prioriteit terug om naar het niveau van de andere
// kanalen (Discord, Telegram ...) en van de stille uren: alleen 5 komt
// 's nachts door.
func LevelOf(p int) string {
	switch {
	case p >= PrioDown:
		return "critical"
	case p >= PrioWarning:
		return "warning"
	}
	return "info"
}

// ZabbixPriority zet de ernst van Zabbix (0-5) om naar de tabel.
func ZabbixPriority(sev int) int {
	switch {
	case sev >= 5:
		return PrioDown
	case sev == 4:
		return PrioDegraded
	case sev == 3:
		return PrioWarning
	case sev == 2:
		return PrioInfo
	}
	return PrioNoise
}

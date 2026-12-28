package plugins

import "slices"

// The groups of the list of plugins, in the order the web interface shows
// them. A group is only a way to find a plugin: it changes nothing about
// what the plugin does.
const (
	GroupMonitoring    = "monitoring"
	GroupNotifications = "notifications"
	GroupSecurity      = "security"
	GroupNetwork       = "network"
	GroupPublishing    = "publishing"
	GroupStorage       = "storage"
	GroupPlatform      = "platform"
	GroupAI            = "ai"
	GroupApps          = "apps"
	GroupManagement    = "management"
	GroupOther         = "other"
)

// Groups are the groups in the order of the list.
var Groups = []string{GroupMonitoring, GroupNotifications, GroupSecurity, GroupNetwork, GroupPublishing, GroupStorage,
	GroupPlatform, GroupAI, GroupApps, GroupManagement, GroupOther}

// groupOf names the group of a plugin. A plugin that is not here gets the
// group of the first plugin it requires, and without one the group other: a
// new plugin shows up in the list without a line here.
var groupOf = map[string]string{
	"clusterforge-monitoring": GroupMonitoring,
	"zabbix":                  GroupMonitoring,
	"takenbewaking":           GroupMonitoring,

	"ntfy":         GroupNotifications,
	"meldknoppen":  GroupNotifications,
	"meldcontext":  GroupNotifications,
	"meldoefening": GroupNotifications,

	"kwetsbaarheden": GroupSecurity,
	"crowdsec":       GroupSecurity,
	"soc":            GroupSecurity,

	"opnsense":   GroupNetwork,
	"vip-bereik": GroupNetwork,

	"publicatie": GroupPublishing,

	"truenas":          GroupStorage,
	"pbs":              GroupStorage,
	"zfs":              GroupStorage,
	"seaweed-controle": GroupStorage,
	"configbackup":     GroupStorage,
	"veiligheidskopie": GroupStorage,

	"docker":          GroupPlatform,
	"kubernetes":      GroupPlatform,
	"gitops":          GroupPlatform,
	"opstartvolgorde": GroupPlatform,

	"ai":             GroupAI,
	"assistant":      GroupAI,
	"ollama-toegang": GroupAI,

	"aiverslag": GroupApps,
	"modlab":    GroupApps,
	"lokale-ai": GroupApps,

	"over-updates":    GroupManagement,
	"databasebeheer":  GroupManagement,
	"configbestanden": GroupManagement,
	"wijzigingsstop":  GroupManagement,
}

// GroupOf gives the group of the plugin with key.
func GroupOf(key string) string {
	return groupFor(canonical(key), 0)
}

func groupFor(key string, depth int) string {
	if g, ok := groupOf[key]; ok {
		return g
	}
	// The catalog has no cycles; the depth only guards a mistake in it.
	if p, ok := Find(key); ok && depth < len(Catalog) {
		for _, r := range p.Requires {
			if g := groupFor(r, depth+1); g != GroupOther {
				return g
			}
		}
	}
	return GroupOther
}

// knownGroup says whether g is one of the groups.
func knownGroup(g string) bool { return slices.Contains(Groups, g) }

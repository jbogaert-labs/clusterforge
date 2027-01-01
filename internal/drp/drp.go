// Package drp is the disaster recovery plan (plugin rampenplan): for every
// disaster it says beforehand what is lost, how long recovery takes and what
// to do in which order.
//
// The plan is worked out from what ClusterForge already knows. It does not
// measure anything itself: the dependencies come from package deps, what
// fails from the what-if of package risk, the backups and their restore
// tests from package backups. What this package adds is the plan on top:
// how important every app is, how long it may be down (RTO) and how much
// data may be lost (RPO).
//
// An app is a cluster, or a node without a cluster. The targets of a cluster
// are the ones it already had (clusters.rto_target_minutes and
// rpo_target_hours), so the DR rehearsal of a cluster and the plan compare
// with the same numbers. A node without a cluster keeps its targets here.
//
// The plan only reads. It changes something only where an administrator
// says so, and then only its own settings and the targets of a cluster.
package drp

import (
	"errors"
	"slices"
)

// Plugin is the key of the plugin.
const Plugin = "rampenplan"

// How important an app is.
const (
	// Critical: without it other apps do not work, or recovery itself gets
	// harder.
	Critical = "critical"
	// Important: people notice at once when it is down.
	Important = "important"
	// Deferrable: it can wait until the rest works again.
	Deferrable = "deferrable"
)

// Tier is a level of importance with the targets the plan proposes for it.
type Tier struct {
	Key string `json:"key"`
	// RTOMinutes is how long an app of this tier may be down.
	RTOMinutes int `json:"rto_minutes"`
	// RPOHours is how much data an app of this tier may lose.
	RPOHours int `json:"rpo_hours"`
}

// Tiers are the levels, the most important first. The proposed targets
// follow what ClusterForge already used: 60 minutes and 26 hours are the
// targets of a prod cluster without its own (a nightly backup with some
// room), and 192 hours is the oldest backup the backup check accepts when
// nobody chose otherwise.
var Tiers = []Tier{
	{Key: Critical, RTOMinutes: 60, RPOHours: 26},
	{Key: Important, RTOMinutes: 4 * 60, RPOHours: 26},
	{Key: Deferrable, RTOMinutes: 3 * 24 * 60, RPOHours: 192},
}

// TierOf gives the tier with key.
func TierOf(key string) (Tier, bool) {
	i := slices.IndexFunc(Tiers, func(t Tier) bool { return t.Key == key })
	if i < 0 {
		return Tier{}, false
	}
	return Tiers[i], true
}

// rank orders the tiers: the most important is 0. An unknown tier comes
// last.
func rank(key string) int {
	i := slices.IndexFunc(Tiers, func(t Tier) bool { return t.Key == key })
	if i < 0 {
		return len(Tiers)
	}
	return i
}

// The bounds of a target, the same as those of a cluster: a week and a
// year. Zero is no target.
const (
	MaxRTOMinutes = 10080
	MaxRPOHours   = 8760
)

// Kinds of app.
const (
	KindCluster = "cluster"
	KindNode    = "node"
)

// What a system is when it is more than an app: the plan proposes its
// importance from it.
const (
	// SystemSelf is ClusterForge itself.
	SystemSelf = "clusterforge"
	// SystemFirewall is an OPNsense firewall.
	SystemFirewall = "firewall"
	// SystemBackup is a Proxmox Backup Server.
	SystemBackup = "backup"
	// SystemStorage is a TrueNAS server.
	SystemStorage = "storage"
)

// FieldError is a wrong value in the input.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// ErrNotFound: no app with that key.
var ErrNotFound = errors.New("app niet gevonden")

// ErrUnavailable: the plan could not read what it needs right now.
var ErrUnavailable = errors.New("de afhankelijkheden waren niet te lezen: de voorstellen zijn niet overgenomen, probeer het zo opnieuw")

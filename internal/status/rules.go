// Package status berekent de status van nodes en clusters uit heartbeats,
// metrics en VIP's. De regels zijn bewust eenvoudig en staan allemaal hier; de
// health score van fase 2 vervangt ze met dezelfde inputs.
package status

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Status string

const (
	Unknown    Status = "unknown"
	Healthy    Status = "healthy"
	Degraded   Status = "degraded"
	Down       Status = "down"
	SplitBrain Status = "split_brain"
)

const (
	// HeartbeatLate en HeartbeatDown zijn de leeftijden waarop een node
	// degraded en down wordt.
	HeartbeatLate = 30 * time.Second
	HeartbeatDown = 90 * time.Second
	// DiskFull is de bezetting vanaf waar een bestandssysteem een node
	// degraded maakt.
	DiskFull = 0.90
	// VIPGrace is hoe lang een VIP op twee nodes of op geen enkele mag
	// staan voor het telt: anderhalf heartbeatinterval. Bij een gewone
	// wissel meldt de nieuwe node het adres vaak al voordat de heartbeat van
	// de oude het kwijt is, of andersom.
	VIPGrace = 15 * time.Second
)

// ignoredInactive zijn units die normaal inactief zijn terwijl ze enabled
// staan, omdat een socket ze start. ufw.service is een oneshot die niets
// zegt over de firewall zelf: of ufw filtert, komt van de firewallmodule
// (één bron), niet van de unit.
var ignoredInactive = []string{"ssh", "ufw"}

// internFirewall is het begin van de units die poorten van een cluster
// afschermen voor containers (cf-intern-fw-db, cf-intern-fw-seaweedfs).
const internFirewall = "cf-intern-fw-"

// serviceProblems zijn controles die als unit draaien: faalt de unit, dan
// is dit de reden.
var serviceProblems = map[string]string{
	"cf-zabbix-proxy-check": "Zabbix-proxy bereikt geen Zabbix server (zie journalctl -u cf-zabbix-proxy-check)",
}

// restartProblems zegt in gewone taal waarom een bekende dienst steeds
// opnieuw start, in plaats van alleen "crasht".
var restartProblems = map[string]string{
	"cf-vaultx": "Vault-X start niet: meestal bezet de oude Vault-X nog poort 8000 (journalctl -u cf-vaultx zegt welk proces)",
}

type Result struct {
	Status Status
	Reason string
}

type NodeInput struct {
	HasAgent bool
	// HeartbeatAge is de leeftijd van de laatste heartbeat; negatief als er
	// nog nooit een was.
	HeartbeatAge  time.Duration
	DiskUsedRatio float64
	DiskUsedMount string
	// Services is de toestand per gevolgde unit uit de laatste heartbeat.
	Services map[string]string
	// EnabledServices zijn de units die volgens de facts enabled staan.
	EnabledServices []string
	// VMStatus is de toestand van de gekoppelde VM in Proxmox (running,
	// stopped, paused); leeg zonder koppeling.
	VMStatus string
	// VMType is qemu of lxc: een container heet in de reden geen VM
	// (testronde 30/11, punt 5).
	VMType string
	// KeepalivedVIPs zijn de VIP's in de keepalived-configuratie; nil of
	// leeg zonder keepalived.conf of zonder VIP.
	KeepalivedVIPs []string
	// TrueNAS: de node is TrueNAS SCALE, dat zijn eigen keepalived beheert.
	TrueNAS bool
}

// notAProblem zegt of een unit in deze toestand niets over de node zegt
// (bug 13/12, valse degraded):
//   - keepalived zonder configuratie of zonder VIP (Docker-host met het
//     pakket maar zonder keepalived.conf: systemd slaat hem over), en
//     keepalived op TrueNAS, dat hem zelf beheert;
//   - een dienst van Zenarmor (senpai, eastpect, sensei) op OPNsense die
//     stilstaat: de plugin is weg of niet ingesteld;
//   - een beheerde cronjob (cf-cron-*): een mislukte run is de uitkomst
//     van de job, met eigen melding (Melden bij mislukken) op de pagina
//     Cronjobs, geen storing van de node.
//   - een unit cf-intern-fw-* die klaar is: ze zet na elke start van Docker
//     de firewallregels voor containers (oneshot) en stopt dan.
func notAProblem(in NodeInput, name, state string) bool {
	if state == "active" {
		return false
	}
	switch {
	case name == "keepalived":
		return in.TrueNAS || len(in.KeepalivedVIPs) == 0
	case strings.HasPrefix(name, "cf-cron-"):
		return true
	case state == "inactive" && (OptionalOPNService(name) || strings.HasPrefix(name, internFirewall)):
		return true
	}
	return false
}

// OptionalOPNService: diensten van OPNsense-plugins die alleen draaien als
// je ze instelt (Zenarmor, vroeger Sensei; senpai is zijn database).
func OptionalOPNService(name string) bool {
	n := strings.ToLower(name)
	return n == "eastpect" || strings.HasPrefix(n, "sensei") || strings.HasPrefix(n, "senpai") || strings.HasPrefix(n, "zenarmor")
}

// guestWord is "VM" of "Container" naar het soort gast.
func guestWord(typ string) string {
	if typ == "lxc" {
		return "Container"
	}
	return "VM"
}

// Node past de regels voor één node toe.
func Node(in NodeInput) Result {
	// Zonder heartbeat weet Proxmox soms waarom.
	offline := !in.HasAgent || in.HeartbeatAge < 0 || in.HeartbeatAge > HeartbeatDown
	switch {
	case offline && in.VMStatus == "stopped":
		return Result{Down, guestWord(in.VMType) + " staat uit in Proxmox"}
	case offline && in.VMStatus == "paused":
		return Result{Down, guestWord(in.VMType) + " is gepauzeerd in Proxmox"}
	case !in.HasAgent:
		return Result{Unknown, "geen agent"}
	case in.HeartbeatAge < 0:
		return Result{Unknown, "nog geen heartbeat ontvangen"}
	case in.HeartbeatAge > HeartbeatDown:
		return Result{Down, "geen heartbeat meer"}
	}
	var problems []string
	if in.HeartbeatAge > HeartbeatLate {
		problems = append(problems, "heartbeat vertraagd")
	}
	if in.DiskUsedRatio >= DiskFull {
		problems = append(problems, fmt.Sprintf("schijf %s is %.0f %% vol", in.DiskUsedMount, in.DiskUsedRatio*100))
	}
	names := make([]string, 0, len(in.Services))
	for name := range in.Services {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		state := in.Services[name]
		if notAProblem(in, name, state) {
			continue
		}
		switch {
		case state == "failed" && serviceProblems[name] != "":
			problems = append(problems, serviceProblems[name])
		case state == "failed":
			problems = append(problems, "service "+name+" is gefaald")
		case state == "auto-restart" && restartProblems[name] != "":
			problems = append(problems, restartProblems[name])
		case state == "auto-restart":
			problems = append(problems, "service "+name+" crasht en start steeds opnieuw")
		case state == "inactive" && slices.Contains(in.EnabledServices, name) && !slices.Contains(ignoredInactive, name):
			problems = append(problems, "service "+name+" draait niet")
		}
	}
	if len(problems) > 0 {
		return Result{Degraded, strings.Join(problems, "; ")}
	}
	return Result{Healthy, ""}
}

type ClusterNode struct {
	ID       uuid.UUID
	Hostname string
	// Counts is false voor nodes die niet actief zijn (maintenance, draining,
	// provisioning, uit dienst); hun status telt niet mee voor het cluster.
	Counts bool
	Result Result
	// Addresses zijn de adressen uit een recente heartbeat; leeg als de node
	// down is, geen agent heeft of zijn VM uit staat.
	Addresses []string
	// HeartbeatAge is de leeftijd van de heartbeat waar Addresses uit komen.
	HeartbeatAge time.Duration
	// KeepalivedVIPs zijn de adressen in virtual_ipaddress van de
	// keepalived-configuratie op de node; nil als de agent geen keepalived
	// meldt.
	KeepalivedVIPs []string
}

// staleVIP: een VIP zonder eigenaar dat op geen enkele node in keepalived
// staat, terwijl elke actieve node met een agent zijn keepalived-
// configuratie meldt. Dat is een oud VIP in ClusterForge, geen storing
// (testronde 30/11, punt 6: media-cluster met .144).
func staleVIP(nodes []ClusterNode, address string) bool {
	known := false
	for _, n := range nodes {
		if !n.Counts || n.Result.Status == Unknown {
			continue
		}
		if n.KeepalivedVIPs == nil {
			return false
		}
		known = true
		if slices.Contains(n.KeepalivedVIPs, address) {
			return false
		}
	}
	return known
}

type ClusterVIP struct {
	ID      uuid.UUID
	Address string
}

type ClusterResult struct {
	Result
	// Holders zijn per VIP de nodes die het adres nu op een interface hebben.
	Holders map[uuid.UUID][]uuid.UUID
}

// Holders geeft per VIP de nodes die het adres nu hebben. Melden meerdere
// nodes het, dan tellen nodes met een heartbeat ouder dan grace niet mee
// zolang er een verse melding is: hun adressen zijn van voor de wissel, zoals
// bij een node die net vastliep.
func Holders(nodes []ClusterNode, vips []ClusterVIP, grace time.Duration) map[uuid.UUID][]uuid.UUID {
	out := map[uuid.UUID][]uuid.UUID{}
	for _, v := range vips {
		var all, fresh []uuid.UUID
		for _, n := range nodes {
			if slices.Contains(n.Addresses, v.Address) {
				all = append(all, n.ID)
				if n.HeartbeatAge <= grace {
					fresh = append(fresh, n.ID)
				}
			}
		}
		switch {
		case len(all) > 1 && len(fresh) > 0:
			out[v.ID] = fresh
		case all == nil:
			out[v.ID] = []uuid.UUID{}
		default:
			out[v.ID] = all
		}
	}
	return out
}

// Settle geeft de houders die meetellen. Staat een VIP op precies één node,
// dan is dat de houder. Staat het op meerdere of op geen enkele, dan blijft
// de vorige eigenaar staan zolang dat korter dan VIPGrace duurt; pas daarna
// is het split-brain of een VIP zonder eigenaar.
func Settle(raw []uuid.UUID, owner *uuid.UUID, unsettledFor, grace time.Duration) []uuid.UUID {
	if len(raw) == 1 || owner == nil || unsettledFor >= grace {
		return raw
	}
	return []uuid.UUID{*owner}
}

// Cluster past de regels voor een cluster toe, met de houders zoals de
// heartbeats ze nu melden.
func Cluster(nodes []ClusterNode, vips []ClusterVIP) ClusterResult {
	return ClusterWith(nodes, vips, Holders(nodes, vips, VIPGrace))
}

// ClusterWith past de regels toe met houders die de aanroeper al bepaalde,
// bijvoorbeeld na Settle.
func ClusterWith(nodes []ClusterNode, vips []ClusterVIP, holders map[uuid.UUID][]uuid.UUID) ClusterResult {
	res := ClusterResult{Holders: holders}
	hostname := map[uuid.UUID]string{}
	for _, n := range nodes {
		hostname[n.ID] = n.Hostname
	}

	var counted, monitored, down []ClusterNode
	for _, n := range nodes {
		if !n.Counts {
			continue
		}
		counted = append(counted, n)
		if n.Result.Status != Unknown {
			monitored = append(monitored, n)
		}
		if n.Result.Status == Down {
			down = append(down, n)
		}
	}
	if len(counted) == 0 {
		res.Result = Result{Unknown, "geen actieve nodes"}
		return res
	}
	if len(monitored) == 0 {
		res.Result = Result{Unknown, "geen agent op de actieve nodes"}
		return res
	}

	var splits, orphans, stale []string
	for _, v := range vips {
		h := res.Holders[v.ID]
		switch {
		case len(h) > 1:
			names := make([]string, len(h))
			for i, id := range h {
				names[i] = hostname[id]
			}
			slices.Sort(names)
			splits = append(splits, fmt.Sprintf("VIP %s op %s", v.Address, strings.Join(names, " en ")))
		case len(h) == 0 && staleVIP(nodes, v.Address):
			stale = append(stale, "VIP "+v.Address+" staat op geen enkele node in keepalived (oud VIP? verwijder het bij het cluster)")
		case len(h) == 0:
			orphans = append(orphans, "VIP "+v.Address+" heeft geen eigenaar")
		}
	}
	switch {
	case len(splits) > 0:
		res.Result = Result{SplitBrain, strings.Join(splits, "; ")}
	case len(down) == len(monitored):
		res.Result = Result{Down, "alle nodes zijn down"}
	case len(orphans) > 0:
		res.Result = Result{Down, strings.Join(orphans, "; ")}
	default:
		problems := slices.Clone(stale)
		for _, n := range monitored {
			if n.Result.Status != Healthy {
				problems = append(problems, n.Hostname+": "+n.Result.Reason)
			}
		}
		if len(problems) > 0 {
			res.Result = Result{Degraded, strings.Join(problems, "; ")}
		} else {
			res.Result = Result{Healthy, ""}
		}
	}
	return res
}

package security

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// The cluster contract (security MP-03, 21/12; docs/cluster-contract.md):
// the internal APIs of a cluster (etcd, the Patroni REST API, SeaweedFS)
// are for the cluster nodes, never for the app containers on them. An app
// with a server-side request forgery would otherwise read every stored
// file or rewrite the database configuration. This check reads what the
// agents already report and the firewall plan of every node, and keeps a
// finding per node while the contract does not hold.

// KindContract is the kind of the cluster contract findings.
const KindContract = "clustercontract"

// contractEvery is how often the contract is checked.
const contractEvery = 10 * time.Minute

// ContractPort is a port app containers must not reach.
type ContractPort struct {
	Port    int    `json:"port"`
	Service string `json:"service"`
}

// ContractPorts are the internal ports of the cluster contract. The
// Patroni REST API (8008) may be read by the app on its own node (GET
// only; changes need the password and come only from cluster members).
var ContractPorts = []ContractPort{
	{2379, "etcd"}, {2380, "etcd"},
	{9333, "SeaweedFS master"}, {19333, "SeaweedFS master (gRPC)"},
	{8080, "SeaweedFS volume server"}, {18080, "SeaweedFS volume server (gRPC)"},
	{8081, "SeaweedFS volume server"}, {18081, "SeaweedFS volume server (gRPC)"},
	{8888, "SeaweedFS filer"}, {18888, "SeaweedFS filer (gRPC)"},
	// Security review CF-04 and CF-16: Galera replication and state
	// transfer, and the stores of the ClusterForge HA cluster.
	{4567, "Galera"}, {4568, "Galera (IST)"}, {4444, "Galera (SST)"},
	{8428, "VictoriaMetrics"}, {8429, "ClusterForge trends"}, {9428, "VictoriaLogs"},
}

// ClusterOnlyPorts are internal ports that must answer only to the other
// nodes of the cluster, never to the LAN: none of them has a login of its
// own that ClusterForge can rely on (security review CF-04, CF-16).
// VictoriaMetrics (8428) counts only where the ClusterForge template set
// the rule; a standalone VictoriaMetrics for Grafana is a choice of its
// owner.
var ClusterOnlyPorts = []ContractPort{
	{2379, "etcd"}, {2380, "etcd"},
	{4567, "Galera"}, {4568, "Galera (IST)"}, {4444, "Galera (SST)"},
	{8429, "ClusterForge trends"}, {9428, "VictoriaLogs"},
}

// contractEntry is the part of a firewall plan entry the check reads.
type contractEntry struct {
	Proto string `json:"proto"`
	Port  string `json:"port"`
	Class string `json:"class"`
	State string `json:"state"`
	Label string `json:"label"`
}

// contractFirewall is the state of a node's firewall: the plan protects
// the contract only when ClusterForge manages the firewall, the current
// plan is applied and the firewall is on (security review CF-29).
type contractFirewall struct {
	Mode    string
	Pending bool
	Active  bool
}

func (f contractFirewall) holds() bool { return f.Mode == "managed" && !f.Pending && f.Active }

// ContractDrafts gives the contract findings of one node from its
// SeaweedFS facts, its firewall plan entries and the state of its firewall
// (nil: no plan).
func ContractDrafts(sw *protocol.SeaweedFacts, plan []contractEntry, fw *contractFirewall) []Draft {
	var out []Draft
	if fw != nil && !fw.holds() && contractRelevant(sw, plan) {
		why := "ClusterForge beheert de firewall van deze node niet"
		switch {
		case fw.Mode == "managed" && fw.Pending:
			why = "het laatste firewallplan is nog niet toegepast"
		case fw.Mode == "managed":
			why = "de firewall staat niet aan"
		}
		out = append(out, Draft{Kind: KindContract, Key: "firewall-inactive", Severity: SevHigh,
			Title:   "Firewallplan niet actief",
			Summary: "De regels die de interne clusterpoorten afschermen staan alleen op papier: " + why + ".",
			Fix:     "Zet de firewall van de node op Beheerd en pas het plan toe (Firewall). Zie docs/cluster-contract.md.",
			Detail:  map[string]any{"mode": fw.Mode, "pending": fw.Pending, "active": fw.Active}})
	}
	if sw != nil {
		var roles []string
		for _, p := range sw.Processes {
			switch p.Role {
			case "master", "volume", "filer", "server", "s3", "webdav":
				if !slices.Contains(roles, p.Role) {
					roles = append(roles, p.Role)
				}
			}
		}
		jwt := slices.ContainsFunc(sw.Configs, func(c protocol.SeaweedConfig) bool { return c.Kind == "security" && c.JWT })
		if len(roles) > 0 && !jwt {
			slices.Sort(roles)
			out = append(out, Draft{Kind: KindContract, Key: "seaweedfs-noauth", Severity: SevCritical,
				Title: "SeaweedFS zonder tokens",
				Summary: fmt.Sprintf("SeaweedFS (%s) draait zonder security.toml met sleutels: wie de HTTP-poorten bereikt, leest, schrijft en wist elk opgeslagen bestand.",
					strings.Join(roles, ", ")),
				Fix:    "Pas het template van het cluster opnieuw toe: het zet /etc/seaweedfs/security.toml (tokens en guard) en herstart SeaweedFS en de mount. Zie docs/cluster-contract.md.",
				Detail: map[string]any{"roles": roles}})
		}
	}
	for _, e := range plan {
		if e.State == "closed" || e.Proto != "tcp" {
			continue
		}
		if e.Class == "lan" || e.Class == "any" {
			ports := ClusterOnlyPorts
			if strings.HasPrefix(e.Label, "ClusterForge ") {
				ports = append(slices.Clone(ports), ContractPort{8428, "VictoriaMetrics"})
			}
			for _, cp := range ports {
				if !portIn(e.Port, cp.Port) {
					continue
				}
				out = append(out, Draft{Kind: KindContract, Key: "lan-" + strconv.Itoa(cp.Port), Severity: SevMedium,
					Title:   fmt.Sprintf("%s (%d) open voor het netwerk", cp.Service, cp.Port),
					Summary: fmt.Sprintf("Het firewallplan laat poort %d (%s) toe vanaf het netwerk, niet alleen vanaf de clusternodes. Deze dienst heeft geen eigen login waarop ClusterForge kan rekenen.", cp.Port, cp.Service),
					Fix:     "Zet de poort op alleen het cluster (template of firewallvereisten) en pas het firewallplan toe. Zie docs/cluster-contract.md.",
					Detail:  map[string]any{"port": cp.Port, "label": e.Label}})
			}
			continue
		}
		if e.Class != "containers" {
			continue
		}
		for _, cp := range ContractPorts {
			if !portIn(e.Port, cp.Port) {
				continue
			}
			out = append(out, Draft{Kind: KindContract, Key: "containers-" + strconv.Itoa(cp.Port), Severity: SevHigh,
				Title:   fmt.Sprintf("Containers bereiken %s (%d)", cp.Service, cp.Port),
				Summary: fmt.Sprintf("Het firewallplan laat de Docker-netwerken van deze node toe op poort %d (%s). Een app hoort daar niet bij te kunnen.", cp.Port, cp.Service),
				Fix:     "Haal de poort uit de regels voor containers (template of firewallvereisten) en pas het firewallplan toe. Zie docs/cluster-contract.md.",
				Detail:  map[string]any{"port": cp.Port, "label": e.Label}})
		}
	}
	return out
}

// contractRelevant says whether the node runs a service of the contract:
// SeaweedFS, or a plan entry for one of its ports.
func contractRelevant(sw *protocol.SeaweedFacts, plan []contractEntry) bool {
	if sw != nil && len(sw.Processes) > 0 {
		return true
	}
	for _, e := range plan {
		if e.Proto != "tcp" {
			continue
		}
		for _, cp := range ContractPorts {
			if portIn(e.Port, cp.Port) {
				return true
			}
		}
	}
	return false
}

// portIn says whether port lies in a plan port ("8081" or "30000:30009").
func portIn(spec string, port int) bool {
	lo, hi, ranged := strings.Cut(spec, ":")
	a, err := strconv.Atoi(lo)
	if err != nil {
		return false
	}
	b := a
	if ranged {
		if b, err = strconv.Atoi(hi); err != nil {
			return false
		}
	}
	return port >= a && port <= b
}

// checkContracts keeps the contract findings of every node up to date.
func (s *Service) checkContracts(ctx context.Context, nodes []Node) error {
	now := s.Now()
	s.mu.Lock()
	if !s.contractAt.IsZero() && now.Sub(s.contractAt) < contractEvery {
		s.mu.Unlock()
		return nil
	}
	s.contractAt = now
	s.mu.Unlock()

	facts := map[uuid.UUID]*protocol.SeaweedFacts{}
	rows, err := s.pool.Query(ctx, `SELECT node_id, facts->'seaweed' FROM node_facts WHERE facts ? 'seaweed'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		var sw protocol.SeaweedFacts
		if json.Unmarshal(raw, &sw) == nil {
			facts[id] = &sw
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	plans := map[uuid.UUID][]contractEntry{}
	fws := map[uuid.UUID]*contractFirewall{}
	rows, err = s.pool.Query(ctx, `SELECT node_id, coalesce(plan->'entries', '[]'), mode, plan_hash <> applied_hash,
		coalesce((status->>'active')::boolean, false) FROM firewall_nodes WHERE plan IS NOT NULL`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		var raw []byte
		fw := &contractFirewall{}
		if err := rows.Scan(&id, &raw, &fw.Mode, &fw.Pending, &fw.Active); err != nil {
			rows.Close()
			return err
		}
		var es []contractEntry
		if json.Unmarshal(raw, &es) == nil {
			plans[id] = es
		}
		fws[id] = fw
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, n := range nodes {
		if err := s.sync(ctx, n, KindContract, ContractDrafts(facts[n.NodeID], plans[n.NodeID], fws[n.NodeID])); err != nil {
			return err
		}
	}
	return nil
}

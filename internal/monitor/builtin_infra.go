package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Built-in items for the infrastructure templates: the local API of an
// OPNsense firewall (through its ClusterForge agent), the Proxmox cluster
// status and HA, the PBS datastores and the size of the databases. They
// use the connections ClusterForge already holds: no API key in a macro.

// OPNsenseAPIFunc reads a path of the local API of the OPNsense firewall
// with this node id, such as routes/gateway/status.
type OPNsenseAPIFunc func(ctx context.Context, node uuid.UUID, path string) (json.RawMessage, error)

// SetOPNsenseAPI gives the reader for the opnsense.* API items.
func (s *Service) SetOPNsenseAPI(f OPNsenseAPIFunc) { s.opnAPI = f }

// opnGet reads one API path of the firewall of a host, once per round.
func (r *builtinRun) opnGet(h *engHost, path string) (json.RawMessage, error) {
	if h.nodeID == nil {
		return nil, errNoAgent
	}
	if r.s.opnAPI == nil {
		return nil, errors.New("OPNsense-gegevens niet beschikbaar")
	}
	k := h.nodeID.String() + "|" + path
	r.mu.Lock()
	if r.opn == nil {
		r.opn = map[string]apiResult{}
	}
	res, ok := r.opn[k]
	r.mu.Unlock()
	if !ok {
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		res.data, res.err = r.s.opnAPI(ctx, *h.nodeID, path)
		cancel()
		r.mu.Lock()
		r.opn[k] = res
		r.mu.Unlock()
	}
	return res.data, res.err
}

type apiResult struct {
	data json.RawMessage
	err  error
}

// opnGateway is one row of routes/gateway/status.
type opnGateway struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Loss   string `json:"loss"`
	Delay  string `json:"delay"`
}

func (r *builtinRun) opnGateways(h *engHost) ([]opnGateway, error) {
	data, err := r.opnGet(h, "routes/gateway/status")
	if err != nil {
		return nil, err
	}
	var st struct {
		Items []opnGateway `json:"items"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("gateway-status onleesbaar: %w", err)
	}
	return st.Items, nil
}

func (r *builtinRun) opnGateway(h *engHost, p []string) (opnGateway, error) {
	list, err := r.opnGateways(h)
	if err != nil {
		return opnGateway{}, err
	}
	for _, g := range list {
		if g.Name == param(p, 0) {
			return g, nil
		}
	}
	return opnGateway{}, fmt.Errorf("gateway %q niet gevonden", param(p, 0))
}

// gatewayState turns the dpinger status into a word: online, down, loss,
// delay, delay+loss, or none for a gateway without monitoring.
func gatewayState(status string) string {
	switch s := strings.ToLower(strings.TrimSpace(status)); s {
	case "none", "":
		return "online"
	case "force_down":
		return "down"
	default:
		return s
	}
}

// leadingNumber reads "0.3 %" or "12.1 ms".
func leadingNumber(s string) (float64, bool) {
	f := strings.Fields(strings.TrimSpace(s))
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(f[0], "%"), 64)
	return v, err == nil
}

type opnService struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Running     int    `json:"running"`
}

func (r *builtinRun) opnStopped(h *engHost) ([]string, error) {
	data, err := r.opnGet(h, "core/service/search")
	if err != nil {
		return nil, err
	}
	var st struct {
		Rows []json.RawMessage `json:"rows"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("dienstenlijst onleesbaar: %w", err)
	}
	var out []string
	for _, raw := range st.Rows {
		var x opnService
		var loose map[string]any
		_ = json.Unmarshal(raw, &loose)
		x.Name, _ = loose["name"].(string)
		x.Description, _ = loose["description"].(string)
		// running is 0/1 as a number or a string, depending on the version.
		switch v := loose["running"].(type) {
		case float64:
			x.Running = int(v)
		case string:
			x.Running, _ = strconv.Atoi(v)
		case bool:
			if v {
				x.Running = 1
			}
		}
		if x.Running == 0 && x.Name != "" {
			name := x.Name
			if x.Description != "" {
				name += " (" + x.Description + ")"
			}
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// --- Proxmox VE cluster ---------------------------------------------------------------

// pveConnOf finds the Proxmox connection of a host: the connection that
// holds a node with the host's name.
func (r *builtinRun) pveConnOf(h *engHost) (uuid.UUID, error) {
	d, err := r.proxmox()
	if err != nil {
		return uuid.Nil, err
	}
	for _, x := range d.resources {
		if x.typ == "node" && strings.EqualFold(x.node, h.name) {
			return x.conn, nil
		}
	}
	return uuid.Nil, fmt.Errorf("Proxmox-node %s niet gevonden", h.name)
}

// pveGet reads a Proxmox API path of the host's connection, once per round.
func (r *builtinRun) pveGet(h *engHost, path string) (json.RawMessage, error) {
	if r.s.pveAPI == nil {
		return nil, errors.New("Proxmox-API niet beschikbaar")
	}
	conn, err := r.pveConnOf(h)
	if err != nil {
		return nil, err
	}
	k := conn.String() + "|" + path
	r.mu.Lock()
	if r.opn == nil {
		r.opn = map[string]apiResult{}
	}
	res, ok := r.opn[k]
	r.mu.Unlock()
	if !ok {
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		res.data, res.err = r.s.pveAPI(ctx, conn, path)
		cancel()
		r.mu.Lock()
		r.opn[k] = res
		r.mu.Unlock()
	}
	return res.data, res.err
}

// haBad are the HA states of a resource that need a person.
var haBad = []string{"error", "fence", "recovery"}

func init() {
	const o, v, b, d = "opnsense", "proxmox", "pbs", "database"

	addBuiltin("opnsense.api.up", "opnsense.api.up", o, "1 als ClusterForge de API van de firewall kan lezen", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			_, err := r.opnGateways(h)
			if errors.Is(err, errNoAgent) {
				return "", err
			}
			return boolStr(err == nil), nil
		})
	addBuiltin("opnsense.gateway.discovery", "opnsense.gateway.discovery", o, "Ontdekking van de gateways: {#GATEWAY}", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			list, err := r.opnGateways(h)
			if err != nil {
				return "", err
			}
			rows := []map[string]string{}
			for _, g := range list {
				if g.Name != "" {
					rows = append(rows, map[string]string{"{#GATEWAY}": g.Name})
				}
			}
			return lld(rows)
		})
	addBuiltin("opnsense.gateway.state", "opnsense.gateway.state[<gateway>]", o, "Toestand van een gateway volgens dpinger: online, down, loss, delay of delay+loss", "", "char",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			g, err := r.opnGateway(h, p)
			if err != nil {
				return "", err
			}
			return gatewayState(g.Status), nil
		})
	addBuiltin("opnsense.gateway.up", "opnsense.gateway.up[<gateway>]", o, "1 als de gateway niet down is", "", "unsigned",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			g, err := r.opnGateway(h, p)
			if err != nil {
				return "", err
			}
			return boolStr(gatewayState(g.Status) != "down"), nil
		})
	addBuiltin("opnsense.gateway.loss", "opnsense.gateway.loss[<gateway>]", o, "Pakketverlies naar de gateway in procent", "%", "float",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			g, err := r.opnGateway(h, p)
			if err != nil {
				return "", err
			}
			if f, ok := leadingNumber(g.Loss); ok {
				return formatFloat(f), nil
			}
			return "", errNoValue
		})
	addBuiltin("opnsense.gateway.delay", "opnsense.gateway.delay[<gateway>]", o, "Antwoordtijd van de gateway in seconden", "s", "float",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			g, err := r.opnGateway(h, p)
			if err != nil {
				return "", err
			}
			if f, ok := leadingNumber(g.Delay); ok {
				return formatFloat(f / 1000), nil
			}
			return "", errNoValue
		})
	addBuiltin("opnsense.services.stopped", "opnsense.services.stopped", o, "Aantal ingestelde diensten op de firewall dat niet draait", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			list, err := r.opnStopped(h)
			if err != nil {
				return "", err
			}
			return strconv.Itoa(len(list)), nil
		})
	addBuiltin("opnsense.services.stopped.list", "opnsense.services.stopped.list", o, "Namen van de diensten die niet draaien", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			list, err := r.opnStopped(h)
			if err != nil {
				return "", err
			}
			return strings.Join(list, ", "), nil
		})
	addBuiltin("opnsense.firmware.updates", "opnsense.firmware.updates", o, "1 als er firmware-updates klaarstaan volgens de laatste controle", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			data, err := r.opnGet(h, "core/firmware/status")
			if err != nil {
				return "", err
			}
			var st struct {
				Status string `json:"status"`
			}
			if err := json.Unmarshal(data, &st); err != nil {
				return "", fmt.Errorf("firmwarestatus onleesbaar: %w", err)
			}
			return boolStr(st.Status == "update" || st.Status == "upgrade"), nil
		})
	addBuiltin("opnsense.memory.pused", "opnsense.memory.pused", o, "Geheugengebruik van de firewall in procent (zonder ZFS-cache)", "%", "float",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			data, err := r.opnGet(h, "diagnostics/system/systemResources")
			if err != nil {
				return "", err
			}
			var st struct {
				Memory map[string]any `json:"memory"`
			}
			if err := json.Unmarshal(data, &st); err != nil {
				return "", fmt.Errorf("systeembronnen onleesbaar: %w", err)
			}
			total, used := anyNum(st.Memory["total"]), anyNum(st.Memory["used"])
			if total <= 0 {
				return "", errNoValue
			}
			return pct(used, total), nil
		})

	addBuiltin("pve.cluster.quorate", "pve.cluster.quorate", v, "1 als het Proxmox-cluster van de host quorum heeft; een losse node telt als 1", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			data, err := r.pveGet(h, "/cluster/status")
			if err != nil {
				return "", err
			}
			var list []map[string]any
			if err := json.Unmarshal(data, &list); err != nil {
				return "", fmt.Errorf("clusterstatus onleesbaar: %w", err)
			}
			for _, x := range list {
				if x["type"] == "cluster" {
					return boolStr(anyNum(x["quorate"]) == 1), nil
				}
			}
			return "1", nil
		})
	addBuiltin("pve.ha.problems", "pve.ha.problems", v, "Aantal HA-resources in de toestand error, fence of recovery", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			data, err := r.pveGet(h, "/cluster/ha/status/current")
			if err != nil {
				return "", err
			}
			var list []map[string]any
			if err := json.Unmarshal(data, &list); err != nil {
				return "", fmt.Errorf("HA-status onleesbaar: %w", err)
			}
			n := 0
			for _, x := range list {
				if x["type"] != "service" {
					continue
				}
				st, _ := x["state"].(string)
				if st == "" {
					st, _ = x["status"].(string)
				}
				for _, bad := range haBad {
					if strings.Contains(strings.ToLower(st), bad) {
						n++
						break
					}
				}
			}
			return strconv.Itoa(n), nil
		})
	addBuiltin("pve.storage.discovery", "pve.storage.discovery", v, "Ontdekking van de opslag van de Proxmox-node: {#NODE}, {#STORAGE}, {#TYPE}, {#SHARED}", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			dd, err := r.proxmox()
			if err != nil {
				return "", err
			}
			rows := []map[string]string{}
			for _, x := range dd.resources {
				if x.typ != "storage" || !strings.EqualFold(x.node, h.name) || x.storage == "" {
					continue
				}
				t, _ := x.data["plugintype"].(string)
				rows = append(rows, map[string]string{"{#NODE}": x.node, "{#STORAGE}": x.storage, "{#TYPE}": t, "{#SHARED}": boolStr(anyNum(x.data["shared"]) == 1)})
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i]["{#STORAGE}"] < rows[j]["{#STORAGE}"] })
			return lld(rows)
		})

	addBuiltin("pbs.api.up", "pbs.api.up", b, "1 als ClusterForge de Proxmox Backup Server kan lezen", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			_, err := r.pbsStatus(h)
			if errors.Is(err, errNoAgent) {
				return "", err
			}
			return boolStr(err == nil), nil
		})
	addBuiltin("pbs.datastore.discovery", "pbs.datastore.discovery", b, "Ontdekking van de datastores: {#DATASTORE}", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			st, err := r.pbsStatus(h)
			if err != nil {
				return "", err
			}
			rows := []map[string]string{}
			for name := range st.Datastores {
				rows = append(rows, map[string]string{"{#DATASTORE}": name})
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i]["{#DATASTORE}"] < rows[j]["{#DATASTORE}"] })
			return lld(rows)
		})

	addBuiltin("cf.db.size", "cf.db.size[<engine>]", d, "Grootte van alle databases samen in bytes", "B", "float",
		dbProm(`sum by (node_id) (node_db_database_size_bytes{$sel})`))
	addBuiltin("cf.db.queries.rate", "cf.db.queries.rate[<engine>]", d, "Query's per seconde (MariaDB)", "", "float",
		dbProm(`sum by (node_id) (rate(node_db_queries_total{$sel}`+rateWindow+`))`))
}

// anyNum reads a number that an API gives as a number or as a string.
func anyNum(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f
	}
	return 0
}

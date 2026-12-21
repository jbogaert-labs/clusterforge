package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Host inventory: a fixed set of fields per host (the same names as the
// inventory of Zabbix, so imported templates and the compatible API keep
// working). Fields can be entered by hand; in mode automatic the facts of
// the ClusterForge agent and items with params.inventory_link fill fields
// as well, and those win over what was entered by hand.

// EventInventorySaved is written when the inventory of a host changes.
const EventInventorySaved = "monitor.inventory_saved"

// InventoryModes are the inventory modes of a host.
var InventoryModes = []string{"disabled", "manual", "automatic"}

// InventoryFields are the inventory fields, in display order.
var InventoryFields = func() []string {
	out := []string{"type", "type_full", "name", "alias", "os", "os_full", "os_short", "serialno_a", "serialno_b",
		"tag", "asset_tag", "macaddress_a", "macaddress_b", "hardware", "hardware_full", "software", "software_full",
		"software_app_a", "software_app_b", "software_app_c", "software_app_d", "software_app_e", "contact", "location",
		"location_lat", "location_lon", "notes", "chassis", "model", "hw_arch", "vendor", "contract_number",
		"installer_name", "deployment_status", "url_a", "url_b", "url_c", "host_networks", "host_netmask", "host_router",
		"oob_ip", "oob_netmask", "oob_router", "date_hw_purchase", "date_hw_install", "date_hw_expiry", "date_hw_decomm",
		"site_address_a", "site_address_b", "site_address_c", "site_city", "site_state", "site_country", "site_zip",
		"site_rack", "site_notes"}
	for _, p := range []string{"poc_1", "poc_2"} {
		for _, f := range []string{"name", "email", "phone_a", "phone_b", "cell", "screen", "notes"} {
			out = append(out, p+"_"+f)
		}
	}
	return out
}()

const maxInventoryValue = 65535

// HostInventory is the inventory of one host.
type HostInventory struct {
	HostID      uuid.UUID         `json:"host_id"`
	Host        string            `json:"host"`
	ClusterName string            `json:"cluster_name"`
	Mode        string            `json:"mode"`
	Fields      map[string]string `json:"fields"`
	// Manual is what was entered by hand; Sources says per field where the
	// shown value comes from: manual, agent or the key of an item.
	Manual  map[string]string `json:"manual"`
	Sources map[string]string `json:"sources"`
}

// InventoryInput changes the inventory of a host; empty values are left
// out.
type InventoryInput struct {
	Mode   string            `json:"mode"`
	Fields map[string]string `json:"fields"`
}

// Inventory gives the inventory of the hosts the scope covers.
func (s *Service) Inventory(ctx context.Context, sc *Scope) ([]HostInventory, error) {
	hosts, err := s.HostsIn(ctx, sc)
	if err != nil {
		return nil, err
	}
	allowed := make(map[uuid.UUID]Host, len(hosts))
	for _, h := range hosts {
		allowed[h.ID] = h
	}
	rows, err := s.pool.Query(ctx, `SELECT h.id, h.inventory_mode, h.inventory, nf.facts FROM mon_hosts h
		LEFT JOIN node_facts nf ON nf.node_id = h.node_id ORDER BY lower(h.name)`)
	if err != nil {
		return nil, err
	}
	type raw struct {
		id    uuid.UUID
		mode  string
		inv   []byte
		facts []byte
	}
	var list []raw
	for rows.Next() {
		var r raw
		if err := rows.Scan(&r.id, &r.mode, &r.inv, &r.facts); err != nil {
			rows.Close()
			return nil, err
		}
		if _, ok := allowed[r.id]; ok {
			list = append(list, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	links, err := s.inventoryFromItems(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HostInventory, 0, len(list))
	for _, r := range list {
		h := allowed[r.id]
		inv := HostInventory{HostID: r.id, Host: h.Name, ClusterName: h.ClusterName, Mode: r.mode,
			Fields: map[string]string{}, Manual: map[string]string{}, Sources: map[string]string{}}
		_ = json.Unmarshal(r.inv, &inv.Manual)
		if r.mode == "disabled" {
			out = append(out, inv)
			continue
		}
		for k, v := range inv.Manual {
			inv.Fields[k], inv.Sources[k] = v, "manual"
		}
		if r.mode == "automatic" {
			if len(r.facts) > 0 {
				var f protocol.Facts
				if json.Unmarshal(r.facts, &f) == nil {
					for k, v := range inventoryFromFacts(&f) {
						inv.Fields[k], inv.Sources[k] = v, "agent"
					}
				}
			}
			for _, l := range links[r.id] {
				inv.Fields[l.field], inv.Sources[l.field] = l.value, l.key
			}
		}
		out = append(out, inv)
	}
	return out, nil
}

// inventoryFromFacts fills the fields the agent knows.
func inventoryFromFacts(f *protocol.Facts) map[string]string {
	out := map[string]string{}
	set := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			out[k] = v
		}
	}
	set("name", f.Hostname)
	set("os", f.OS.PrettyName)
	set("os_short", strings.TrimSpace(f.OS.ID+" "+f.OS.VersionID))
	if f.Kernel != "" {
		set("os_full", fmt.Sprintf("%s, kernel %s (%s)", f.OS.PrettyName, f.Kernel, f.Arch))
	}
	set("hw_arch", f.Arch)
	switch f.Virtualization {
	case "", "none":
		set("type", "physical")
	default:
		set("type", f.Virtualization)
	}
	if f.CPUs > 0 {
		set("hardware", fmt.Sprintf("%d CPU, %.1f GiB RAM", f.CPUs, float64(f.MemoryBytes)/(1<<30)))
	}
	var macs, nets []string
	for _, i := range f.Interfaces {
		if i.Name == "lo" {
			continue
		}
		if i.MAC != "" && i.MAC != "00:00:00:00:00:00" && !slices.Contains(macs, i.MAC) {
			macs = append(macs, i.MAC)
		}
		nets = append(nets, i.Addresses...)
	}
	if len(macs) > 0 {
		set("macaddress_a", macs[0])
	}
	if len(macs) > 1 {
		set("macaddress_b", macs[1])
	}
	set("host_networks", strings.Join(nets, ", "))
	set("host_router", f.DefaultGateway)
	return out
}

type inventoryValue struct {
	field, key, value string
}

// inventoryFromItems reads, per host, the last value of each item that is
// linked to an inventory field.
func (s *Service) inventoryFromItems(ctx context.Context) (map[uuid.UUID][]inventoryValue, error) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return nil, err
	}
	want := map[itemRef]string{}
	for _, h := range cfg.hosts {
		if h.isCluster {
			continue
		}
		for key, it := range cfg.hostItems(h).byKey {
			field, _ := it.params["inventory_link"].(string)
			field = strings.ToLower(strings.TrimSpace(field))
			if field != "" && slices.Contains(InventoryFields, field) {
				want[itemRef{h.id, key}] = field
			}
		}
	}
	out := map[uuid.UUID][]inventoryValue{}
	if len(want) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT host_id, key, value FROM mon_item_values WHERE error = '' AND value <> ''`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var ref itemRef
		var v string
		if err := rows.Scan(&ref.host, &ref.key, &v); err != nil {
			return nil, err
		}
		if field, ok := want[ref]; ok {
			if len(v) > maxInventoryValue {
				v = v[:maxInventoryValue]
			}
			out[ref.host] = append(out[ref.host], inventoryValue{field, ref.key, v})
		}
	}
	for _, l := range out {
		slices.SortFunc(l, func(a, b inventoryValue) int { return strings.Compare(a.key, b.key) })
	}
	return out, rows.Err()
}

// SaveInventory sets the mode and the hand-entered fields of a host.
func (s *Service) SaveInventory(ctx context.Context, actor events.Actor, hostID uuid.UUID, in InventoryInput) (HostInventory, error) {
	if in.Mode == "" {
		in.Mode = "automatic"
	}
	if err := oneOf("inventarismodus", in.Mode, InventoryModes); err != nil {
		return HostInventory{}, err
	}
	fields := map[string]string{}
	for k, v := range in.Fields {
		k = strings.ToLower(strings.TrimSpace(k))
		if !slices.Contains(InventoryFields, k) {
			return HostInventory{}, invalid("onbekend inventarisveld %q", k)
		}
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		if len(v) > maxInventoryValue {
			return HostInventory{}, invalid("inventarisveld %s te lang", k)
		}
		fields[k] = v
	}
	ct, err := s.pool.Exec(ctx, `UPDATE mon_hosts SET inventory_mode = $2, inventory = $3 WHERE id = $1`, hostID, in.Mode, js(fields))
	if err != nil {
		return HostInventory{}, dbErr(err)
	}
	if ct.RowsAffected() == 0 {
		return HostInventory{}, ErrNotFound
	}
	s.audit(ctx, actor, "mon_host", hostID, EventInventorySaved, map[string]any{"mode": in.Mode, "fields": len(fields)})
	list, err := s.Inventory(ctx, nil)
	if err != nil {
		return HostInventory{}, err
	}
	for _, h := range list {
		if h.HostID == hostID {
			return h, nil
		}
	}
	return HostInventory{}, ErrNotFound
}

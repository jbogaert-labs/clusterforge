package monitor

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Network discovery (step 11, plugin network-discovery): every five
// minutes the server reads what each OPNsense firewall knows of its
// networks (ARP, NDP, DHCP leases) and keeps every device with its MAC
// address, vendor, name, first and last seen. A ping sweep from a
// monitoring proxy can wake up quiet devices first, so the firewall's ARP
// table has them. Built-in items turn this into triggers: an unknown
// device, a known device in another VLAN, an IP address with two MAC
// addresses.

// PluginNetDisc is the key of the plugin in the catalog.
const PluginNetDisc = "network-discovery"

// Events of the plugin.
const (
	EventNetDeviceSaved   = "monitor.netdevice_saved"
	EventNetDeviceDeleted = "monitor.netdevice_deleted"
	EventNetAccepted      = "monitor.netdevices_accepted"
	EventNetSettings      = "monitor.netdisc_settings"
)

// NetScanEvery is how often the firewalls are read.
const NetScanEvery = 5 * time.Minute

// netForget: unknown devices not seen for this long are forgotten.
const netForget = 30 * 24 * time.Hour

// maxSweepPrefix is the largest network a sweep may ping (/22: 1022 hosts).
const maxSweepPrefix = 22

// NetSet is what one firewall reported (the hook fills it from
// internal/opnsense).
type NetSet struct {
	Firewall string
	NodeID   uuid.UUID
	Nets     []NetNet
	Devices  []NetSeen
	// Own are the MAC addresses of the firewall itself.
	Own   []string
	Error string
}

// NetNet is a network of a firewall.
type NetNet struct {
	Interface string `json:"interface"`
	Descr     string `json:"descr,omitempty"`
	VLAN      *int   `json:"vlan,omitempty"`
	CIDR      string `json:"cidr"`
}

// NetSeen is one entry of the ARP or NDP table or a DHCP lease.
type NetSeen struct {
	MAC, IP, Interface, Vendor, Hostname, Source string
	Permanent                                    bool
}

// SetNeighbours gives the reader of the firewalls (internal/opnsense, via main).
func (s *Service) SetNeighbours(f func(ctx context.Context) ([]NetSet, error)) { s.neighbours = f }

// NetSettings are the settings of the discovery.
type NetSettings struct {
	// Sweep are the IPv4 networks a proxy pings before each scan, at most
	// a /22 each.
	Sweep []string `json:"sweep"`
}

const netSettingsKey = "netdisc"

// NetSettingsGet reads the settings.
func (s *Service) NetSettingsGet(ctx context.Context) (NetSettings, error) {
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1`, netSettingsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return NetSettings{Sweep: []string{}}, nil
	}
	if err != nil {
		return NetSettings{}, err
	}
	var st NetSettings
	unjs(raw, &st)
	if st.Sweep == nil {
		st.Sweep = []string{}
	}
	return st, nil
}

// SaveNetSettings checks and stores the settings.
func (s *Service) SaveNetSettings(ctx context.Context, actor events.Actor, in NetSettings) (NetSettings, error) {
	out := NetSettings{Sweep: []string{}}
	for _, c := range in.Sweep {
		p, err := sweepPrefix(c)
		if err != nil {
			return NetSettings{}, err
		}
		if !slices.Contains(out.Sweep, p.String()) {
			out.Sweep = append(out.Sweep, p.String())
		}
	}
	if len(out.Sweep) > 64 {
		return NetSettings{}, invalid("hoogstens 64 netwerken pingen")
	}
	sort.Strings(out.Sweep)
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`, netSettingsKey, js(out)); err != nil {
		return NetSettings{}, err
	}
	s.auditName(ctx, actor, "mon_settings", netSettingsKey, EventNetSettings, map[string]any{"sweep": out.Sweep})
	return out, nil
}

// sweepPrefix checks a network for the ping sweep.
func sweepPrefix(c string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(c))
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, invalid("geen IPv4-netwerk: %s", c)
	}
	if p.Bits() < maxSweepPrefix {
		return netip.Prefix{}, invalid("%s is te groot om te pingen (hoogstens /%d)", c, maxSweepPrefix)
	}
	return p.Masked(), nil
}

// NetDevice is one device as the page shows it.
type NetDevice struct {
	ID        uuid.UUID  `json:"id"`
	Firewall  string     `json:"firewall"`
	MAC       string     `json:"mac"`
	Interface string     `json:"interface"`
	IP        string     `json:"ip"`
	VLAN      *int       `json:"vlan,omitempty"`
	CIDR      string     `json:"cidr"`
	Vendor    string     `json:"vendor"`
	Hostname  string     `json:"hostname"`
	Sources   []string   `json:"sources"`
	FirstSeen time.Time  `json:"first_seen"`
	LastSeen  time.Time  `json:"last_seen"`
	Known     bool       `json:"known"`
	Name      string     `json:"name"`
	Note      string     `json:"note"`
	NodeID    *uuid.UUID `json:"node_id,omitempty"`
	NodeName  string     `json:"node_name,omitempty"`
	// Moved: unknown here, but known on another interface (another VLAN).
	Moved bool `json:"moved"`
	// Online: seen in the last scan of its firewall.
	Online bool `json:"online"`
}

// NetConflict is one IP address with more than one MAC address.
type NetConflict struct {
	IP        string   `json:"ip"`
	Interface string   `json:"interface"`
	MACs      []string `json:"macs"`
}

// NetScan is the last scan of one firewall.
type NetScan struct {
	Firewall  string        `json:"firewall"`
	ScannedAt time.Time     `json:"scanned_at"`
	Devices   int           `json:"devices"`
	Conflicts []NetConflict `json:"conflicts"`
	Nets      []NetNet      `json:"nets"`
	Error     string        `json:"error"`
}

// NetView is the network discovery page.
type NetView struct {
	Devices  []NetDevice `json:"devices"`
	Scans    []NetScan   `json:"scans"`
	Settings NetSettings `json:"settings"`
	// Sweeps are the last ping sweep of each network.
	Sweeps []NetSweep `json:"sweeps"`
}

// Network reads the page.
func (s *Service) Network(ctx context.Context) (NetView, error) {
	v := NetView{Devices: []NetDevice{}, Scans: []NetScan{}, Sweeps: []NetSweep{}}
	var err error
	if v.Settings, err = s.NetSettingsGet(ctx); err != nil {
		return v, err
	}
	if v.Sweeps, err = s.lastSweeps(ctx); err != nil {
		return v, err
	}
	rows, err := s.pool.Query(ctx, `SELECT firewall, scanned_at, devices, conflicts, nets, error FROM mon_net_scans ORDER BY firewall`)
	if err != nil {
		return v, err
	}
	last := map[string]time.Time{}
	for rows.Next() {
		var sc NetScan
		var conf, nets []byte
		if err := rows.Scan(&sc.Firewall, &sc.ScannedAt, &sc.Devices, &conf, &nets, &sc.Error); err != nil {
			rows.Close()
			return v, err
		}
		sc.Conflicts, sc.Nets = []NetConflict{}, []NetNet{}
		unjs(conf, &sc.Conflicts)
		unjs(nets, &sc.Nets)
		last[sc.Firewall] = sc.ScannedAt
		v.Scans = append(v.Scans, sc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return v, err
	}
	v.Devices, err = s.netDevices(ctx, "")
	for i := range v.Devices {
		d := &v.Devices[i]
		d.Online = !d.LastSeen.Before(last[d.Firewall].Add(-time.Second))
	}
	return v, err
}

func (s *Service) netDevices(ctx context.Context, where string, args ...any) ([]NetDevice, error) {
	q := `SELECT d.id, d.firewall, d.mac, d.interface, d.ip, d.vlan, d.cidr, d.vendor, d.hostname, d.sources,
		d.first_seen, d.last_seen, d.known, d.name, d.note, d.node_id, coalesce(n.hostname, ''),
		NOT d.known AND EXISTS (SELECT 1 FROM mon_net_devices o WHERE o.mac = d.mac AND o.id <> d.id AND o.known)
		FROM mon_net_devices d LEFT JOIN nodes n ON n.id = d.node_id`
	if where != "" {
		q += " WHERE " + where
	}
	q += " ORDER BY d.known, d.firewall, d.interface, d.ip, d.mac"
	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NetDevice{}
	for rows.Next() {
		var d NetDevice
		if err := rows.Scan(&d.ID, &d.Firewall, &d.MAC, &d.Interface, &d.IP, &d.VLAN, &d.CIDR, &d.Vendor, &d.Hostname, &d.Sources,
			&d.FirstSeen, &d.LastSeen, &d.Known, &d.Name, &d.Note, &d.NodeID, &d.NodeName, &d.Moved); err != nil {
			return nil, err
		}
		if d.Sources == nil {
			d.Sources = []string{}
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// NetDeviceInput changes a device; nil fields stay.
type NetDeviceInput struct {
	Known  *bool      `json:"known"`
	Name   *string    `json:"name"`
	Note   *string    `json:"note"`
	NodeID *uuid.UUID `json:"node_id"`
	// Unlink removes the link to a node.
	Unlink bool `json:"unlink"`
}

// SaveNetDevice marks a device known, names it or links it to a node.
func (s *Service) SaveNetDevice(ctx context.Context, actor events.Actor, id uuid.UUID, in NetDeviceInput) (NetDevice, error) {
	if in.Name != nil && len(*in.Name) > 128 || in.Note != nil && len(*in.Note) > 1000 {
		return NetDevice{}, invalid("naam of notitie te lang")
	}
	tag, err := s.pool.Exec(ctx, `UPDATE mon_net_devices SET
		known = coalesce($2, known), name = coalesce($3, name), note = coalesce($4, note),
		node_id = CASE WHEN $6 THEN NULL ELSE coalesce($5, node_id) END
		WHERE id = $1`, id, in.Known, in.Name, in.Note, in.NodeID, in.Unlink)
	if err != nil {
		if strings.Contains(err.Error(), "foreign key") {
			return NetDevice{}, invalid("onbekende node")
		}
		return NetDevice{}, err
	}
	if tag.RowsAffected() == 0 {
		return NetDevice{}, ErrNotFound
	}
	ds, err := s.netDevices(ctx, "d.id = $1", id)
	if err != nil || len(ds) == 0 {
		return NetDevice{}, cmp.Or(err, ErrNotFound)
	}
	d := ds[0]
	s.audit(ctx, actor, "mon_net_device", id, EventNetDeviceSaved, map[string]any{"mac": d.MAC, "ip": d.IP, "known": d.Known, "name": d.Name})
	return d, nil
}

// DeleteNetDevice forgets a device; it comes back as unknown when it is
// seen again.
func (s *Service) DeleteNetDevice(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var mac, ip string
	err := s.pool.QueryRow(ctx, `DELETE FROM mon_net_devices WHERE id = $1 RETURNING mac, ip`, id).Scan(&mac, &ip)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	s.audit(ctx, actor, "mon_net_device", id, EventNetDeviceDeleted, map[string]any{"mac": mac, "ip": ip})
	return nil
}

// AcceptNetDevices marks every unknown device (of one firewall, or all)
// known; it returns how many.
func (s *Service) AcceptNetDevices(ctx context.Context, actor events.Actor, firewall string) (int, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE mon_net_devices SET known = true WHERE NOT known AND ($1 = '' OR firewall = $1)`, firewall)
	if err != nil {
		return 0, err
	}
	n := int(tag.RowsAffected())
	s.auditName(ctx, actor, "mon_net_device", cmp.Or(firewall, "*"), EventNetAccepted, map[string]any{"count": n, "firewall": firewall})
	return n, nil
}

// RunNetDiscovery scans every NetScanEvery while it holds the lock of the
// discovery (one server of a cluster).
func (s *Service) RunNetDiscovery(ctx context.Context) {
	for ctx.Err() == nil {
		conn, err := s.pool.Acquire(ctx)
		if err != nil {
			sleepCtx(ctx, 30*time.Second)
			continue
		}
		var locked bool
		err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext('cf-monitor-netdisc'))`).Scan(&locked)
		if err != nil || !locked {
			conn.Release()
			sleepCtx(ctx, time.Minute)
			continue
		}
		t := time.NewTicker(NetScanEvery)
		for ctx.Err() == nil {
			if _, err := s.ScanNetwork(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("netwerkontdekking mislukt", "err", err)
			}
			select {
			case <-ctx.Done():
			case <-t.C:
			}
		}
		t.Stop()
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtext('cf-monitor-netdisc'))`)
		conn.Release()
	}
}

// NetScanResult says what one scan did.
type NetScanResult struct {
	Firewalls int      `json:"firewalls"`
	Devices   int      `json:"devices"`
	New       int      `json:"new"`
	Conflicts int      `json:"conflicts"`
	Swept     []string `json:"swept"`
	Errors    []string `json:"errors"`
	// Sweeps say per network how many addresses answered.
	Sweeps []NetSweep `json:"sweeps"`
}

var netScanMu sync.Mutex

// ScanNetwork sweeps the chosen networks and reads the firewalls once.
func (s *Service) ScanNetwork(ctx context.Context) (NetScanResult, error) {
	netScanMu.Lock()
	defer netScanMu.Unlock()
	res := NetScanResult{Swept: []string{}, Errors: []string{}, Sweeps: []NetSweep{}}
	st, err := s.NetSettingsGet(ctx)
	if err != nil {
		return res, err
	}
	// The sweep needs no firewall: it runs, and is shown, also without
	// OPNsense.
	for _, c := range st.Sweep {
		sw := s.sweep(ctx, c)
		res.Sweeps = append(res.Sweeps, sw)
		if sw.Error != "" {
			res.Errors = append(res.Errors, c+": "+sw.Error)
			continue
		}
		res.Swept = append(res.Swept, c)
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO mon_settings (key, value) VALUES ($1, $2) ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value`,
		netSweepsKey, js(res.Sweeps)); err != nil {
		return res, err
	}
	if s.neighbours == nil {
		return res, invalid("OPNsense niet beschikbaar")
	}
	sets, err := s.neighbours(ctx)
	if err != nil {
		return res, err
	}
	nodes, err := s.nodeAddresses(ctx)
	if err != nil {
		return res, err
	}
	now := time.Now().UTC()
	for _, set := range sets {
		res.Firewalls++
		if set.Error != "" {
			res.Errors = append(res.Errors, set.Firewall+": "+set.Error)
			if _, err := s.pool.Exec(ctx, `INSERT INTO mon_net_scans (firewall, node_id, scanned_at, error) VALUES ($1, $2, $3, $4)
				ON CONFLICT (firewall) DO UPDATE SET node_id = EXCLUDED.node_id, error = EXCLUDED.error`,
				set.Firewall, set.NodeID, now, set.Error); err != nil {
				return res, err
			}
			continue
		}
		n, fresh, conflicts, err := s.storeNetSet(ctx, set, nodes, now)
		if err != nil {
			return res, err
		}
		res.Devices += n
		res.New += fresh
		res.Conflicts += conflicts
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM mon_net_devices WHERE NOT known AND last_seen < $1`, now.Add(-netForget)); err != nil {
		return res, err
	}
	return res, nil
}

// NetSweep is the last ping sweep of one network: when, by which proxy,
// how many addresses answered, or why it failed.
type NetSweep struct {
	CIDR      string    `json:"cidr"`
	At        time.Time `json:"at"`
	Proxy     string    `json:"proxy"`
	Alive     int       `json:"alive"`
	Addresses []string  `json:"addresses"`
	Error     string    `json:"error"`
}

const netSweepsKey = "netdisc_sweeps"

// sweep asks a proxy to ping every address of an IPv4 network.
func (s *Service) sweep(ctx context.Context, cidr string) NetSweep {
	out := NetSweep{CIDR: cidr, At: time.Now().UTC(), Addresses: []string{}}
	nc := s.conn()
	if nc == nil {
		out.Error = "geen proxy bereikbaar"
		return out
	}
	data, _ := json.Marshal(CheckRequest{Key: "net.sweep[" + cidr + "]", Timeout: 30})
	c, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	msg, err := nc.RequestWithContext(c, s.anyProxy(c, SubjectCheck, SubjectCheckAny), data)
	if err != nil {
		out.Error = "geen proxy bereikbaar"
		if !errors.Is(err, nats.ErrNoResponders) {
			out.Error += ": " + err.Error()
		}
		return out
	}
	var r CheckResult
	if err := json.Unmarshal(msg.Data, &r); err != nil {
		out.Error = err.Error()
		return out
	}
	out.Proxy = r.Proxy
	if r.Error != "" {
		out.Error = r.Error
		return out
	}
	for _, a := range strings.Split(r.Value, ",") {
		if a = strings.TrimSpace(a); a != "" {
			out.Addresses = append(out.Addresses, a)
		}
	}
	out.Alive = len(out.Addresses)
	return out
}

// lastSweeps reads the last sweep of each network.
func (s *Service) lastSweeps(ctx context.Context) ([]NetSweep, error) {
	out := []NetSweep{}
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT value FROM mon_settings WHERE key = $1`, netSweepsKey).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	unjs(raw, &out)
	return out, nil
}

// nodeAddresses maps the address of every ClusterForge node to its id, to
// link and accept the devices that are nodes.
func (s *Service) nodeAddresses(ctx context.Context) (map[string]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, host(primary_ip) FROM nodes WHERE primary_ip IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]uuid.UUID{}
	for rows.Next() {
		var id uuid.UUID
		var a string
		if rows.Scan(&id, &a) == nil {
			out[a] = id
		}
	}
	return out, rows.Err()
}

type netRow struct {
	mac, iface, ip, cidr, vendor, hostname string
	vlan                                   *int
	sources                                []string
}

// mergeNetSet folds the entries of one firewall into one row per MAC and
// interface, and finds the IP conflicts in the ARP and NDP tables. Pure.
func mergeNetSet(set NetSet) ([]netRow, []NetConflict) {
	own := map[string]bool{}
	for _, m := range set.Own {
		own[m] = true
	}
	type key struct{ mac, iface string }
	rows := map[key]*netRow{}
	var order []key
	byIP := map[[2]string]map[string]bool{}
	prio := map[string]int{"arp": 3, "ndp": 2, "lease": 1}
	ipPrio := map[key]int{}
	for _, e := range set.Devices {
		if e.MAC == "" || own[e.MAC] || e.Permanent {
			continue
		}
		iface := e.Interface
		if iface == "" {
			iface = ifaceOf(set.Nets, e.IP)
		}
		k := key{e.MAC, iface}
		r, ok := rows[k]
		if !ok {
			r = &netRow{mac: e.MAC, iface: iface}
			rows[k] = r
			order = append(order, k)
		}
		// IPv4 from the ARP table first; IPv6 only when there is no IPv4.
		p := prio[e.Source]
		if strings.Contains(e.IP, ".") {
			p += 10
		}
		if p > ipPrio[k] {
			ipPrio[k] = p
			r.ip = e.IP
		}
		if e.Vendor != "" && r.vendor == "" {
			r.vendor = e.Vendor
		}
		if e.Hostname != "" && (r.hostname == "" || e.Source == "lease") {
			r.hostname = e.Hostname
		}
		if !slices.Contains(r.sources, e.Source) {
			r.sources = append(r.sources, e.Source)
		}
		if e.Source == "arp" || e.Source == "ndp" {
			ik := [2]string{iface, e.IP}
			if byIP[ik] == nil {
				byIP[ik] = map[string]bool{}
			}
			byIP[ik][e.MAC] = true
		}
	}
	out := make([]netRow, 0, len(order))
	for _, k := range order {
		r := rows[k]
		sort.Strings(r.sources)
		if n := netOf(set.Nets, r.ip, r.iface); n != nil {
			r.cidr, r.vlan = n.CIDR, n.VLAN
		}
		out = append(out, *r)
	}
	conflicts := []NetConflict{}
	for ik, macs := range byIP {
		if len(macs) < 2 {
			continue
		}
		c := NetConflict{Interface: ik[0], IP: ik[1]}
		for m := range macs {
			c.MACs = append(c.MACs, m)
		}
		sort.Strings(c.MACs)
		conflicts = append(conflicts, c)
	}
	sort.Slice(conflicts, func(i, j int) bool { return conflicts[i].IP < conflicts[j].IP })
	return out, conflicts
}

func ifaceOf(nets []NetNet, ip string) string {
	if n := netOf(nets, ip, ""); n != nil {
		return n.Interface
	}
	return ""
}

// netOf is the network that holds ip, preferring one on iface.
func netOf(nets []NetNet, ip, iface string) *NetNet {
	a := net.ParseIP(ip)
	var best *NetNet
	for i := range nets {
		_, n, err := net.ParseCIDR(nets[i].CIDR)
		if err != nil || a == nil || !n.Contains(a) {
			continue
		}
		if nets[i].Interface == iface {
			return &nets[i]
		}
		if best == nil {
			best = &nets[i]
		}
	}
	if best == nil && iface != "" {
		for i := range nets {
			if nets[i].Interface == iface {
				return &nets[i]
			}
		}
	}
	return best
}

// storeNetSet writes the devices of one firewall. The first scan of a
// firewall is the baseline: everything it finds is known. A device at the
// address of a ClusterForge node is linked to it and known.
func (s *Service) storeNetSet(ctx context.Context, set NetSet, nodes map[string]uuid.UUID, now time.Time) (int, int, int, error) {
	rows, conflicts := mergeNetSet(set)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var first bool
	if err := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM mon_net_scans WHERE firewall = $1 AND error = '')`, set.Firewall).Scan(&first); err != nil {
		return 0, 0, 0, err
	}
	fresh := 0
	for _, r := range rows {
		var node *uuid.UUID
		if id, ok := nodes[r.ip]; ok {
			node = &id
		}
		var inserted bool
		err := tx.QueryRow(ctx, `INSERT INTO mon_net_devices (firewall, mac, interface, ip, vlan, cidr, vendor, hostname, sources, first_seen, last_seen, known, node_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10, $11, $12)
			ON CONFLICT (firewall, mac, interface) DO UPDATE SET
				ip = EXCLUDED.ip, vlan = EXCLUDED.vlan, cidr = EXCLUDED.cidr,
				vendor = CASE WHEN EXCLUDED.vendor <> '' THEN EXCLUDED.vendor ELSE mon_net_devices.vendor END,
				hostname = CASE WHEN EXCLUDED.hostname <> '' THEN EXCLUDED.hostname ELSE mon_net_devices.hostname END,
				sources = (SELECT array_agg(DISTINCT x ORDER BY x) FROM unnest(mon_net_devices.sources || EXCLUDED.sources) x),
				last_seen = EXCLUDED.last_seen,
				node_id = coalesce(mon_net_devices.node_id, EXCLUDED.node_id),
				known = mon_net_devices.known OR EXCLUDED.node_id IS NOT NULL
			RETURNING xmax = 0`,
			set.Firewall, r.mac, r.iface, r.ip, r.vlan, r.cidr, r.vendor, r.hostname, r.sources, now, first || node != nil, node).Scan(&inserted)
		if err != nil {
			return 0, 0, 0, err
		}
		if inserted && !first && node == nil {
			fresh++
		}
	}
	nets := set.Nets
	if nets == nil {
		nets = []NetNet{}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO mon_net_scans (firewall, node_id, scanned_at, devices, conflicts, nets, error)
		VALUES ($1, $2, $3, $4, $5, $6, '')
		ON CONFLICT (firewall) DO UPDATE SET node_id = EXCLUDED.node_id, scanned_at = EXCLUDED.scanned_at,
			devices = EXCLUDED.devices, conflicts = EXCLUDED.conflicts, nets = EXCLUDED.nets, error = ''`,
		set.Firewall, set.NodeID, now, len(rows), js(conflicts), js(nets)); err != nil {
		return 0, 0, 0, err
	}
	return len(rows), fresh, len(conflicts), tx.Commit(ctx)
}

// --- built-in items ------------------------------------------------------

// netFirewalls are the firewalls an item of h covers: those read through
// the node of h or a node of its cluster; all for a host without a node.
func (r *builtinRun) netFirewalls(h *engHost) ([]string, error) {
	rows, err := r.s.pool.Query(r.ctx, `SELECT s.firewall FROM mon_net_scans s LEFT JOIN nodes n ON n.id = s.node_id
		WHERE $1::uuid IS NULL OR s.node_id = $1 OR ($2::uuid IS NOT NULL AND n.cluster_id = $2)`, h.nodeID, h.clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var f string
		if rows.Scan(&f) == nil {
			out = append(out, f)
		}
	}
	return out, rows.Err()
}

func hoursParam(params []string, def int) (time.Duration, error) {
	if len(params) == 0 || params[0] == "" {
		return time.Duration(def) * time.Hour, nil
	}
	n, err := strconv.Atoi(params[0])
	if err != nil || n < 1 || n > 24*30 {
		return 0, errors.New("uren moet tussen 1 en 720 liggen")
	}
	return time.Duration(n) * time.Hour, nil
}

// netUnknown lists the unknown devices seen in the window.
func (r *builtinRun) netUnknown(h *engHost, params []string) ([]NetDevice, error) {
	d, err := hoursParam(params, 24)
	if err != nil {
		return nil, err
	}
	fws, err := r.netFirewalls(h)
	if err != nil {
		return nil, err
	}
	return r.s.netDevices(r.ctx, "NOT d.known AND d.firewall = ANY($1) AND d.last_seen >= $2", fws, r.now.Add(-d))
}

func netUnknownCount(moved bool) builtinFunc {
	return func(r *builtinRun, h *engHost, params []string) (string, error) {
		ds, err := r.netUnknown(h, params)
		if err != nil {
			return "", err
		}
		n := 0
		for _, d := range ds {
			if d.Moved == moved {
				n++
			}
		}
		return strconv.Itoa(n), nil
	}
}

func netUnknownList(r *builtinRun, h *engHost, params []string) (string, error) {
	ds, err := r.netUnknown(h, params)
	if err != nil {
		return "", err
	}
	var parts []string
	for _, d := range ds {
		p := d.MAC + " " + cmp.Or(d.IP, "?")
		if d.Vendor != "" {
			p += " " + d.Vendor
		}
		if d.Hostname != "" {
			p += " (" + d.Hostname + ")"
		}
		if d.Moved {
			p += " [" + fmt.Sprintf("ander VLAN: %s", d.Interface) + "]"
		}
		parts = append(parts, p)
		if len(parts) == 20 {
			parts = append(parts, fmt.Sprintf("... en nog %d", len(ds)-20))
			break
		}
	}
	return strings.Join(parts, "; "), nil
}

func netConflicts(list bool) builtinFunc {
	return func(r *builtinRun, h *engHost, _ []string) (string, error) {
		fws, err := r.netFirewalls(h)
		if err != nil {
			return "", err
		}
		rows, err := r.s.pool.Query(r.ctx, `SELECT conflicts FROM mon_net_scans WHERE firewall = ANY($1) AND error = ''`, fws)
		if err != nil {
			return "", err
		}
		defer rows.Close()
		var all []NetConflict
		for rows.Next() {
			var raw []byte
			if rows.Scan(&raw) == nil {
				var cs []NetConflict
				unjs(raw, &cs)
				all = append(all, cs...)
			}
		}
		if err := rows.Err(); err != nil {
			return "", err
		}
		if !list {
			return strconv.Itoa(len(all)), nil
		}
		var parts []string
		for _, c := range all {
			parts = append(parts, c.IP+": "+strings.Join(c.MACs, ", "))
		}
		return strings.Join(parts, "; "), nil
	}
}

func netDevicesOnline(r *builtinRun, h *engHost, _ []string) (string, error) {
	fws, err := r.netFirewalls(h)
	if err != nil {
		return "", err
	}
	var n int
	err = r.s.pool.QueryRow(r.ctx, `SELECT count(*) FROM mon_net_devices d JOIN mon_net_scans s ON s.firewall = d.firewall
		WHERE d.firewall = ANY($1) AND d.last_seen >= s.scanned_at - interval '1 second'`, fws).Scan(&n)
	return strconv.Itoa(n), err
}

func netScanAge(r *builtinRun, h *engHost, _ []string) (string, error) {
	fws, err := r.netFirewalls(h)
	if err != nil {
		return "", err
	}
	if len(fws) == 0 {
		return "", errors.New("nog geen scan van een firewall voor deze host")
	}
	var at time.Time
	if err := r.s.pool.QueryRow(r.ctx, `SELECT min(scanned_at) FROM mon_net_scans WHERE firewall = ANY($1) AND error = ''`, fws).Scan(&at); err != nil || at.IsZero() {
		return "-1", nil //nolint:nilerr // no successful scan yet
	}
	return strconv.Itoa(int(r.now.Sub(at).Seconds())), nil
}

func init() {
	const g = "network-discovery"
	addBuiltin("net.unknown", "net.unknown[<uren>]", g, "Onbekende apparaten die de firewalls van deze host zagen in de laatste uren (standaard 24)", "", "unsigned", netUnknownCount(false))
	addBuiltin("net.moved", "net.moved[<uren>]", g, "Bekende apparaten die opdoken in een ander VLAN", "", "unsigned", netUnknownCount(true))
	addBuiltin("net.unknown.list", "net.unknown.list[<uren>]", g, "MAC, IP, fabrikant en naam van de onbekende apparaten", "", "text", netUnknownList)
	addBuiltin("net.ip.conflicts", "net.ip.conflicts", g, "IP-adressen met meer dan één MAC-adres in de laatste scan", "", "unsigned", netConflicts(false))
	addBuiltin("net.ip.conflicts.list", "net.ip.conflicts.list", g, "De IP-conflicten met hun MAC-adressen", "", "text", netConflicts(true))
	addBuiltin("net.devices", "net.devices", g, "Apparaten in de laatste scan", "", "unsigned", netDevicesOnline)
	addBuiltin("net.scan.age", "net.scan.age", g, "Seconden sinds de laatste geslaagde scan; -1 nog nooit", "s", "unsigned", netScanAge)
}

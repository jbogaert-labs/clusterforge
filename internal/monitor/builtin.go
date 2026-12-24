package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/metrics"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Built-in items (step 7 of the monitoring plan) are answered from what
// ClusterForge already knows: the node_exporter metrics the agents send to
// VictoriaMetrics, the heartbeat and facts of every agent, the Proxmox VE
// inventory and, through a hook, the Proxmox Backup Servers. Nothing extra
// runs on the hosts.
//
// The agent keys use the Zabbix names, so an item of type "agent" in an
// imported Zabbix template is answered here too when the host is checked
// by ClusterForge (mode cf or both): an imported "Linux by Zabbix agent"
// keeps working after Zabbix is gone.

// BuiltinKey describes one built-in key for the item form and the docs.
type BuiltinKey struct {
	Key         string `json:"key"`
	Group       string `json:"group"`
	Description string `json:"description"`
	Units       string `json:"units"`
	ValueType   string `json:"value_type"`
}

type builtinFunc func(r *builtinRun, h *engHost, params []string) (string, error)

type builtinDef struct {
	BuiltinKey
	fn builtinFunc
}

var builtins = map[string]builtinDef{}

func addBuiltin(name, display, group, desc, units, vt string, fn builtinFunc) {
	builtins[name] = builtinDef{BuiltinKey{Key: display, Group: group, Description: desc, Units: units, ValueType: vt}, fn}
}

// BuiltinKeys lists the built-in keys, by group and key.
func BuiltinKeys() []BuiltinKey {
	out := make([]BuiltinKey, 0, len(builtins))
	for _, b := range builtins {
		out = append(out, b.BuiltinKey)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// isBuiltin says whether ClusterForge answers this item itself: type
// builtin, or a Zabbix agent key that has a built-in equivalent.
func isBuiltin(typ, key string) bool {
	if typ != "builtin" && typ != "agent" {
		return false
	}
	name, _ := ParseKey(key)
	b, ok := builtins[name]
	if !ok {
		return false
	}
	return typ == "builtin" || b.Group == "agent"
}

// PBSStatus is what the monitoring reads of one Proxmox Backup Server.
type PBSStatus struct {
	Datastores map[string]PBSDatastore
	// FailedTasks are the tasks that failed in the last 24 hours.
	FailedTasks int
}

// PBSDatastore is the usage of one datastore.
type PBSDatastore struct {
	Used, Total int64
	// FullAt is when it is estimated full (unix); 0 unknown, -1 never.
	FullAt int64
}

// SetMetrics gives the VictoriaMetrics client for the agent keys.
func (s *Service) SetMetrics(c *metrics.Client) { s.metrics = c }

// SetPBS gives the reader for the pbs.* keys (internal/pbs, via main).
func (s *Service) SetPBS(f func(ctx context.Context, node uuid.UUID) (PBSStatus, error)) { s.pbs = f }

// builtinRun answers built-in keys during one tick; every source is read
// at most once.
type builtinRun struct {
	s   *Service
	ctx context.Context
	now time.Time
	// cfg is the configuration of the round, when the engine runs it.
	cfg *engConfig

	mu    sync.Mutex
	prom  map[string]promResult
	nodes map[uuid.UUID]*nodeInfo
	// factsCache holds the facts of the nodes, factsAt when the server
	// received them (builtin_facts.go).
	factsCache map[uuid.UUID]*protocol.Facts
	factsAt    map[uuid.UUID]time.Time
	pve        *pveData
	pbs        map[uuid.UUID]pbsResult
	errs       map[string]error
	// opn holds the OPNsense and Proxmox API answers of the round
	// (builtin_infra.go).
	opn map[string]apiResult

	logs map[string]logsCount

	proxies []Proxy

	vipCache map[uuid.UUID]*clusterVIPs

	// temps holds the temperature sensors per node (builtin_temp.go).
	temps     map[string][]tempSensor
	tempsDone bool

	// oom holds the OOM kills of the last oomMinutes (builtin_oom.go).
	oom        []oomKill
	oomMinutes int

	// disks holds the disks per node as they were last read
	// (builtin_disks.go).
	disks     map[uuid.UUID][]nodeDisk
	disksDone bool

	certsDone, backupsDone bool
	dumps                  []DBDump
	dumpsDone              bool
	dbVIPs                 map[uuid.UUID]string // per cluster, "" without one
	certsList              []CertInfo
	backupList             []backupRow
}

type promResult struct {
	v   map[string]float64
	err error
}

type pbsResult struct {
	st  PBSStatus
	err error
}

type nodeInfo struct {
	hostname  string
	heartbeat *time.Time
	version   string
	failed    []string
	opnsense  *protocol.OPNsenseFacts
	vmid      *int32
	proxmoxID *uuid.UUID
	// clockOffset is the clock of the node minus that of this server, as
	// measured at its last heartbeat.
	clockOffset time.Duration
}

// sharesKernel says whether the node runs on the kernel of its host, and
// so shows the load and the clock of that host: a container. WSL counts as
// a container elsewhere, but it runs a kernel of its own.
func sharesKernel(f *protocol.Facts) bool {
	return inContainer(f) && f.Virtualization != "wsl"
}

type pveResource struct {
	conn    uuid.UUID
	typ     string
	node    string
	vmid    *int32
	name    string
	status  string
	data    map[string]any
	synced  time.Time
	storage string
}

type pveData struct {
	resources []pveResource
	lastSync  map[uuid.UUID]*time.Time
	failed    []time.Time
}

func (s *Service) newBuiltinRun(ctx context.Context, now time.Time) *builtinRun {
	return &builtinRun{s: s, ctx: ctx, now: now, prom: map[string]promResult{}, pbs: map[uuid.UUID]pbsResult{}, errs: map[string]error{}}
}

// value answers one key for one host.
func (r *builtinRun) value(h *engHost, key string) (string, error) {
	name, params := ParseKey(key)
	b, ok := builtins[name]
	if !ok {
		return "", fmt.Errorf("onbekende ingebouwde sleutel %s", name)
	}
	return b.fn(r, h, params)
}

// notApplicable is why an item has no meaning on a host: a container without
// temperature sensors, a file system without inodes. The item gets no value
// and does not count as an error.
type notApplicable string

func (e notApplicable) Error() string { return string(e) }

// naReason gives why the item of err does not apply, or "" for a real error.
func naReason(err error) string {
	var na notApplicable
	if errors.As(err, &na) {
		return string(na)
	}
	return ""
}

// errNoSample: VictoriaMetrics has no recent measurement for the node.
var errNoSample = errors.New("geen meetwaarde van de agent")

var errNoAgent = errors.New("deze host heeft geen ClusterForge-agent")

func param(p []string, i int) string {
	if i < len(p) {
		return strings.TrimSpace(p[i])
	}
	return ""
}

// --- node_exporter metrics ------------------------------------------------------

// promValue runs an expression grouped by node_id (once per tick) and
// gives the value of one node.
func (r *builtinRun) promValue(h *engHost, expr string) (string, error) {
	if h.nodeID == nil {
		return "", errNoAgent
	}
	if r.s.metrics == nil || !r.s.metrics.Enabled() {
		return "", errors.New("VictoriaMetrics is niet ingesteld")
	}
	r.mu.Lock()
	res, ok := r.prom[expr]
	r.mu.Unlock()
	if !ok {
		ctx, cancel := context.WithTimeout(r.ctx, 15*time.Second)
		samples, err := r.s.metrics.Instant(ctx, expr, r.now)
		cancel()
		res = promResult{v: map[string]float64{}, err: err}
		for _, sm := range samples {
			res.v[sm.Labels["node_id"]] = sm.Value
		}
		r.mu.Lock()
		r.prom[expr] = res
		r.mu.Unlock()
	}
	if res.err != nil {
		return "", res.err
	}
	v, ok := res.v[h.nodeID.String()]
	if !ok {
		return "", errNoSample
	}
	return formatFloat(v), nil
}

// measured says whether the agent of h sends measurements now. Only then
// does a missing measurement say something about the item.
func (r *builtinRun) measured(h *engHost) bool {
	_, err := r.promValue(h, `max by (node_id) (node_load1)`)
	return err == nil
}

// promObject is promValue for a part of a node, such as a file system or an
// interface. Without a measurement, why says whether the item does not apply;
// it gives nil when the measurement should be there.
func (r *builtinRun) promObject(h *engHost, expr string, why func() error) (string, error) {
	v, err := r.promValue(h, expr)
	if errors.Is(err, errNoSample) && r.measured(h) {
		if na := why(); na != nil {
			return "", na
		}
	}
	return v, err
}

// fsGone says whether the agent no longer sees a file system on mount.
func (r *builtinRun) fsGone(h *engHost, mount string) error {
	f, err := r.facts(h)
	if err != nil {
		return nil
	}
	for _, fs := range f.Filesystems {
		if fs.Mount == mount {
			return nil
		}
	}
	return notApplicable("dit koppelpunt is er niet op deze node")
}

// ifGone says whether an interface is gone, or is one the agent does not
// measure (the virtual ports of guests).
func (r *builtinRun) ifGone(h *engHost, name string) error {
	f, err := r.facts(h)
	if err != nil {
		return nil
	}
	for _, i := range f.Interfaces {
		if i.Name == name {
			if guestPort.MatchString(name) {
				return notApplicable("de agent meet geen poorten van gasten")
			}
			return nil
		}
	}
	return notApplicable("deze interface is er niet op deze node")
}

func formatFloat(v float64) string {
	if v == float64(int64(v)) && v < 1e15 && v > -1e15 {
		return strconv.FormatInt(int64(v), 10)
	}
	return strconv.FormatFloat(v, 'f', 4, 64)
}

var labelSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@-]*$`)

// label gives a PromQL label matcher, or an error for a value that does
// not look like a mount point or device.
func label(name, value string) (string, error) {
	if !labelSafe.MatchString(value) {
		return "", fmt.Errorf("ongeldige waarde %q", value)
	}
	return name + `="` + value + `"`, nil
}

const rateWindow = "[2m]"

func prom(expr string) builtinFunc {
	return func(r *builtinRun, h *engHost, _ []string) (string, error) { return r.promValue(h, expr) }
}

func cpuUtil(r *builtinRun, h *engHost, p []string) (string, error) {
	mode := param(p, 1)
	// Without a mode the total (100 - idle): what the CPU utilization item
	// of the Zabbix Linux templates shows after its preprocessing.
	if mode == "" {
		return r.promValue(h, `100 * (1 - avg by (node_id) (rate(node_cpu_seconds_total{mode="idle"}`+rateWindow+`)))`)
	}
	m, err := label("mode", mode)
	if err != nil {
		return "", err
	}
	return r.promValue(h, `100 * avg by (node_id) (rate(node_cpu_seconds_total{`+m+`}`+rateWindow+`))`)
}

func cpuLoad(r *builtinRun, h *engHost, p []string) (string, error) {
	metric := map[string]string{"": "node_load1", "avg1": "node_load1", "avg5": "node_load5", "avg15": "node_load15"}[param(p, 1)]
	if metric == "" {
		return "", fmt.Errorf("onbekende modus %q (avg1, avg5, avg15)", param(p, 1))
	}
	switch param(p, 0) {
	case "", "all":
		return r.promValue(h, `max by (node_id) (`+metric+`)`)
	case "percpu":
		// A container sees the load of its host and the CPUs of its own
		// limit: dividing the one by the other says nothing.
		if f, err := r.facts(h); err == nil && sharesKernel(f) {
			return "", notApplicable("een container ziet de load van zijn host: de host meldt ze zelf")
		}
		return r.promValue(h, `max by (node_id) (`+metric+`) / count by (node_id) (node_cpu_seconds_total{mode="idle"})`)
	}
	return "", fmt.Errorf("onbekende cpu %q (all, percpu)", param(p, 0))
}

func memSize(r *builtinRun, h *engHost, p []string) (string, error) {
	total, avail := `max by (node_id) (node_memory_MemTotal_bytes)`, `max by (node_id) (node_memory_MemAvailable_bytes)`
	switch param(p, 0) {
	case "", "total":
		return r.promValue(h, total)
	case "available":
		return r.promValue(h, avail)
	case "pavailable":
		return r.promValue(h, `100 * `+avail+` / `+total)
	case "used":
		return r.promValue(h, total+` - `+avail)
	case "pused":
		return r.promValue(h, `100 * (1 - `+avail+` / `+total+`)`)
	}
	return "", fmt.Errorf("onbekende modus %q", param(p, 0))
}

func swapSize(r *builtinRun, h *engHost, p []string) (string, error) {
	total, free := `max by (node_id) (node_memory_SwapTotal_bytes)`, `max by (node_id) (node_memory_SwapFree_bytes)`
	none := func() error {
		if v, err := r.promValue(h, total); err != nil || v != "0" {
			return nil
		}
		return notApplicable("deze node heeft geen swap")
	}
	switch param(p, 1) {
	case "", "free":
		return r.promValue(h, free)
	case "total":
		return r.promValue(h, total)
	case "used":
		return r.promValue(h, total+` - `+free)
	case "pfree":
		return r.promObject(h, `100 * `+free+` / (`+total+` > 0)`, none)
	case "pused":
		return r.promObject(h, `100 * (1 - `+free+` / (`+total+` > 0))`, none)
	}
	return "", fmt.Errorf("onbekende modus %q", param(p, 1))
}

func fsSize(r *builtinRun, h *engHost, p []string) (string, error) {
	m, err := label("mountpoint", param(p, 0))
	if err != nil || param(p, 0) == "" {
		return "", errors.New("vfs.fs.size heeft een koppelpunt nodig: vfs.fs.size[/,pused]")
	}
	size := `max by (node_id) (node_filesystem_size_bytes{` + m + `})`
	free := `max by (node_id) (node_filesystem_free_bytes{` + m + `})`
	avail := `max by (node_id) (node_filesystem_avail_bytes{` + m + `})`
	// pused as df shows it: what root reserves does not count as free.
	pused := `100 * (` + size + ` - ` + free + `) / (` + size + ` - ` + free + ` + ` + avail + `)`
	gone := func() error { return r.fsGone(h, param(p, 0)) }
	switch param(p, 1) {
	case "", "total":
		return r.promObject(h, size, gone)
	case "free":
		return r.promObject(h, avail, gone)
	case "used":
		return r.promObject(h, size+` - `+free, gone)
	case "pused":
		return r.promObject(h, pused, gone)
	case "pfree":
		return r.promObject(h, `100 - `+pused, gone)
	}
	return "", fmt.Errorf("onbekende modus %q", param(p, 1))
}

func fsInode(r *builtinRun, h *engHost, p []string) (string, error) {
	m, err := label("mountpoint", param(p, 0))
	if err != nil || param(p, 0) == "" {
		return "", errors.New("vfs.fs.inode heeft een koppelpunt nodig: vfs.fs.inode[/,pfree]")
	}
	total := `max by (node_id) (node_filesystem_files{` + m + `})`
	free := `max by (node_id) (node_filesystem_files_free{` + m + `})`
	none := func() error {
		if gone := r.fsGone(h, param(p, 0)); gone != nil {
			return gone
		}
		// The size is there, so the file system is measured.
		if _, err := r.promValue(h, `max by (node_id) (node_filesystem_size_bytes{`+m+`})`); err != nil {
			return nil
		}
		return notApplicable("de agent meldt geen inodes voor dit bestandssysteem: het type kent geen vast aantal, of de agent is ouder dan protocol 75")
	}
	switch param(p, 1) {
	case "", "total":
		return r.promObject(h, total, none)
	case "free":
		return r.promObject(h, free, none)
	case "used":
		return r.promObject(h, total+` - `+free, none)
	case "pfree":
		return r.promObject(h, `100 * `+free+` / (`+total+` > 0)`, none)
	case "pused":
		return r.promObject(h, `100 * (1 - `+free+` / (`+total+` > 0))`, none)
	}
	return "", fmt.Errorf("onbekende modus %q", param(p, 1))
}

// fsReadOnly says how a file system is mounted: 0 writable, 1 read-only,
// and 2 read-only while it still was writable in the last day. The last
// one is what the kernel does to a file system after an error on its disk
// (errors=remount-ro); a file system that never was writable in that day
// is one somebody mounted that way.
//
// The day is counted in the measurements of the file system itself and
// not in the values of this item: the answer is the same after a restart
// of the server, and a fault that started while the server was away is
// still told apart from a file system that was always read-only.
func fsReadOnly(r *builtinRun, h *engHost, p []string) (string, error) {
	m, err := label("mountpoint", param(p, 0))
	if err != nil || param(p, 0) == "" {
		return "", errors.New("cf.fs.readonly heeft een koppelpunt nodig: cf.fs.readonly[/]")
	}
	ro := `node_filesystem_readonly{` + m + `}`
	none := func() error {
		if gone := r.fsGone(h, param(p, 0)); gone != nil {
			return gone
		}
		// The size is there, so the file system is measured.
		if _, err := r.promValue(h, `max by (node_id) (node_filesystem_size_bytes{`+m+`})`); err != nil {
			return nil
		}
		return notApplicable("de agent meldt niet of dit bestandssysteem alleen-lezen is: werk de agent op deze node bij")
	}
	// Per device: another file system on the same mount point starts its
	// own day.
	return r.promObject(h, `max by (node_id) (`+ro+` * (2 - min_over_time(`+ro+`[1d])))`, none)
}

// netIf gives traffic per second; bytes are given as bits per second, as
// a Zabbix template shows them after its preprocessing.
func netIf(dir string) builtinFunc {
	return func(r *builtinRun, h *engHost, p []string) (string, error) {
		d, err := label("device", param(p, 0))
		if err != nil || param(p, 0) == "" {
			return "", errors.New("geef een interface: net.if.in[eth0]")
		}
		metric, factor := map[string]string{"": "bytes", "bytes": "bytes", "packets": "packets", "errors": "errs", "dropped": "drop"}[param(p, 1)], ""
		if metric == "" {
			return "", fmt.Errorf("onbekende modus %q", param(p, 1))
		}
		if metric == "bytes" {
			factor = "8 * "
		}
		return r.promObject(h, factor+`sum by (node_id) (rate(node_network_`+dir+`_`+metric+`_total{`+d+`}`+rateWindow+`))`,
			func() error { return r.ifGone(h, param(p, 0)) })
	}
}

func devUtil(r *builtinRun, h *engHost, p []string) (string, error) {
	sel := ""
	if dev := param(p, 0); dev != "" {
		d, err := label("device", dev)
		if err != nil {
			return "", err
		}
		sel = "{" + d + "}"
	}
	return r.promValue(h, `100 * max by (node_id) (rate(node_disk_io_time_seconds_total`+sel+rateWindow+`))`)
}

// --- agent and node state ----------------------------------------------------------

func (r *builtinRun) node(h *engHost) (*nodeInfo, error) {
	if h.nodeID == nil {
		return nil, errNoAgent
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.nodes == nil {
		if err := r.loadNodes(); err != nil {
			r.errs["nodes"] = err
		}
	}
	if err := r.errs["nodes"]; err != nil {
		return nil, err
	}
	n, ok := r.nodes[*h.nodeID]
	if !ok {
		return nil, errNoAgent
	}
	return n, nil
}

func (r *builtinRun) loadNodes() error {
	r.nodes = map[uuid.UUID]*nodeInfo{}
	rows, err := r.s.pool.Query(r.ctx, `SELECT n.id, n.hostname, s.heartbeat_at, coalesce(a.version, ''), f.facts -> 'opnsense', n.pve_vmid, n.proxmox_id,
			coalesce(s.clock_offset_ms, 0)
		FROM nodes n
		LEFT JOIN node_status s ON s.node_id = n.id
		LEFT JOIN agents a ON a.node_id = n.id AND a.revoked_at IS NULL
		LEFT JOIN node_facts f ON f.node_id = n.id`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		n := &nodeInfo{}
		var opn []byte
		var offsetMs int32
		if err := rows.Scan(&id, &n.hostname, &n.heartbeat, &n.version, &opn, &n.vmid, &n.proxmoxID, &offsetMs); err != nil {
			rows.Close()
			return err
		}
		n.clockOffset = time.Duration(offsetMs) * time.Millisecond
		if len(opn) > 0 && string(opn) != "null" {
			var f protocol.OPNsenseFacts
			if json.Unmarshal(opn, &f) == nil {
				n.opnsense = &f
			}
		}
		r.nodes[id] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = r.s.pool.Query(r.ctx, `SELECT node_id, unit FROM unit_failed ORDER BY unit`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var unit string
		if err := rows.Scan(&id, &unit); err != nil {
			return err
		}
		if n := r.nodes[id]; n != nil {
			n.failed = append(n.failed, unit)
		}
	}
	return rows.Err()
}

func agentPing(r *builtinRun, h *engHost, _ []string) (string, error) {
	n, err := r.node(h)
	if err != nil {
		return "", err
	}
	if n.heartbeat != nil && r.now.Sub(*n.heartbeat) < status.HeartbeatLate {
		return "1", nil
	}
	return "0", nil
}

// clockOffset gives how far the clock of the node is from that of this
// server, in seconds: positive when the node is ahead. The agent stamps
// every heartbeat and the server compares that with its own clock, so the
// time on the wire counts as the node being behind.
func clockOffset(r *builtinRun, h *engHost, _ []string) (string, error) {
	n, err := r.node(h)
	if err != nil {
		return "", err
	}
	if f, err := r.facts(h); err == nil && sharesKernel(f) {
		return "", notApplicable("een container heeft de klok van zijn host: de host meldt een afwijking zelf")
	}
	if n.heartbeat == nil || r.now.Sub(*n.heartbeat) >= status.HeartbeatLate {
		return "", errors.New("de agent meldt zich niet: de klok is niet te vergelijken")
	}
	return strconv.FormatFloat(n.clockOffset.Seconds(), 'f', 3, 64), nil
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func nodeField(f func(n *nodeInfo, p []string) (string, error)) builtinFunc {
	return func(r *builtinRun, h *engHost, p []string) (string, error) {
		n, err := r.node(h)
		if err != nil {
			return "", err
		}
		return f(n, p)
	}
}

func opnField(f func(o *protocol.OPNsenseFacts, p []string) (string, error)) builtinFunc {
	return nodeField(func(n *nodeInfo, p []string) (string, error) {
		if n.opnsense == nil {
			return "", errors.New("deze host is geen OPNsense-firewall met agent")
		}
		return f(n.opnsense, p)
	})
}

// --- Proxmox VE ----------------------------------------------------------------------

func (r *builtinRun) proxmox() (*pveData, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.pve != nil || r.errs["pve"] != nil {
		return r.pve, r.errs["pve"]
	}
	d := &pveData{lastSync: map[uuid.UUID]*time.Time{}}
	rows, err := r.s.pool.Query(r.ctx, `SELECT connection_id, type, pve_node, vmid, name, status, data, synced_at FROM proxmox_resources WHERE NOT template`)
	if err != nil {
		r.errs["pve"] = err
		return nil, err
	}
	for rows.Next() {
		var x pveResource
		var data []byte
		if err := rows.Scan(&x.conn, &x.typ, &x.node, &x.vmid, &x.name, &x.status, &data, &x.synced); err != nil {
			rows.Close()
			r.errs["pve"] = err
			return nil, err
		}
		_ = json.Unmarshal(data, &x.data)
		if x.typ == "storage" {
			x.storage, _ = x.data["storage"].(string)
		}
		d.resources = append(d.resources, x)
	}
	rows.Close()
	rows, err = r.s.pool.Query(r.ctx, `SELECT id, last_sync_at FROM proxmox_connections`)
	if err != nil {
		r.errs["pve"] = err
		return nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		var t *time.Time
		if err := rows.Scan(&id, &t); err != nil {
			rows.Close()
			r.errs["pve"] = err
			return nil, err
		}
		d.lastSync[id] = t
	}
	rows.Close()
	rows, err = r.s.pool.Query(r.ctx, `SELECT ended_at FROM proxmox_tasks
		WHERE ended_at > now() - interval '24 hours' AND exitstatus NOT IN ('', 'OK') AND exitstatus NOT LIKE 'WARNINGS%'`)
	if err != nil {
		r.errs["pve"] = err
		return nil, err
	}
	for rows.Next() {
		var t time.Time
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			r.errs["pve"] = err
			return nil, err
		}
		d.failed = append(d.failed, t)
	}
	rows.Close()
	r.pve = d
	return d, nil
}

func num64(v any) float64 {
	f, _ := v.(float64)
	return f
}

// pveNode finds a Proxmox node by name; without a name the host's own name.
func (r *builtinRun) pveNode(h *engHost, p []string) (*pveResource, error) {
	d, err := r.proxmox()
	if err != nil {
		return nil, err
	}
	name := param(p, 0)
	if name == "" {
		name = h.name
	}
	for i := range d.resources {
		if x := &d.resources[i]; x.typ == "node" && strings.EqualFold(x.node, name) {
			return x, nil
		}
	}
	return nil, fmt.Errorf("Proxmox-node %s niet gevonden", name)
}

// pveGuest finds a guest by VMID; without one the guest this host runs in.
// errNoGuest: without a VMID the item is about the guest of the host.
var errNoGuest = notApplicable("deze host is geen gast van Proxmox; geef een VMID, zoals pve.guest.status[101]")

func (r *builtinRun) pveGuest(h *engHost, p []string) (*pveResource, error) {
	d, err := r.proxmox()
	if err != nil {
		return nil, err
	}
	var vmid int64 = -1
	var conn *uuid.UUID
	if v := param(p, 0); v != "" {
		vmid, err = strconv.ParseInt(v, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("ongeldige VMID %q", v)
		}
	} else if n, err := r.node(h); err == nil && n.vmid != nil {
		vmid, conn = int64(*n.vmid), n.proxmoxID
	}
	if vmid < 0 {
		return nil, errNoGuest
	}
	for i := range d.resources {
		x := &d.resources[i]
		if (x.typ == "qemu" || x.typ == "lxc") && x.vmid != nil && int64(*x.vmid) == vmid && (conn == nil || x.conn == *conn) {
			return x, nil
		}
	}
	return nil, fmt.Errorf("gast %d niet gevonden", vmid)
}

func pct(used, total float64) string {
	if total <= 0 {
		return "0"
	}
	return formatFloat(100 * used / total)
}

func pveStorage(r *builtinRun, h *engHost, p []string) (string, error) {
	d, err := r.proxmox()
	if err != nil {
		return "", err
	}
	node, store := param(p, 0), param(p, 1)
	if store == "" {
		node, store = h.name, param(p, 0)
	}
	if store == "" {
		return "", errors.New("geef node en opslag: pve.storage.pused[pve1,local-zfs]")
	}
	for _, x := range d.resources {
		if x.typ == "storage" && x.storage == store && strings.EqualFold(x.node, node) {
			return pct(num64(x.data["disk"]), num64(x.data["maxdisk"])), nil
		}
	}
	return "", fmt.Errorf("opslag %s op %s niet gevonden", store, node)
}

// --- Proxmox Backup Server -------------------------------------------------------------

func (r *builtinRun) pbsStatus(h *engHost) (PBSStatus, error) {
	if h.nodeID == nil {
		return PBSStatus{}, errNoAgent
	}
	if r.s.pbs == nil {
		return PBSStatus{}, errors.New("PBS-gegevens niet beschikbaar")
	}
	r.mu.Lock()
	res, ok := r.pbs[*h.nodeID]
	r.mu.Unlock()
	if !ok {
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		res.st, res.err = r.s.pbs(ctx, *h.nodeID)
		cancel()
		r.mu.Lock()
		r.pbs[*h.nodeID] = res
		r.mu.Unlock()
	}
	return res.st, res.err
}

func pbsStore(f func(r *builtinRun, d PBSDatastore) string) builtinFunc {
	return func(r *builtinRun, h *engHost, p []string) (string, error) {
		st, err := r.pbsStatus(h)
		if err != nil {
			return "", err
		}
		d, ok := st.Datastores[param(p, 0)]
		if !ok {
			return "", fmt.Errorf("datastore %q niet gevonden", param(p, 0))
		}
		return f(r, d), nil
	}
}

// --- the catalogue -------------------------------------------------------------------

func init() {
	const a, c, o, v, b = "agent", "clusterforge", "opnsense", "proxmox", "pbs"
	addBuiltin("agent.ping", "agent.ping", a, "1 als de agent zich de laatste 30 seconden meldde, anders 0", "", "unsigned", agentPing)
	addBuiltin("cf.clock.offset", "cf.clock.offset", a, "Klok van de node tegenover die van de ClusterForge-server, in seconden: positief als de node voorloopt. Gemeten bij elke heartbeat; een container deelt de klok van zijn host en heeft dit item niet", "s", "float", clockOffset)
	addBuiltin("agent.version", "agent.version", a, "Versie van de ClusterForge-agent", "", "char",
		nodeField(func(n *nodeInfo, _ []string) (string, error) { return n.version, nil }))
	addBuiltin("agent.hostname", "agent.hostname", a, "Hostnaam van de node", "", "char",
		nodeField(func(n *nodeInfo, _ []string) (string, error) { return n.hostname, nil }))
	addBuiltin("system.hostname", "system.hostname", a, "Hostnaam van de node", "", "char",
		nodeField(func(n *nodeInfo, _ []string) (string, error) { return n.hostname, nil }))
	addBuiltin("system.cpu.util", "system.cpu.util[,<modus>]", a, "CPU-gebruik in procent; met modus (iowait, steal, system, user ...) alleen die tijd", "%", "float", cpuUtil)
	addBuiltin("system.cpu.load", "system.cpu.load[<all|percpu>,<avg1|avg5|avg15>]", a, "Load; percpu deelt door het aantal CPU's en is er niet in een container, die de load van zijn host ziet", "", "float", cpuLoad)
	addBuiltin("system.cpu.num", "system.cpu.num", a, "Aantal CPU's", "", "unsigned",
		prom(`count by (node_id) (node_cpu_seconds_total{mode="idle"})`))
	addBuiltin("system.uptime", "system.uptime", a, "Tijd sinds de laatste start", "s", "unsigned",
		prom(`max by (node_id) (time() - node_boot_time_seconds)`))
	addBuiltin("vm.memory.size", "vm.memory.size[<total|available|pavailable|used|pused>]", a, "Geheugen in bytes of procent", "B", "float", memSize)
	addBuiltin("vm.memory.utilization", "vm.memory.utilization", a, "Geheugengebruik in procent", "%", "float",
		prom(`100 * (1 - max by (node_id) (node_memory_MemAvailable_bytes) / max by (node_id) (node_memory_MemTotal_bytes))`))
	addBuiltin("system.swap.size", "system.swap.size[,<free|total|used|pfree|pused>]", a, "Swap in bytes of procent", "B", "float", swapSize)
	addBuiltin("vfs.fs.size", "vfs.fs.size[<koppelpunt>,<total|free|used|pfree|pused>]", a, "Bestandssysteem; pused zoals df het toont", "B", "float", fsSize)
	addBuiltin("vfs.fs.inode", "vfs.fs.inode[<koppelpunt>,<total|free|used|pfree|pused>]", a, "Inodes van een bestandssysteem", "", "float", fsInode)
	addBuiltin("cf.fs.readonly", "cf.fs.readonly[<koppelpunt>]", a, "Of een bestandssysteem alleen-lezen is gekoppeld: 0 schrijfbaar, 1 alleen-lezen, 2 alleen-lezen terwijl het in de laatste 24 uur nog schrijfbaar was. Dat laatste doet de kernel na een fout op de schijf", "", "unsigned", fsReadOnly)
	addBuiltin("vfs.dev.util", "vfs.dev.util[<apparaat>]", a, "Hoe druk een schijf is in procent; zonder apparaat de drukste", "%", "float", devUtil)
	addBuiltin("net.if.in", "net.if.in[<interface>,<bytes|packets|errors|dropped>]", a, "Inkomend verkeer per seconde; bytes als bits per seconde", "bps", "float", netIf("receive"))
	addBuiltin("net.if.out", "net.if.out[<interface>,<bytes|packets|errors|dropped>]", a, "Uitgaand verkeer per seconde; bytes als bits per seconde", "bps", "float", netIf("transmit"))
	addBuiltin("cf.units.failed", "cf.units.failed", c, "Aantal systemd-units dat gefaald is", "", "unsigned",
		nodeField(func(n *nodeInfo, _ []string) (string, error) { return strconv.Itoa(len(n.failed)), nil }))
	addBuiltin("cf.units.failed.list", "cf.units.failed.list", c, "Namen van de gefaalde systemd-units", "", "text",
		nodeField(func(n *nodeInfo, _ []string) (string, error) { return strings.Join(n.failed, ", "), nil }))
	addBuiltin("cf.unit.failed", "cf.unit.failed[<unit>]", c, "1 als deze systemd-unit gefaald is", "", "unsigned",
		nodeField(func(n *nodeInfo, p []string) (string, error) {
			u := param(p, 0)
			if u == "" {
				return "", errors.New("geef een unit: cf.unit.failed[nginx.service]")
			}
			for _, f := range n.failed {
				if f == u || f == u+".service" {
					return "1", nil
				}
			}
			return "0", nil
		}))

	addBuiltin("opnsense.version", "opnsense.version", o, "Versie van OPNsense", "", "char",
		opnField(func(f *protocol.OPNsenseFacts, _ []string) (string, error) { return f.Version, nil }))
	addBuiltin("opnsense.carp.demotion", "opnsense.carp.demotion", o, "CARP-demotion; hoger dan 0 betekent dat de firewall zichzelf terugzet", "", "unsigned",
		opnField(func(f *protocol.OPNsenseFacts, _ []string) (string, error) { return strconv.Itoa(f.CARP.Demotion), nil }))
	addBuiltin("opnsense.carp.maintenance", "opnsense.carp.maintenance", o, "1 als de CARP-onderhoudsmodus aan staat", "", "unsigned",
		opnField(func(f *protocol.OPNsenseFacts, _ []string) (string, error) { return boolStr(f.CARP.Maintenance), nil }))
	addBuiltin("opnsense.carp.allow", "opnsense.carp.allow", o, "1 als CARP aan staat op deze firewall", "", "unsigned",
		opnField(func(f *protocol.OPNsenseFacts, _ []string) (string, error) { return boolStr(f.CARP.Allow), nil }))
	addBuiltin("opnsense.carp.masters", "opnsense.carp.masters", o, "Aantal CARP-adressen waarvoor deze firewall MASTER is", "", "unsigned",
		opnField(func(f *protocol.OPNsenseFacts, _ []string) (string, error) {
			n := 0
			for _, v := range f.VIPs {
				if v.Mode != "ipalias" && v.State == "MASTER" {
					n++
				}
			}
			return strconv.Itoa(n), nil
		}))
	addBuiltin("opnsense.carp.state", "opnsense.carp.state[<vhid>]", o, "CARP-toestand van een vhid: MASTER, BACKUP, INIT of DISABLED", "", "char",
		opnField(func(f *protocol.OPNsenseFacts, p []string) (string, error) {
			id, err := strconv.Atoi(param(p, 0))
			if err != nil {
				return "", errors.New("geef een vhid: opnsense.carp.state[1]")
			}
			for _, v := range f.VIPs {
				if v.VHID == id && v.Mode != "ipalias" {
					return v.State, nil
				}
			}
			return "", fmt.Errorf("vhid %d niet gevonden", id)
		}))
	addBuiltin("opnsense.pfsync.up", "opnsense.pfsync.up", o, "1 als pfsync loopt", "", "unsigned",
		opnField(func(f *protocol.OPNsenseFacts, _ []string) (string, error) { return boolStr(f.HA.PfsyncUp), nil }))

	addBuiltin("pve.node.status", "pve.node.status[<node>]", v, "1 als de Proxmox-node online is; zonder node de host zelf", "", "unsigned",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			x, err := r.pveNode(h, p)
			if err != nil {
				return "", err
			}
			return boolStr(x.status == "online"), nil
		})
	addBuiltin("pve.node.cpu", "pve.node.cpu[<node>]", v, "CPU-gebruik van de Proxmox-node in procent", "%", "float",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			x, err := r.pveNode(h, p)
			if err != nil {
				return "", err
			}
			return formatFloat(100 * num64(x.data["cpu"])), nil
		})
	addBuiltin("pve.node.mem.pused", "pve.node.mem.pused[<node>]", v, "Geheugengebruik van de Proxmox-node in procent", "%", "float",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			x, err := r.pveNode(h, p)
			if err != nil {
				return "", err
			}
			return pct(num64(x.data["mem"]), num64(x.data["maxmem"])), nil
		})
	addBuiltin("pve.guest.status", "pve.guest.status[<vmid>]", v, "1 als de VM of container draait; zonder VMID de gast van deze host", "", "unsigned",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			x, err := r.pveGuest(h, p)
			if err != nil {
				return "", err
			}
			return boolStr(x.status == "running"), nil
		})
	addBuiltin("pve.guest.mem.pused", "pve.guest.mem.pused[<vmid>]", v, "Geheugengebruik van de gast in procent", "%", "float",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			x, err := r.pveGuest(h, p)
			if err != nil {
				return "", err
			}
			return pct(num64(x.data["mem"]), num64(x.data["maxmem"])), nil
		})
	addBuiltin("pve.guest.cpu", "pve.guest.cpu[<vmid>]", v, "CPU-gebruik van de gast in procent van zijn eigen CPU-limiet (cores) in Proxmox", "%", "float",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			x, err := r.pveGuest(h, p)
			if err != nil {
				return "", err
			}
			// Proxmox gives cpu as a fraction of the guest's own cores.
			return formatFloat(100 * num64(x.data["cpu"])), nil
		})
	addBuiltin("pve.storage.pused", "pve.storage.pused[<node>,<opslag>]", v, "Bezetting van een Proxmox-opslag in procent", "%", "float", pveStorage)
	addBuiltin("pve.tasks.failed", "pve.tasks.failed", v, "Aantal mislukte Proxmox-taken in de laatste 24 uur", "", "unsigned",
		func(r *builtinRun, _ *engHost, _ []string) (string, error) {
			d, err := r.proxmox()
			if err != nil {
				return "", err
			}
			return strconv.Itoa(len(d.failed)), nil
		})
	addBuiltin("pve.sync.age", "pve.sync.age", v, "Seconden sinds de oudste Proxmox-verbinding laatst gelezen werd", "s", "unsigned",
		func(r *builtinRun, _ *engHost, _ []string) (string, error) {
			d, err := r.proxmox()
			if err != nil {
				return "", err
			}
			var oldest float64
			for _, t := range d.lastSync {
				age := 365 * 24 * 3600.0
				if t != nil {
					age = r.now.Sub(*t).Seconds()
				}
				oldest = max(oldest, age)
			}
			return formatFloat(float64(int64(oldest))), nil
		})

	addBuiltin("pbs.datastore.pused", "pbs.datastore.pused[<datastore>]", b, "Bezetting van een PBS-datastore in procent", "%", "float",
		pbsStore(func(_ *builtinRun, d PBSDatastore) string { return pct(float64(d.Used), float64(d.Total)) }))
	addBuiltin("pbs.datastore.full_days", "pbs.datastore.full_days[<datastore>]", b, "Dagen tot de datastore vol is volgens PBS; -1 nooit", "d", "float",
		pbsStore(func(r *builtinRun, d PBSDatastore) string {
			if d.FullAt <= 0 {
				return "-1"
			}
			return formatFloat(float64(int64(time.Unix(d.FullAt, 0).Sub(r.now).Hours() / 24)))
		}))
	addBuiltin("pbs.tasks.failed", "pbs.tasks.failed", b, "Aantal mislukte PBS-taken in de laatste 24 uur", "", "unsigned",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			st, err := r.pbsStatus(h)
			if err != nil {
				return "", err
			}
			return strconv.Itoa(st.FailedTasks), nil
		})
}

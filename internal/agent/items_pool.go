package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Items for the storage pools of this node: ZFS pools and the thin pools
// of LVM. A pool is where the disks of guests live, and it fills up in
// ways df does not show: snapshots, thin volumes that grow, metadata.
//
//	cf.pool.discovery          the pools: {#POOL} and {#POOLTYPE} (zfs, lvmthin)
//	cf.pool[<pool>,pused]      space in use in percent
//	cf.pool[<pool>,size]       size in bytes
//	cf.pool[<pool>,free]       free space in bytes
//	cf.pool[<pool>,meta]       metadata of a thin pool in use in percent
//	cf.pool[<pool>,health]     state of a ZFS pool: ONLINE, DEGRADED, FAULTED, ...
//	cf.pool[<pool>,snapshots]  space that only snapshots hold, in bytes (ZFS)
//	cf.pool[<pool>,detail]     the largest volumes and what the snapshots hold
//
// The errors and the scrub of a ZFS pool are cf.pool.zfs, in
// items_pool_health.go.
//
// A ZFS pool has the name zpool gives it (rpool), a thin pool is named
// vg/pool (pve/data). The numbers of a ZFS pool are those of its root
// dataset: what can still be written, after parity and reservations. In a
// container there are no pools: they belong to the host.
//
// The items only read; nothing is ever removed.

func init() {
	nativeItems["cf.pool.discovery"] = itemPoolDiscovery
	nativeItems["cf.pool"] = itemPool
}

const (
	poolZFS  = "zfs"
	poolThin = "lvmthin"
	// poolTop is how many volumes and snapshot holders the detail names.
	poolTop = 3
)

// storagePool is one pool with what every item needs.
type storagePool struct {
	name, kind string
	size, used uint64
	// pused is the space in use in percent.
	pused float64
	// meta is the metadata of a thin pool in use in percent.
	meta float64
	// health is the state of a ZFS pool.
	health string
}

// thinLV is a logical volume as lvs reports it.
type thinLV struct {
	vg, name, attr, pool, origin string
	size                         uint64
	data, meta                   float64
	made                         time.Time
}

// inContainer says whether the agent runs in a container, as systemd and
// LXC mark it.
func (r *itemReader) inContainer() bool {
	if b, err := os.ReadFile(r.path("/run/systemd/container")); err == nil && len(bytes.TrimSpace(b)) > 0 {
		return true
	}
	b, _ := os.ReadFile(r.path("/proc/1/environ"))
	for _, kv := range strings.Split(string(b), "\x00") {
		if v, ok := strings.CutPrefix(kv, "container="); ok && v != "" {
			return true
		}
	}
	return false
}

// missing says whether a command failed because its program is not there.
func missing(err error) bool {
	return err != nil && (errors.Is(err, exec.ErrNotFound) || strings.Contains(err.Error(), "executable file not found"))
}

// A pool that is suspended or a disk that hangs leaves zpool, zfs or lvs
// waiting in the kernel, where nothing can stop it. A command of the pool
// items therefore gets a short time of its own, so the other items of the
// node are still answered in time, and it is not started again while the
// previous call still runs: that would stack up waiting programs.
var (
	poolQuick = 5 * time.Second
	poolSlow  = 6 * time.Second
)

// commandSilent is the error of a command that did not answer within its
// time, or that still runs from an earlier request.
type commandSilent string

func (e commandSilent) Error() string { return string(e) }

// poolCall is one run of a command of the pool items. Requests that ask
// for the same command while it runs share its answer.
type poolCall struct {
	started time.Time
	// waiting counts the requests that wait for this answer.
	waiting int
	done    chan struct{}
	out     []byte
	err     error
}

var poolCalls = struct {
	sync.Mutex
	run map[string]*poolCall
}{run: map[string]*poolCall{}}

// poolExec runs a command of the pool items and waits for its answer
// until limit after its start.
func (r *itemReader) poolExec(ctx context.Context, limit time.Duration, name string, args ...string) ([]byte, error) {
	line := name + " " + strings.Join(args, " ")
	poolCalls.Lock()
	call := poolCalls.run[line]
	if call != nil && time.Since(call.started) >= limit {
		poolCalls.Unlock()
		return nil, commandSilent(name + " hangt: de vorige aanroep loopt nog")
	}
	if call == nil {
		call = &poolCall{started: time.Now(), done: make(chan struct{})}
		poolCalls.run[line] = call
		go func() {
			// The end of its time stops the program, unless the kernel
			// holds it. The request that started it may be over by then.
			c, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
			defer cancel()
			call.out, call.err = r.exec(c, name, args...)
			poolCalls.Lock()
			delete(poolCalls.run, line)
			poolCalls.Unlock()
			close(call.done)
		}()
	}
	call.waiting++
	poolCalls.Unlock()
	wait := time.NewTimer(limit - time.Since(call.started))
	defer wait.Stop()
	select {
	case <-call.done:
		return call.out, call.err
	case <-ctx.Done():
	case <-wait.C:
	}
	// An answer that came in at the last moment still counts.
	select {
	case <-call.done:
		return call.out, call.err
	default:
		return nil, commandSilent(name + " antwoordt niet binnen " + limit.String())
	}
}

// storagePools lists the pools of this node, once per request. The error
// is of a kind of pool that could not be read; the pools of the other
// kind are still there.
func (r *itemReader) storagePools(ctx context.Context) ([]storagePool, error) {
	r.poolOnce.Do(func() {
		if r.inContainer() {
			return
		}
		var errs []string
		// Without the module there is no ZFS here, whatever is installed.
		if _, err := os.Stat(r.path("/sys/module/zfs")); err == nil {
			if list, err := r.zfsPools(ctx); err != nil {
				errs = append(errs, err.Error())
			} else {
				r.pools = append(r.pools, list...)
			}
		}
		lvs, err := r.readLVs(ctx)
		if err != nil {
			errs = append(errs, err.Error())
		}
		r.poolLVs = lvs
		for _, lv := range lvs {
			// A thin pool has the type t in its attributes.
			if !strings.HasPrefix(lv.attr, "t") {
				continue
			}
			r.pools = append(r.pools, storagePool{
				name: lv.vg + "/" + lv.name, kind: poolThin, size: lv.size,
				used: uint64(float64(lv.size) * lv.data / 100), pused: lv.data, meta: lv.meta,
			})
		}
		sort.Slice(r.pools, func(i, j int) bool { return r.pools[i].name < r.pools[j].name })
		if len(errs) > 0 {
			r.poolErr = errors.New(strings.Join(errs, "; "))
		}
	})
	return r.pools, r.poolErr
}

// zfsPools reads the ZFS pools: the state from zpool, the space from the
// root dataset of each pool. The space is asked per pool and at the same
// time: a pool that is suspended can leave its command waiting, and then
// it still has its state and the other pools still have their numbers.
func (r *itemReader) zfsPools(ctx context.Context) ([]storagePool, error) {
	out, err := r.poolExec(ctx, poolQuick, "zpool", "list", "-H", "-p", "-o", "name,health")
	if missing(err) {
		return nil, nil
	}
	rows := tabRows(out, 2)
	if err != nil && len(rows) == 0 {
		return nil, errors.New("zpool list: " + failure(out, err))
	}
	list := make([]storagePool, len(rows))
	var wg sync.WaitGroup
	for i, f := range rows {
		// Without an answer about its space a pool only has its state.
		list[i] = storagePool{name: f[0], kind: poolZFS, health: f[1], pused: math.NaN()}
		wg.Add(1)
		go func(p *storagePool) {
			defer wg.Done()
			out, _ := r.poolExec(ctx, poolQuick, "zfs", "list", "-H", "-p", "-d", "0", "-o", "name,used,avail", p.name)
			for _, f := range tabRows(out, 3) {
				used, avail := parseBytes(f[1]), parseBytes(f[2])
				if f[0] != p.name || used+avail == 0 {
					continue
				}
				p.size, p.used = used+avail, used
				p.pused = 100 * float64(used) / float64(p.size)
			}
		}(&list[i])
	}
	wg.Wait()
	return list, nil
}

// tabRows gives the lines of the output of a ZFS command that have n
// fields; a warning in between has none.
func tabRows(out []byte, n int) [][]string {
	var rows [][]string
	for _, line := range strings.Split(string(out), "\n") {
		if f := strings.Split(line, "\t"); len(f) == n && f[0] != "" {
			rows = append(rows, f)
		}
	}
	return rows
}

func parseBytes(s string) uint64 {
	n, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	return n
}

// readLVs lists the logical volumes of LVM. A node without LVM has none.
func (r *itemReader) readLVs(ctx context.Context) ([]thinLV, error) {
	out, err := r.poolExec(ctx, poolQuick, "lvs", "--reportformat", "json", "--units", "b", "--nosuffix",
		"-o", "vg_name,lv_name,lv_attr,lv_size,data_percent,metadata_percent,pool_lv,origin,lv_time")
	if missing(err) {
		return nil, nil
	}
	// Warnings come before the report.
	i := bytes.IndexByte(out, '{')
	var report struct {
		Report []struct {
			LV []map[string]any `json:"lv"`
		} `json:"report"`
	}
	if i < 0 || json.NewDecoder(bytes.NewReader(out[i:])).Decode(&report) != nil {
		if err == nil && len(bytes.TrimSpace(out)) == 0 {
			return nil, nil
		}
		return nil, errors.New("lvs: " + failure(out, err))
	}
	var list []thinLV
	for _, rep := range report.Report {
		for _, row := range rep.LV {
			// Older versions write every value as text, newer ones numbers.
			text := func(k string) string {
				if v, ok := row[k]; ok && v != nil {
					return strings.TrimSpace(fmt.Sprint(v))
				}
				return ""
			}
			pct := func(k string) float64 {
				f, _ := strconv.ParseFloat(strings.ReplaceAll(text(k), ",", "."), 64)
				return f
			}
			size, _ := strconv.ParseFloat(text("lv_size"), 64)
			lv := thinLV{vg: text("vg_name"), name: text("lv_name"), attr: text("lv_attr"), pool: text("pool_lv"),
				origin: text("origin"), size: uint64(size), data: pct("data_percent"), meta: pct("metadata_percent")}
			if t, err := time.Parse("2006-01-02 15:04:05 -0700", text("lv_time")); err == nil {
				lv.made = t
			}
			if lv.vg != "" && lv.name != "" {
				list = append(list, lv)
			}
		}
	}
	return list, nil
}

func itemPoolDiscovery(ctx context.Context, r *itemReader, _ []string) (string, error) {
	pools, err := r.storagePools(ctx)
	if err != nil && len(pools) == 0 {
		return "", err
	}
	// When one kind of pool could not be read, the pools of the other
	// kind are still listed: a pool that is missing from one list keeps
	// its items on the server, and is back with the next one.
	rows := []map[string]string{}
	for _, p := range pools {
		rows = append(rows, map[string]string{"{#POOL}": p.name, "{#POOLTYPE}": p.kind})
	}
	return lldJSON(rows)
}

// storagePool gives the pool of this node with that name, as an item
// names it; the error says why there is none.
func (r *itemReader) storagePool(ctx context.Context, name string) (storagePool, error) {
	pools, err := r.storagePools(ctx)
	i := slices.IndexFunc(pools, func(x storagePool) bool { return x.name == name })
	if i >= 0 {
		return pools[i], nil
	}
	if err != nil {
		return storagePool{}, err
	}
	if r.inContainer() {
		return storagePool{}, itemNotApplicable("in een container zijn er geen opslagpools: die zijn van de host")
	}
	return storagePool{}, errors.New("geen opslagpool " + name + " op deze node")
}

func itemPool(ctx context.Context, r *itemReader, p []string) (string, error) {
	name, what := param(p, 0), param(p, 1)
	if what == "" {
		what = "pused"
	}
	if name == "" || !slices.Contains([]string{"pused", "size", "free", "meta", "health", "snapshots", "detail"}, what) {
		return "", errors.New("geef een pool en kies pused, size, free, meta, health, snapshots of detail: cf.pool[rpool,pused]")
	}
	pool, err := r.storagePool(ctx, name)
	if err != nil {
		return "", err
	}
	num := func(f float64) (string, error) {
		if math.IsNaN(f) {
			return "", errors.New("de pool " + name + " geeft geen ruimte op (toestand " + pool.health + ")")
		}
		return strconv.FormatFloat(f, 'f', 2, 64), nil
	}
	switch what {
	case "pused":
		return num(pool.pused)
	case "size":
		if math.IsNaN(pool.pused) {
			return num(pool.pused)
		}
		return strconv.FormatUint(pool.size, 10), nil
	case "free":
		if math.IsNaN(pool.pused) {
			return num(pool.pused)
		}
		return strconv.FormatUint(pool.size-pool.used, 10), nil
	case "meta":
		if pool.kind != poolThin {
			return "", itemNotApplicable("alleen een thin pool van LVM heeft aparte metadata")
		}
		return num(pool.meta)
	case "health":
		if pool.kind != poolZFS {
			return "", itemNotApplicable("alleen een ZFS-pool heeft een toestand")
		}
		return pool.health, nil
	}
	if pool.kind == poolThin {
		if what == "snapshots" {
			return "", itemNotApplicable("een thin pool houdt niet bij hoeveel ruimte alleen snapshots innemen")
		}
		return thinDetail(pool, r.poolLVs, r.now()), nil
	}
	sets, err := r.zfsDatasets(ctx, pool.name)
	if err != nil {
		return "", err
	}
	if what == "snapshots" {
		var total uint64
		for _, d := range sets {
			total += d.snaps
		}
		return strconv.FormatUint(total, 10), nil
	}
	// The count and the age of the snapshots are extra: listing them can
	// take long on a pool with very many, and the sizes say most.
	return zfsDetail(pool.name, sets, r.zfsSnapshotAges(ctx, pool.name), r.now()), nil
}

// zfsDataset is the space of one file system or volume of a pool, without
// that of the datasets below it.
type zfsDataset struct {
	name string
	// own is what the dataset itself takes; snaps the part of that which
	// only its snapshots still hold.
	own, snaps uint64
}

// zfsRead is the list of datasets of one pool, read once per request.
type zfsRead struct {
	once sync.Once
	sets []zfsDataset
	err  error
}

// zfsDatasets reads the space per dataset of a pool.
func (r *itemReader) zfsDatasets(ctx context.Context, pool string) ([]zfsDataset, error) {
	r.poolMu.Lock()
	if r.poolSets == nil {
		r.poolSets = map[string]*zfsRead{}
	}
	read := r.poolSets[pool]
	if read == nil {
		read = &zfsRead{}
		r.poolSets[pool] = read
	}
	r.poolMu.Unlock()
	read.once.Do(func() {
		out, err := r.poolExec(ctx, poolQuick, "zfs", "list", "-H", "-p", "-r", "-t", "filesystem,volume",
			"-o", "name,usedbydataset,usedbysnapshots,usedbyrefreservation", pool)
		rows := tabRows(out, 4)
		if err != nil && len(rows) == 0 {
			read.err = errors.New("zfs list: " + failure(out, err))
			return
		}
		for _, f := range rows {
			snaps := parseBytes(f[2])
			read.sets = append(read.sets, zfsDataset{name: f[0], own: parseBytes(f[1]) + snaps + parseBytes(f[3]), snaps: snaps})
		}
	})
	return read.sets, read.err
}

// snapshotAge is how many snapshots a dataset has and when the oldest
// was made.
type snapshotAge struct {
	count  int
	oldest time.Time
}

// zfsSnapshotAges counts the snapshots per dataset of a pool. Without an
// answer the result is empty: the sizes are known without it.
func (r *itemReader) zfsSnapshotAges(ctx context.Context, pool string) map[string]snapshotAge {
	out, _ := r.poolExec(ctx, poolSlow, "zfs", "list", "-H", "-p", "-r", "-t", "snapshot", "-o", "name,creation", pool)
	ages := map[string]snapshotAge{}
	for _, f := range tabRows(out, 2) {
		name, _, ok := strings.Cut(f[0], "@")
		sec, err := strconv.ParseInt(strings.TrimSpace(f[1]), 10, 64)
		if !ok || err != nil {
			continue
		}
		a := ages[name]
		a.count++
		if t := time.Unix(sec, 0); a.oldest.IsZero() || t.Before(a.oldest) {
			a.oldest = t
		}
		ages[name] = a
	}
	return ages
}

// zfsDetail names the datasets that take the most space, and those whose
// snapshots hold the most:
//
//	top: data/vm-101-disk-0 812 GiB, data/subvol-105-disk-0 210 GiB;
//	snapshots: 716 GiB (data/vm-101-disk-0 300 GiB 12× 83d, +4)
func zfsDetail(pool string, sets []zfsDataset, ages map[string]snapshotAge, now time.Time) string {
	short := func(name string) string {
		if rest, ok := strings.CutPrefix(name, pool+"/"); ok {
			return rest
		}
		return name
	}
	byOwn := slices.Clone(sets)
	sort.SliceStable(byOwn, func(i, j int) bool { return byOwn[i].own > byOwn[j].own })
	var top []string
	for _, d := range byOwn {
		if d.own == 0 || len(top) == poolTop {
			break
		}
		top = append(top, short(d.name)+" "+poolBytes(d.own))
	}
	bySnaps := slices.Clone(sets)
	sort.SliceStable(bySnaps, func(i, j int) bool { return bySnaps[i].snaps > bySnaps[j].snaps })
	var total uint64
	var held []string
	more := 0
	for _, d := range bySnaps {
		if d.snaps == 0 {
			break
		}
		total += d.snaps
		if len(held) == poolTop {
			more++
			continue
		}
		s := short(d.name) + " " + poolBytes(d.snaps)
		if a := ages[d.name]; a.count > 0 {
			s += " " + strconv.Itoa(a.count) + "× " + age(now.Sub(a.oldest))
		}
		held = append(held, s)
	}
	if more > 0 {
		held = append(held, "+"+strconv.Itoa(more))
	}
	return detailText(top, poolBytes(total), held)
}

// thinDetail does the same for a thin pool. LVM does not say how much
// space only a snapshot holds, so the snapshots are counted with the age
// of the oldest.
func thinDetail(pool storagePool, lvs []thinLV, now time.Time) string {
	type vol struct {
		name string
		used uint64
	}
	var vols []vol
	count := 0
	var oldest time.Time
	for _, lv := range lvs {
		if lv.vg+"/"+lv.pool != pool.name || lv.pool == "" {
			continue
		}
		// A snapshot is a thin volume with an origin that is not started
		// with the others (k in the attributes); Proxmox names it snap_.
		// A linked clone has an origin too and is a disk in use. What a
		// snapshot maps it shares with its origin, so it is not counted as
		// a volume of its own.
		if lv.origin != "" && (strings.HasPrefix(lv.name, "snap_") || (len(lv.attr) > 9 && lv.attr[9] == 'k')) {
			count++
			if !lv.made.IsZero() && (oldest.IsZero() || lv.made.Before(oldest)) {
				oldest = lv.made
			}
			continue
		}
		vols = append(vols, vol{lv.name, uint64(float64(lv.size) * lv.data / 100)})
	}
	sort.SliceStable(vols, func(i, j int) bool { return vols[i].used > vols[j].used })
	var top []string
	for _, v := range vols {
		if v.used == 0 || len(top) == poolTop {
			break
		}
		top = append(top, v.name+" "+poolBytes(v.used))
	}
	held := ""
	if count > 0 {
		held = strconv.Itoa(count) + "×"
		if !oldest.IsZero() {
			held += " " + age(now.Sub(oldest))
		}
	}
	return detailText(top, held, nil)
}

// detailText joins the two parts; a part without content is left out.
func detailText(top []string, snapshots string, held []string) string {
	var parts []string
	if len(top) > 0 {
		parts = append(parts, "top: "+strings.Join(top, ", "))
	}
	if snapshots != "" && snapshots != "0 B" {
		s := "snapshots: " + snapshots
		if len(held) > 0 {
			s += " (" + strings.Join(held, ", ") + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}

// poolBytes writes a size with at most three digits: 812 GiB, 80.5 GiB.
func poolBytes(n uint64) string {
	f, i := float64(n), 0
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 || f >= 100 {
		return strconv.FormatFloat(math.Round(f), 'f', 0, 64) + " " + units[i]
	}
	return strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64) + " " + units[i]
}

// age writes how long ago something was made: 83d, 5h, 12m.
func age(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return strconv.Itoa(int(d/(24*time.Hour))) + "d"
	case d >= time.Hour:
		return strconv.Itoa(int(d/time.Hour)) + "h"
	case d > 0:
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return "0m"
}

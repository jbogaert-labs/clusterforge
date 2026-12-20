// Package zfsops runs a fixed list of ZFS actions on the Proxmox hosts, for
// clients such as the disk management of media (plugin schijfbeheer) that
// cannot reach a host themselves.
//
// What the Proxmox API already does (create a pool, add storage, container
// mount points) stays there; this package covers what it lacks: scrubs,
// snapshots, growing a pool (add a vdev, attach a disk, replace a disk,
// expand after larger disks), log, cache and special devices, datasets and
// their properties, and the ARC limit.
//
// There is no free shell: every action is a template with validated
// parameters (strict patterns, so no value needs quoting), checked against a
// fresh state of the host before it runs. Nothing ever passes -f, so zpool
// and zfs still refuse a disk that is in use or a vdev with a different
// redundancy. A disk that joins a pool must also be an empty whole disk
// (no file system, not mounted), checked again on the host right before the
// command. Destroying a pool or a dataset is not on the list.
package zfsops

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Actions, in the order a client shows them.
const (
	ScrubStart      = "scrub_start"
	ScrubStop       = "scrub_stop"
	SnapshotCreate  = "snapshot_create"
	SnapshotDestroy = "snapshot_destroy"
	PoolAdd         = "pool_add"
	PoolAttach      = "pool_attach"
	PoolReplace     = "pool_replace"
	PoolExpand      = "pool_expand"
	PoolAddLog      = "pool_add_log"
	PoolAddCache    = "pool_add_cache"
	PoolAddSpecial  = "pool_add_special"
	PoolRemove      = "pool_remove"
	PoolSet         = "pool_set"
	DatasetCreate   = "dataset_create"
	DatasetSet      = "dataset_set"
	ArcMax          = "arc_max"
	PoolImport      = "pool_import"
	CTBindMount     = "ct_bind_mount"
)

// Actions is the whole list.
var Actions = []string{
	ScrubStart, ScrubStop, SnapshotCreate, SnapshotDestroy, PoolAdd, PoolAttach, PoolReplace, PoolExpand,
	PoolAddLog, PoolAddCache, PoolAddSpecial, PoolRemove, PoolSet, DatasetCreate, DatasetSet, ArcMax,
	PoolImport, CTBindMount,
}

// Params are the inputs of an action; each action reads only its own.
type Params struct {
	Pool      string            `json:"pool,omitempty"`
	Dataset   string            `json:"dataset,omitempty"`
	Snapshot  string            `json:"snapshot,omitempty"`
	Name      string            `json:"name,omitempty"`
	Recursive bool              `json:"recursive,omitempty"`
	Device    string            `json:"device,omitempty"`
	NewDevice string            `json:"new_device,omitempty"`
	Devices   []string          `json:"devices,omitempty"`
	Layout    string            `json:"layout,omitempty"`
	Props     map[string]string `json:"props,omitempty"`
	Prop      string            `json:"prop,omitempty"`
	Value     string            `json:"value,omitempty"`
	Bytes     int64             `json:"bytes,omitempty"`
	// pool_import: the numeric id of a pool (when two have the same name)
	// and an optional new name.
	ID      string `json:"id,omitempty"`
	NewName string `json:"new_name,omitempty"`
	// ct_bind_mount: the container, the path inside it and read-only.
	VMID     int    `json:"vmid,omitempty"`
	CTPath   string `json:"ct_path,omitempty"`
	ReadOnly bool   `json:"read_only,omitempty"`
}

// Plan is a checked action: what it runs, and what to know first.
type Plan struct {
	Action string `json:"action"`
	// Command is the command as an admin would type it on the host.
	Command string `json:"command"`
	// Warnings are codes a client turns into text (see docs/zfs-actions.md).
	Warnings []string `json:"warnings"`
	// Devices are the disks that join a pool (checked empty on the host).
	Devices []string `json:"devices,omitempty"`
	// Undoable: false when the action cannot be taken back.
	Undoable bool   `json:"undoable"`
	Script   string `json:"-"`
	Timeout  int    `json:"-"`
}

// FieldError is an invalid request; Code is stable for clients.
type FieldError struct {
	Code string
	Msg  string
}

func (e *FieldError) Error() string { return e.Msg }

func bad(code, format string, args ...any) error {
	return &FieldError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

var (
	poolRe     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,62}$`)
	datasetRe  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]{0,62}(/[A-Za-z0-9_.:-]{1,60}){0,15}$`)
	snapNameRe = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,100}$`)
	// A whole disk by id (as Proxmox and zpool -P show it) or a kernel name;
	// partitions only for log and cache devices.
	diskRe = regexp.MustCompile(`^/dev/(disk/by-id/[A-Za-z0-9._:+-]{1,150}|sd[a-z]{1,2}|nvme[0-9]{1,2}n[0-9]{1,2}|vd[a-z]{1,2})$`)
	partRe = regexp.MustCompile(`^/dev/(disk/by-id/[A-Za-z0-9._:+-]{1,150}-part[0-9]{1,3}|sd[a-z]{1,2}[0-9]{1,3}|nvme[0-9]{1,2}n[0-9]{1,2}p[0-9]{1,3}|vd[a-z]{1,2}[0-9]{1,3})$`)
	// A device as zpool status shows it (by-id, by-path, kernel name, or a
	// partition of one): for an existing member of a pool.
	memberRe = regexp.MustCompile(`^/dev/[A-Za-z0-9._:+/-]{1,200}$`)
	sizeRe   = regexp.MustCompile(`^(none|[0-9]{1,15}(\.[0-9]{1,3})?[KMGTP]?)$`)
	pathRe   = regexp.MustCompile(`^(none|legacy|/[A-Za-z0-9._/-]{1,200})$`)
	poolIDRe = regexp.MustCompile(`^[0-9]{1,20}$`)
	// A path inside a container, and the mountpoint of a dataset on the host.
	ctPathRe = regexp.MustCompile(`^(/[A-Za-z0-9._-]{1,60}){1,16}$`)
)

// System directories of a container that a bind mount may not cover.
var ctSystemDirs = []string{"bin", "boot", "dev", "etc", "lib", "lib32", "lib64", "proc", "run", "sbin", "sys", "usr"}

// Props a dataset may get, each with the values allowed. createOnly: only
// when the dataset is made.
var props = map[string]*regexp.Regexp{
	"compression":    regexp.MustCompile(`^(on|off|lz4|zle|lzjb|gzip|gzip-[1-9]|zstd|zstd-([1-9]|1[0-9])|zstd-fast)$`),
	"recordsize":     regexp.MustCompile(`^(4K|8K|16K|32K|64K|128K|256K|512K|1M)$`),
	"atime":          regexp.MustCompile(`^(on|off)$`),
	"relatime":       regexp.MustCompile(`^(on|off)$`),
	"sync":           regexp.MustCompile(`^(standard|always|disabled)$`),
	"xattr":          regexp.MustCompile(`^(on|off|sa|dir)$`),
	"acltype":        regexp.MustCompile(`^(off|posix|nfsv4|posixacl)$`),
	"snapdir":        regexp.MustCompile(`^(hidden|visible)$`),
	"canmount":       regexp.MustCompile(`^(on|off|noauto)$`),
	"quota":          sizeRe,
	"refquota":       sizeRe,
	"reservation":    sizeRe,
	"refreservation": sizeRe,
	"mountpoint":     pathRe,
	// Only at creation
	"casesensitivity": regexp.MustCompile(`^(sensitive|insensitive|mixed)$`),
}

var createOnly = []string{"casesensitivity"}

// Layouts of a vdev that joins a pool ("" is a single disk, no redundancy).
var layoutMin = map[string]int{"": 1, "mirror": 2, "raidz": 3, "raidz2": 4, "raidz3": 5}

func checkPool(st *State, name string) (*Pool, error) {
	if !poolRe.MatchString(name) {
		return nil, bad("pool", "unknown pool")
	}
	for i := range st.Pools {
		if st.Pools[i].Name == name {
			return &st.Pools[i], nil
		}
	}
	return nil, bad("pool", "unknown pool %s", name)
}

func checkDataset(st *State, name string) (*Dataset, error) {
	if !datasetRe.MatchString(name) {
		return nil, bad("dataset", "unknown dataset")
	}
	for i := range st.Datasets {
		if st.Datasets[i].Name == name {
			return &st.Datasets[i], nil
		}
	}
	return nil, bad("dataset", "unknown dataset %s", name)
}

// checkNew: disks that join a pool are whole disks, each once, and not
// already a member of any pool on the host.
func checkNew(st *State, devs []string, partitionsOK bool) error {
	if len(devs) == 0 || len(devs) > 24 {
		return bad("devices", "choose 1 to 24 disks")
	}
	seen := map[string]bool{}
	for _, d := range devs {
		if !(diskRe.MatchString(d) || (partitionsOK && partRe.MatchString(d))) || strings.Contains(d, "..") {
			return bad("device", "%s is not a disk path (use /dev/disk/by-id/...)", d)
		}
		if seen[d] {
			return bad("devices", "choose every disk once")
		}
		seen[d] = true
		if st.member(d) {
			return bad("device_in_pool", "%s is already in a pool", d)
		}
	}
	return nil
}

func checkMember(p *Pool, dev string) (Device, error) {
	if !memberRe.MatchString(dev) || strings.Contains(dev, "..") {
		return Device{}, bad("device", "unknown device")
	}
	for _, d := range p.Devices {
		if d.Path == dev {
			return d, nil
		}
	}
	return Device{}, bad("device", "%s is not in pool %s", dev, p.Name)
}

func checkProps(in map[string]string, creating bool) ([]string, []string, error) {
	if len(in) == 0 && !creating {
		return nil, nil, bad("props", "choose at least one property")
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out, warn []string
	for _, k := range keys {
		re, ok := props[k]
		if !ok {
			return nil, nil, bad("prop", "property %s is not on the list", k)
		}
		if !creating && slices.Contains(createOnly, k) {
			return nil, nil, bad("prop", "%s can only be set when the dataset is made", k)
		}
		v := in[k]
		if !re.MatchString(v) {
			return nil, nil, bad("value", "%s=%s is not allowed", k, v)
		}
		if k == "sync" && v == "disabled" {
			warn = append(warn, "sync_disabled")
		}
		out = append(out, k+"="+v)
	}
	return out, warn, nil
}

// emptyCheck is the shell check, on the host, that every new disk is an
// empty whole disk. The paths are validated, so they need no quoting.
func emptyCheck(devs []string, partitionsOK bool) string {
	var b strings.Builder
	b.WriteString("need_empty() {\n")
	b.WriteString("  [ -b \"$1\" ] || { echo \"not a block device: $1\"; exit 3; }\n")
	if !partitionsOK {
		b.WriteString("  [ \"$(lsblk -dno TYPE \"$1\")\" = disk ] || { echo \"not a whole disk: $1\"; exit 3; }\n")
	}
	b.WriteString("  [ -z \"$(lsblk -no FSTYPE,MOUNTPOINT \"$1\" | tr -d '[:space:]')\" ] || { echo \"not empty (file system or mount): $1\"; exit 3; }\n")
	b.WriteString("}\n")
	for _, d := range devs {
		b.WriteString("need_empty " + d + "\n")
	}
	return b.String()
}

// Make checks an action against the state of the host and gives its plan.
// It changes nothing.
func Make(st *State, action string, p Params) (Plan, error) {
	plan := Plan{Action: action, Warnings: []string{}, Timeout: 300}
	cmd := func(c string) {
		plan.Command = c
		plan.Script = "set -eu\n" + emptyCheck(plan.Devices, action == PoolAddLog || action == PoolAddCache) + c + "\n"
	}
	switch action {
	case PoolAttach, PoolReplace, PoolExpand, PoolRemove:
		if !st.DevicesKnown {
			return plan, bad("zfs_version", "this action needs OpenZFS 2.3 or newer on the host (Proxmox VE 9)")
		}
	}
	switch action {
	case ScrubStart, ScrubStop:
		pool, err := checkPool(st, p.Pool)
		if err != nil {
			return plan, err
		}
		if action == ScrubStart {
			if pool.Scrubbing {
				return plan, bad("scrub_running", "a scrub of %s is already running", pool.Name)
			}
			cmd("zpool scrub " + pool.Name)
		} else {
			cmd("zpool scrub -s " + pool.Name)
		}
		plan.Undoable = true
	case SnapshotCreate:
		ds, err := checkDataset(st, p.Dataset)
		if err != nil {
			return plan, err
		}
		if !snapNameRe.MatchString(p.Name) {
			return plan, bad("snapshot_name", "a snapshot name has letters, digits and _ . : -")
		}
		full := ds.Name + "@" + p.Name
		if st.hasSnapshot(full) {
			return plan, bad("snapshot_exists", "%s already exists", full)
		}
		r := ""
		if p.Recursive {
			r = "-r "
		}
		cmd("zfs snapshot " + r + full)
		plan.Undoable = true
	case SnapshotDestroy:
		ds, name, ok := strings.Cut(p.Snapshot, "@")
		if !ok || !datasetRe.MatchString(ds) || !snapNameRe.MatchString(name) || !st.hasSnapshot(p.Snapshot) {
			return plan, bad("snapshot", "unknown snapshot")
		}
		plan.Warnings = append(plan.Warnings, "snapshot_gone")
		cmd("zfs destroy " + p.Snapshot)
	case PoolAdd:
		pool, err := checkPool(st, p.Pool)
		if err != nil {
			return plan, err
		}
		want, ok := layoutMin[p.Layout]
		if !ok {
			return plan, bad("layout", "choose mirror, raidz, raidz2, raidz3 or a single disk")
		}
		if err := checkNew(st, p.Devices, false); err != nil {
			return plan, err
		}
		if len(p.Devices) < want || (p.Layout == "" && len(p.Devices) != 1) {
			return plan, bad("layout_disks", "%s needs at least %d disks", layoutName(p.Layout), want)
		}
		plan.Devices = p.Devices
		plan.Warnings = append(plan.Warnings, "add_permanent")
		if p.Layout == "" {
			plan.Warnings = append(plan.Warnings, "no_redundancy")
		}
		if pool.Layout != "" && p.Layout != pool.Layout {
			plan.Warnings = append(plan.Warnings, "layout_differs")
		}
		cmd(strings.TrimSpace("zpool add "+pool.Name+" "+p.Layout) + " " + strings.Join(p.Devices, " "))
	case PoolAttach:
		pool, err := checkPool(st, p.Pool)
		if err != nil {
			return plan, err
		}
		d, err := checkMember(pool, p.Device)
		if err != nil {
			return plan, err
		}
		if d.Class != "data" || (d.Parent != "" && !strings.HasPrefix(d.Parent, "mirror")) {
			return plan, bad("attach", "a disk can only be attached to a single disk or a mirror")
		}
		if err := checkNew(st, []string{p.NewDevice}, false); err != nil {
			return plan, err
		}
		plan.Devices = []string{p.NewDevice}
		plan.Warnings = append(plan.Warnings, "resilver")
		cmd("zpool attach " + pool.Name + " " + d.Path + " " + p.NewDevice)
	case PoolReplace:
		pool, err := checkPool(st, p.Pool)
		if err != nil {
			return plan, err
		}
		d, err := checkMember(pool, p.Device)
		if err != nil {
			return plan, err
		}
		if err := checkNew(st, []string{p.NewDevice}, false); err != nil {
			return plan, err
		}
		plan.Devices = []string{p.NewDevice}
		plan.Warnings = append(plan.Warnings, "resilver")
		if d.State == "ONLINE" {
			plan.Warnings = append(plan.Warnings, "replace_healthy")
		}
		cmd("zpool replace " + pool.Name + " " + d.Path + " " + p.NewDevice)
	case PoolExpand:
		pool, err := checkPool(st, p.Pool)
		if err != nil {
			return plan, err
		}
		d, err := checkMember(pool, p.Device)
		if err != nil {
			return plan, err
		}
		cmd("zpool online -e " + pool.Name + " " + d.Path)
	case PoolAddLog, PoolAddCache, PoolAddSpecial:
		pool, err := checkPool(st, p.Pool)
		if err != nil {
			return plan, err
		}
		if err := checkNew(st, p.Devices, action != PoolAddSpecial); err != nil {
			return plan, err
		}
		plan.Devices = p.Devices
		switch action {
		case PoolAddLog:
			mirror := ""
			if len(p.Devices) > 1 {
				if len(p.Devices) != 2 {
					return plan, bad("layout_disks", "a log is one disk or a mirror of two")
				}
				mirror = "mirror "
			} else {
				plan.Warnings = append(plan.Warnings, "log_single")
			}
			plan.Undoable = true
			cmd("zpool add " + pool.Name + " log " + mirror + strings.Join(p.Devices, " "))
		case PoolAddCache:
			plan.Undoable = true
			cmd("zpool add " + pool.Name + " cache " + strings.Join(p.Devices, " "))
		default:
			if len(p.Devices) < 2 {
				return plan, bad("layout_disks", "a special vdev must be a mirror of at least two disks")
			}
			plan.Warnings = append(plan.Warnings, "special_permanent")
			cmd("zpool add " + pool.Name + " special mirror " + strings.Join(p.Devices, " "))
		}
	case PoolRemove:
		pool, err := checkPool(st, p.Pool)
		if err != nil {
			return plan, err
		}
		d, err := checkMember(pool, p.Device)
		if err != nil {
			return plan, err
		}
		if d.Class != "log" && d.Class != "cache" && d.Class != "spare" {
			return plan, bad("remove", "only a log, cache or spare device can be removed here")
		}
		target := d.Path
		if d.Class == "log" && strings.HasPrefix(d.Parent, "mirror") {
			target = d.Parent
		}
		plan.Undoable = true
		cmd("zpool remove " + pool.Name + " " + target)
	case PoolSet:
		pool, err := checkPool(st, p.Pool)
		if err != nil {
			return plan, err
		}
		if (p.Prop != "autoexpand" && p.Prop != "autotrim") || (p.Value != "on" && p.Value != "off") {
			return plan, bad("prop", "only autoexpand or autotrim, on or off")
		}
		plan.Undoable = true
		cmd("zpool set " + p.Prop + "=" + p.Value + " " + pool.Name)
	case DatasetCreate:
		if !datasetRe.MatchString(p.Dataset) || !strings.Contains(p.Dataset, "/") {
			return plan, bad("dataset", "give a dataset below a pool, e.g. tank/media")
		}
		parent := p.Dataset[:strings.LastIndex(p.Dataset, "/")]
		if _, err := checkDataset(st, parent); err != nil {
			return plan, bad("dataset_parent", "the parent %s does not exist", parent)
		}
		if _, err := checkDataset(st, p.Dataset); err == nil {
			return plan, bad("dataset_exists", "%s already exists", p.Dataset)
		}
		kv, warn, err := checkProps(p.Props, true)
		if err != nil {
			return plan, err
		}
		plan.Warnings = append(plan.Warnings, warn...)
		opts := ""
		for _, o := range kv {
			opts += "-o " + o + " "
		}
		plan.Undoable = true
		cmd("zfs create " + opts + p.Dataset)
	case DatasetSet:
		ds, err := checkDataset(st, p.Dataset)
		if err != nil {
			return plan, err
		}
		kv, warn, err := checkProps(p.Props, false)
		if err != nil {
			return plan, err
		}
		plan.Warnings = append(plan.Warnings, warn...)
		if _, ok := p.Props["recordsize"]; ok {
			plan.Warnings = append(plan.Warnings, "recordsize_new_files")
		}
		if _, ok := p.Props["mountpoint"]; ok {
			plan.Warnings = append(plan.Warnings, "mountpoint_moves")
		}
		plan.Undoable = true
		cmd("zfs set " + strings.Join(kv, " ") + " " + ds.Name)
	case ArcMax:
		if p.Bytes != 0 && (p.Bytes < 1<<30 || (st.MemTotal > 0 && p.Bytes > st.MemTotal*9/10)) {
			return plan, bad("arc_max", "the ARC limit is 0 (default) or between 1 GiB and 90 %% of the memory")
		}
		plan.Undoable = true
		plan.Script = arcScript(p.Bytes)
		plan.Command = "echo " + strconv.FormatInt(p.Bytes, 10) + " > /sys/module/zfs/parameters/zfs_arc_max  # and in /etc/modprobe.d/zfs.conf"
		if p.Bytes != 0 && st.MemTotal > 0 && p.Bytes > st.MemTotal/2 {
			plan.Warnings = append(plan.Warnings, "arc_large")
		}
	case PoolImport:
		imp, err := checkImport(st, p)
		if err != nil {
			return plan, err
		}
		target := imp.Name
		if imp.ID != "" {
			target = imp.ID
		}
		if p.NewName != "" {
			target += " " + p.NewName
		}
		plan.Warnings = append(plan.Warnings, "import_mountpoints", "import_no_upgrade")
		if imp.State == "DEGRADED" {
			plan.Warnings = append(plan.Warnings, "pool_degraded")
		}
		plan.Undoable = true
		cmd("zpool import " + target)
	case CTBindMount:
		ds, err := checkDataset(st, p.Dataset)
		if err != nil {
			return plan, err
		}
		if err := checkBindSource(ds); err != nil {
			return plan, err
		}
		if p.VMID < 100 || p.VMID > 999999999 {
			return plan, bad("vmid", "a container number is 100 to 999999999")
		}
		if err := checkCTPath(p.CTPath); err != nil {
			return plan, err
		}
		opts := ds.Mountpoint + ",mp=" + p.CTPath
		if p.ReadOnly {
			opts += ",ro=1"
		} else {
			plan.Warnings = append(plan.Warnings, "bind_writable")
		}
		plan.Warnings = append(plan.Warnings, "bind_uid_map", "bind_restart")
		plan.Undoable = true
		vmid := strconv.Itoa(p.VMID)
		plan.Command = "pct set " + vmid + " -mpN " + opts
		plan.Script = bindScript(vmid, ds.Mountpoint, p.CTPath, opts)
	default:
		return plan, bad("action", "unknown action")
	}
	if action == PoolAdd || action == PoolAttach || action == PoolReplace || action == PoolAddSpecial {
		plan.Timeout = 120
	}
	return plan, nil
}

func layoutName(l string) string {
	if l == "" {
		return "a single disk"
	}
	return l
}

// arcScript sets zfs_arc_max live and in /etc/modprobe.d/zfs.conf (0 = the
// default of ZFS). bytes is checked.
func arcScript(bytes int64) string {
	n := strconv.FormatInt(bytes, 10)
	return `set -eu
p=/sys/module/zfs/parameters/zfs_arc_max
[ -w "$p" ] || { echo "no ZFS module on this host"; exit 2; }
echo ` + n + ` > "$p"
echo "live: zfs_arc_max=$(cat "$p")"
f=/etc/modprobe.d/zfs.conf
touch "$f"
before=$(cat "$f")
if grep -qE '^[[:space:]]*options[[:space:]]+zfs[[:space:]]+zfs_arc_max=' "$f"; then
  sed -i -E 's/^([[:space:]]*options[[:space:]]+zfs[[:space:]]+zfs_arc_max=)[0-9]+/\1` + n + `/' "$f"
else
  echo "options zfs zfs_arc_max=` + n + `" >> "$f"
fi
if [ "$(cat "$f")" != "$before" ]; then
  echo "$f updated"
  if [ "$(findmnt -no FSTYPE / 2>/dev/null)" = zfs ] && command -v update-initramfs >/dev/null; then
    update-initramfs -u -k all
  fi
fi
`
}

// checkImport finds the pool to import among those zpool import lists.
func checkImport(st *State, p Params) (*Importable, error) {
	if !poolRe.MatchString(p.Pool) || (p.ID != "" && !poolIDRe.MatchString(p.ID)) {
		return nil, bad("pool", "unknown pool")
	}
	var found []*Importable
	for i := range st.Importable {
		if st.Importable[i].Name == p.Pool && (p.ID == "" || st.Importable[i].ID == p.ID) {
			found = append(found, &st.Importable[i])
		}
	}
	switch {
	case len(found) == 0:
		return nil, bad("pool", "no pool %s to import on this host", p.Pool)
	case len(found) > 1:
		return nil, bad("pool_id", "more than one pool is called %s: give its id", p.Pool)
	}
	imp := found[0]
	if imp.OtherSystem {
		return nil, bad("pool_not_exported", "%s was not exported by the system that used it last: export it there first", p.Pool)
	}
	if imp.State != "ONLINE" && imp.State != "DEGRADED" {
		return nil, bad("pool_state", "%s cannot be imported (state %s)", p.Pool, imp.State)
	}
	name := p.Pool
	if p.NewName != "" {
		if !poolRe.MatchString(p.NewName) {
			return nil, bad("new_name", "a pool name starts with a letter and has letters, digits and _ . : -")
		}
		name = p.NewName
	}
	if _, err := checkPool(st, name); err == nil {
		return nil, bad("pool_exists", "a pool %s is already imported: choose a new name", name)
	}
	return imp, nil
}

// checkBindSource: a dataset that may be bound into a container is a
// mounted file system of its own, not the root of the host and not the disk
// of a guest.
func checkBindSource(ds *Dataset) error {
	base := ds.Name[strings.LastIndex(ds.Name, "/")+1:]
	switch {
	case ds.Type != "filesystem":
		return bad("bind_source", "%s is not a file system", ds.Name)
	case !ctPathRe.MatchString(ds.Mountpoint) || strings.Contains(ds.Mountpoint, "/."):
		return bad("bind_source", "%s has no usable mountpoint", ds.Name)
	case strings.Contains(ds.Name, "/ROOT") || strings.HasPrefix(base, "subvol-") || strings.HasPrefix(base, "basevol-") ||
		strings.HasPrefix(base, "vm-") || strings.HasPrefix(base, "base-"):
		return bad("bind_source", "%s belongs to the host or a guest", ds.Name)
	}
	return nil
}

func checkCTPath(path string) error {
	if !ctPathRe.MatchString(path) {
		return bad("ct_path", "give an absolute path in the container, e.g. /mnt/tank")
	}
	segs := strings.Split(path[1:], "/")
	for _, s := range segs {
		if s == "." || s == ".." {
			return bad("ct_path", "give a path without . or ..")
		}
	}
	if slices.Contains(ctSystemDirs, segs[0]) {
		return bad("ct_path", "/%s is a system directory of the container", segs[0])
	}
	return nil
}

// bindScript adds the bind mount at the first free mpN, after checking on
// the host that the container is here, the source is mounted and neither
// path is in use yet. The values are checked, so they need no quoting.
func bindScript(vmid, host, ct, opts string) string {
	return `set -eu
[ -f /etc/pve/lxc/` + vmid + `.conf ] || { echo "container ` + vmid + ` is not on this host"; exit 3; }
mountpoint -q ` + host + ` || { echo "` + host + ` is not mounted"; exit 3; }
mp=$(pct config ` + vmid + ` | awk -v h=` + host + ` -v c=` + ct + ` '
/^mp[0-9]+: / { k = $1; sub(/:$/, "", k); used[k] = 1; n = split($2, a, ",")
  if (a[1] == h) { print "already bound into the container: " h; bad = 1 }
  for (i = 2; i <= n; i++) if (a[i] == "mp=" c) { print "already used in the container: " c; bad = 1 } }
END { if (bad) exit 3; for (i = 0; i < 256; i++) if (!(("mp" i) in used)) { print "mp" i; exit 0 }
  print "no free mount point"; exit 3 }') || { echo "$mp"; exit 3; }
echo "pct set ` + vmid + ` -$mp ` + opts + `"
pct set ` + vmid + ` -"$mp" ` + opts + `
`
}

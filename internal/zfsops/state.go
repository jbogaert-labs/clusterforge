package zfsops

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
)

// State is what a host has, read by StateScript. It changes nothing.
type State struct {
	ZFS      bool      `json:"zfs"`
	Pools    []Pool    `json:"pools"`
	Datasets []Dataset `json:"datasets"`
	// Snapshots, oldest first (at most MaxSnapshots).
	Snapshots []Snapshot `json:"snapshots"`
	// Truncated: the host has more snapshots than MaxSnapshots.
	Truncated bool  `json:"truncated"`
	ARC       ARC   `json:"arc"`
	MemTotal  int64 `json:"mem_total"`
	// DevicesKnown: zpool status -j worked (OpenZFS 2.3, Proxmox VE 9), so
	// the members of every pool are known.
	DevicesKnown bool `json:"devices_known"`
	// Importable are the pools zpool import finds that are not imported,
	// such as the pool of a TrueNAS system whose disks moved here.
	Importable []Importable `json:"importable"`
}

// Importable is a pool that can be imported.
type Importable struct {
	Name string `json:"name"`
	ID   string `json:"id"`
	// State as zpool import shows it: ONLINE, DEGRADED, UNAVAIL, ...
	State string `json:"state"`
	// OtherSystem: the pool was not exported by the system that used it
	// last. Importing it would need -f, which is never used here.
	OtherSystem bool `json:"other_system"`
}

// Pool is one ZFS pool.
type Pool struct {
	Name       string `json:"name"`
	Size       int64  `json:"size"`
	Alloc      int64  `json:"alloc"`
	Free       int64  `json:"free"`
	Frag       *int   `json:"frag"`
	Cap        int    `json:"cap"`
	Health     string `json:"health"`
	Autoexpand bool   `json:"autoexpand"`
	Autotrim   bool   `json:"autotrim"`
	// Layout of the first data vdev: mirror, raidz, raidz2, raidz3 or ""
	// (single disks).
	Layout    string   `json:"layout"`
	Scrubbing bool     `json:"scrubbing"`
	Devices   []Device `json:"devices"`
}

// Device is a disk (or partition) in a pool.
type Device struct {
	Path string `json:"path"`
	// Class: data, log, cache, spare, special or dedup.
	Class string `json:"class"`
	// Parent is the vdev it belongs to (mirror-0, raidz2-1) or "" when it
	// is a vdev by itself.
	Parent string `json:"parent"`
	State  string `json:"state"`
}

// Dataset is a file system or volume.
type Dataset struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Used          int64  `json:"used"`
	Avail         int64  `json:"avail"`
	Refer         int64  `json:"refer"`
	Mountpoint    string `json:"mountpoint"`
	Compression   string `json:"compression"`
	Recordsize    string `json:"recordsize"`
	Atime         string `json:"atime"`
	Sync          string `json:"sync"`
	Quota         int64  `json:"quota"`
	Reservation   int64  `json:"reservation"`
	CompressRatio string `json:"compressratio"`
}

// Snapshot of a dataset.
type Snapshot struct {
	Name    string `json:"name"`
	Used    int64  `json:"used"`
	Refer   int64  `json:"refer"`
	Created int64  `json:"created"`
}

// ARC is the ZFS read cache in memory.
type ARC struct {
	// Max is zfs_arc_max (0 = the default of ZFS).
	Max int64 `json:"max"`
	// Configured is the value in /etc/modprobe.d (nil: not set).
	Configured *int64 `json:"configured"`
	Size       int64  `json:"size"`
	Target     int64  `json:"target"`
	CMax       int64  `json:"c_max"`
	Hits       int64  `json:"hits"`
	Misses     int64  `json:"misses"`
	L2Size     int64  `json:"l2_size"`
}

// MaxSnapshots is how many snapshots StateScript reads per host.
const MaxSnapshots = 5000

const marker = "CFZO "

// StateScript reads the ZFS state of a host, one tagged line per row.
const StateScript = `if ! command -v zpool >/dev/null || [ ! -r /proc/spl/kstat/zfs/arcstats ]; then echo 'CFZO none'; exit 0; fi
zpool list -Hp -o name,size,allocated,free,fragmentation,capacity,health,autoexpand,autotrim | sed 's/^/CFZO pool\t/'
for p in $(zpool list -Ho name); do
  j=$(zpool status -jP "$p" 2>/dev/null | tr -d '\n') && [ -n "$j" ] && echo "CFZO status	$j"
done
zfs list -Hp -t filesystem,volume -o name,type,used,avail,refer,mountpoint,compression,recordsize,atime,sync,quota,reservation,compressratio | sed 's/^/CFZO ds\t/'
n=$(zfs list -H -t snapshot -o name | wc -l)
zfs list -Hp -t snapshot -o name,used,refer,creation -s creation | tail -n ` + "5000" + ` | sed 's/^/CFZO snap\t/'
echo "CFZO snapcount	$n"
a=/proc/spl/kstat/zfs/arcstats
get() { awk -v k="$1" '$1==k {print $3; exit}' "$a"; }
conf=$(grep -hsE '^[[:space:]]*options[[:space:]]+zfs[[:space:]]+zfs_arc_max=[0-9]+' /etc/modprobe.d/*.conf | tail -n1 | sed -E 's/.*zfs_arc_max=([0-9]+).*/\1/')
echo "CFZO arc	$(cat /sys/module/zfs/parameters/zfs_arc_max)	${conf:--}	$(get size)	$(get c)	$(get c_max)	$(get hits)	$(get misses)	$(get l2_size)"
echo "CFZO mem	$(awk '/^MemTotal:/ {print $2*1024; exit}' /proc/meminfo)"
timeout 60 zpool import 2>/dev/null | awk '
function out() { if (n != "") printf "CFZO imp\t%s\t%s\t%s\t%d\n", n, id, s, o }
$1 == "pool:" { out(); n = $2; id = ""; s = ""; o = 0 }
$1 == "id:" { id = $2 }
$1 == "state:" { s = $2 }
/accessed by another system|in use by another system|currently imported on another system/ { o = 1 }
END { out() }' || true
`

func num(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

// percent reads a capacity or fragmentation (0 to 100) as zpool list -p prints it.
func percent(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return max(0, min(n, 100))
}

// ParseState reads the output of StateScript.
func ParseState(lines []string) State {
	st := State{Pools: []Pool{}, Datasets: []Dataset{}, Snapshots: []Snapshot{}, Importable: []Importable{}}
	statuses := map[string]map[string]any{}
	var snapCount int64
	for _, l := range lines {
		i := strings.Index(l, marker)
		if i < 0 {
			continue
		}
		kind, rest, _ := strings.Cut(l[i+len(marker):], "\t")
		f := strings.Split(rest, "\t")
		switch kind {
		case "pool":
			if len(f) < 9 {
				continue
			}
			st.ZFS = true
			p := Pool{Name: f[0], Size: num(f[1]), Alloc: num(f[2]), Free: num(f[3]), Cap: percent(f[5]), Health: f[6],
				Autoexpand: f[7] == "on", Autotrim: f[8] == "on", Devices: []Device{}}
			if f[4] != "-" {
				v := percent(f[4])
				p.Frag = &v
			}
			st.Pools = append(st.Pools, p)
		case "status":
			var doc struct {
				Pools map[string]map[string]any `json:"pools"`
			}
			if json.Unmarshal([]byte(rest), &doc) == nil {
				for name, p := range doc.Pools {
					statuses[name] = p
				}
			}
		case "ds":
			if len(f) < 13 {
				continue
			}
			st.ZFS = true
			st.Datasets = append(st.Datasets, Dataset{Name: f[0], Type: f[1], Used: num(f[2]), Avail: num(f[3]), Refer: num(f[4]),
				Mountpoint: f[5], Compression: f[6], Recordsize: size(f[7]), Atime: f[8], Sync: f[9], Quota: num(f[10]),
				Reservation: num(f[11]), CompressRatio: f[12]})
		case "snap":
			if len(f) < 4 {
				continue
			}
			st.Snapshots = append(st.Snapshots, Snapshot{Name: f[0], Used: num(f[1]), Refer: num(f[2]), Created: num(f[3])})
		case "snapcount":
			snapCount = num(rest)
		case "arc":
			if len(f) < 8 {
				continue
			}
			st.ZFS = true
			st.ARC = ARC{Max: num(f[0]), Size: num(f[2]), Target: num(f[3]), CMax: num(f[4]), Hits: num(f[5]), Misses: num(f[6]), L2Size: num(f[7])}
			if f[1] != "-" {
				v := num(f[1])
				st.ARC.Configured = &v
			}
		case "mem":
			st.MemTotal = num(rest)
		case "imp":
			if len(f) < 4 {
				continue
			}
			st.Importable = append(st.Importable, Importable{Name: f[0], ID: f[1], State: f[2], OtherSystem: f[3] == "1"})
		}
	}
	st.Truncated = snapCount > int64(len(st.Snapshots))
	st.DevicesKnown = len(st.Pools) > 0 && len(statuses) == len(st.Pools)
	for i := range st.Pools {
		if doc, ok := statuses[st.Pools[i].Name]; ok {
			fillPool(&st.Pools[i], doc)
		}
	}
	return st
}

// size turns 131072 into 128K, as zfs shows a recordsize.
func size(s string) string {
	n := num(s)
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return strconv.FormatInt(n>>20, 10) + "M"
	case n >= 1<<10 && n%(1<<10) == 0:
		return strconv.FormatInt(n>>10, 10) + "K"
	}
	return s
}

// fillPool reads the devices, layout and scrub of one pool from the JSON of
// zpool status -j (OpenZFS 2.3).
func fillPool(p *Pool, doc map[string]any) {
	if scan, ok := doc["scan_stats"].(map[string]any); ok {
		p.Scrubbing = str(scan["function"]) == "SCRUB" && str(scan["state"]) == "SCANNING"
	}
	classes := []struct{ key, class string }{
		{"vdevs", "data"}, {"logs", "log"}, {"l2cache", "cache"}, {"spares", "spare"}, {"special", "special"}, {"dedup", "dedup"},
	}
	for _, c := range classes {
		m, ok := doc[c.key].(map[string]any)
		if !ok {
			continue
		}
		if c.key == "vdevs" {
			// The root vdev (named after the pool) holds the data vdevs.
			if root, ok := m[p.Name].(map[string]any); ok {
				m, _ = root["vdevs"].(map[string]any)
				p.Layout = layoutOf(m)
			}
		}
		walk(p, m, c.class, "")
	}
	sort.SliceStable(p.Devices, func(i, j int) bool { return p.Devices[i].Path < p.Devices[j].Path })
}

func walk(p *Pool, m map[string]any, class, parent string) {
	for name, v := range m {
		vd, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if kids, ok := vd["vdevs"].(map[string]any); ok && len(kids) > 0 {
			walk(p, kids, class, name)
			continue
		}
		path := str(vd["path"])
		if path == "" {
			path = name
		}
		p.Devices = append(p.Devices, Device{Path: path, Class: class, Parent: parent, State: str(vd["state"])})
	}
}

// layoutOf names the redundancy of the first data vdev.
func layoutOf(m map[string]any) string {
	names := make([]string, 0, len(m))
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		switch {
		case strings.HasPrefix(n, "mirror-"):
			return "mirror"
		case strings.HasPrefix(n, "raidz1-"):
			return "raidz"
		case strings.HasPrefix(n, "raidz2-"):
			return "raidz2"
		case strings.HasPrefix(n, "raidz3-"):
			return "raidz3"
		}
		return ""
	}
	return ""
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func (st *State) member(dev string) bool {
	for _, p := range st.Pools {
		for _, d := range p.Devices {
			// zpool -P shows the partition ZFS made on a whole disk
			if d.Path == dev || strings.HasPrefix(d.Path, dev+"-part") || strings.TrimRight(d.Path, "0123456789") == dev ||
				strings.TrimSuffix(strings.TrimRight(d.Path, "0123456789"), "p") == dev {
				return true
			}
		}
	}
	return false
}

func (st *State) hasSnapshot(name string) bool {
	for _, s := range st.Snapshots {
		if s.Name == name {
			return true
		}
	}
	return false
}

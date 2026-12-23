package monitor

import (
	"encoding/json"
	"errors"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Built-in items about the space and the guests of a Proxmox node, from
// the inventory ClusterForge already keeps: the discovery of the storage
// with what holds each one, and the guests that stand still.

// pveStorageConf is one entry of /storage, the storage configuration of
// the cluster.
type pveStorageConf struct {
	Storage  string `json:"storage"`
	Type     string `json:"type"`
	Path     string `json:"path"`
	Pool     string `json:"pool"`
	VGName   string `json:"vgname"`
	ThinPool string `json:"thinpool"`
}

// pveStorageConfs reads the storage configuration of the cluster of h, by
// name. An error only costs the link between a storage and its pool.
func (r *builtinRun) pveStorageConfs(h *engHost) map[string]pveStorageConf {
	data, err := r.pveGet(h, "/storage")
	if err != nil {
		return nil
	}
	var list []pveStorageConf
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	out := map[string]pveStorageConf{}
	for _, c := range list {
		out[c.Storage] = c
	}
	return out
}

// storagePlace says where the space of a storage lives on the node, so the
// rules of the storage can leave the alert to the rule that sees the same
// space with more detail: pool is the storage pool (a ZFS pool, or the
// volume group and thin pool of LVM as vg/pool), mount the file system of
// a directory storage. Both are "" for a storage on another machine and
// whenever it is not sure: a storage that stays silent on a wrong guess is
// a disk nobody watches.
func storagePlace(c pveStorageConf, facts *protocol.Facts) (pool, mount string) {
	switch c.Type {
	case "zfspool":
		pool, _, _ = strings.Cut(c.Pool, "/")
		return pool, ""
	case "lvmthin":
		if c.VGName != "" && c.ThinPool != "" {
			return c.VGName + "/" + c.ThinPool, ""
		}
		return "", ""
	case "dir", "btrfs":
	default:
		return "", ""
	}
	if c.Path == "" || facts == nil {
		return "", ""
	}
	dir := path.Clean(c.Path)
	// The file system that holds the path: the longest mount point above it.
	var best *protocol.Filesystem
	for i := range facts.Filesystems {
		fs := &facts.Filesystems[i]
		if under(dir, fs.Mount) && (best == nil || len(fs.Mount) > len(best.Mount)) {
			best = fs
		}
	}
	if best == nil || !realFS(*best) {
		return "", ""
	}
	if facts.Mounts == nil {
		// An agent from before the list of other mounts: a share can be
		// mounted in between without the server knowing, so only a storage
		// that is a mount point itself is sure.
		if best.Mount != dir {
			return "", ""
		}
	} else {
		for _, m := range facts.Mounts.Other {
			// Something that is not measured is mounted in between: the
			// storage is on that share or that second mount, not on best.
			if under(dir, m) && len(m) > len(best.Mount) {
				return "", ""
			}
		}
	}
	if poolSpace(best.Type, inContainer(facts)) {
		pool, _, _ = strings.Cut(best.Device, "/")
		return pool, ""
	}
	return "", best.Mount
}

// under says whether the path dir is the mount point or lies below it.
func under(dir, mount string) bool {
	if mount == "" {
		return false
	}
	return dir == mount || mount == "/" || strings.HasPrefix(dir, strings.TrimSuffix(mount, "/")+"/")
}

// pveStorageDiscovery lists the storage of the Proxmox node h. A storage
// all nodes share has the same numbers on each of them: {#PRIMARY} is 1 on
// the first node that is online, so its problems are raised once.
func pveStorageDiscovery(r *builtinRun, h *engHost, _ []string) (string, error) {
	dd, err := r.proxmox()
	if err != nil {
		return "", err
	}
	confs := r.pveStorageConfs(h)
	facts, _ := r.facts(h)
	online := map[string]bool{}
	for _, x := range dd.resources {
		if x.typ == "node" && x.status == "online" {
			online[x.conn.String()+"|"+strings.ToLower(x.node)] = true
		}
	}
	// The node that reports a shared storage: the first one online, or
	// the first one when none is.
	primary := func(self pveResource) bool {
		best, bestOnline := "", false
		for _, x := range dd.resources {
			if x.typ != "storage" || x.conn != self.conn || x.storage != self.storage || anyNum(x.data["shared"]) != 1 {
				continue
			}
			name := strings.ToLower(x.node)
			on := online[x.conn.String()+"|"+name]
			if best == "" || (on && !bestOnline) || (on == bestOnline && name < best) {
				best, bestOnline = name, on
			}
		}
		return best == "" || best == strings.ToLower(self.node)
	}
	rows := []map[string]string{}
	for _, x := range dd.resources {
		if x.typ != "storage" || !strings.EqualFold(x.node, h.name) || x.storage == "" {
			continue
		}
		t, _ := x.data["plugintype"].(string)
		shared := anyNum(x.data["shared"]) == 1
		row := map[string]string{"{#NODE}": x.node, "{#STORAGE}": x.storage, "{#TYPE}": t, "{#SHARED}": boolStr(shared),
			"{#POOL}": "", "{#FSNAME}": "", "{#PRIMARY}": boolStr(!shared || primary(x))}
		if c, ok := confs[x.storage]; ok && !shared {
			row["{#POOL}"], row["{#FSNAME}"] = storagePlace(c, facts)
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i]["{#STORAGE}"] < rows[j]["{#STORAGE}"] })
	return lld(rows)
}

// guestState is the state of a guest as Proxmox reports it: running,
// stopped, or what QEMU says of a VM that stands still, such as paused or
// io-error.
func guestState(x *pveResource) string {
	if s, _ := x.data["qmpstatus"].(string); s != "" {
		return strings.ToLower(s)
	}
	return strings.ToLower(x.status)
}

// pveGuestsIn gives the guests of the Proxmox node h whose state is one of
// states, by VMID.
func (r *builtinRun) pveGuestsIn(h *engHost, states []string) ([]*pveResource, error) {
	want := map[string]bool{}
	for _, s := range states {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			want[s] = true
		}
	}
	if len(want) == 0 {
		return nil, errors.New("geef een of meer toestanden: pve.guests.count[io-error,internal-error]")
	}
	if _, err := r.pveNode(h, nil); err != nil {
		return nil, err
	}
	d, err := r.proxmox()
	if err != nil {
		return nil, err
	}
	var out []*pveResource
	for i := range d.resources {
		x := &d.resources[i]
		if (x.typ == "qemu" || x.typ == "lxc") && x.vmid != nil && strings.EqualFold(x.node, h.name) && want[guestState(x)] {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return *out[i].vmid < *out[j].vmid })
	return out, nil
}

func init() {
	const v = "proxmox"
	addBuiltin("pve.storage.discovery", "pve.storage.discovery", v, "Ontdekking van de opslag van de Proxmox-node: {#NODE}, {#STORAGE}, {#TYPE}, {#SHARED}, {#PRIMARY} (1 op de node die een gedeelde opslag meldt), {#POOL} en {#FSNAME} (de opslagpool of het bestandssysteem waar de opslag op staat)", "", "text",
		pveStorageDiscovery)
	addBuiltin("pve.guests.count", "pve.guests.count[<toestand>,...]", v, "Aantal gasten van de Proxmox-node in een van deze toestanden, zoals io-error (de VM staat stil omdat ze niet naar haar schijf kan schrijven) of paused", "", "unsigned",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			list, err := r.pveGuestsIn(h, p)
			if err != nil {
				return "", err
			}
			return strconv.Itoa(len(list)), nil
		})
	addBuiltin("pve.guests.list", "pve.guests.list[<toestand>,...]", v, "De gasten van de Proxmox-node in een van deze toestanden: VMID, naam en toestand", "", "text",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			list, err := r.pveGuestsIn(h, p)
			if err != nil {
				return "", err
			}
			parts := make([]string, 0, len(list))
			for _, x := range list {
				s := strconv.Itoa(int(*x.vmid))
				if x.name != "" {
					s += " (" + x.name + ")"
				}
				parts = append(parts, s+": "+guestState(x))
			}
			return strings.Join(parts, ", "), nil
		})
}

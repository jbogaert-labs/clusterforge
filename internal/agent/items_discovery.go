package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/netcheck"
)

// Discovery keys of the item runner (monitoring plan step 17): the lists
// Zabbix templates discover file systems, interfaces, disks, CPUs and
// services with, in the format of the Zabbix agent.

func init() {
	nativeItems["vfs.fs.discovery"] = itemFSDiscovery
	nativeItems["vfs.fs.get"] = itemFSGet
	nativeItems["net.if.discovery"] = itemIfDiscovery
	nativeItems["vfs.dev.discovery"] = itemDevDiscovery
	nativeItems["system.cpu.discovery"] = itemCPUDiscovery
	nativeItems["systemd.unit.discovery"] = itemUnitDiscovery
	for _, k := range []string{"net.dns", "net.dns.record", "net.dns.perf"} {
		nativeItems[k] = itemNetCheck(k, netcheck.DNS)
	}
	for _, k := range []string{"net.udp.service", "net.udp.service.perf"} {
		nativeItems[k] = itemNetCheck(k, func(ctx context.Context, name string, param func(int) string, to time.Duration) (string, error) {
			return netcheck.UDPService(ctx, name, param, "127.0.0.1", to)
		})
	}
}

// itemNetCheck runs a check of package netcheck from the node, as the
// Zabbix agent does for net.dns and net.udp.service.
func itemNetCheck(name string, f func(ctx context.Context, name string, param func(int) string, to time.Duration) (string, error)) nativeItem {
	return func(ctx context.Context, _ *itemReader, p []string) (string, error) {
		return f(ctx, name, func(i int) string { return param(p, i) }, 3*time.Second)
	}
}

func lldJSON(v any) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

type mountEntry struct{ dev, dir, fstype, opts string }

// mounts reads /proc/mounts; octal escapes such as \040 are undone.
func (r *itemReader) mounts() ([]mountEntry, error) {
	b, err := os.ReadFile(r.path("/proc/mounts"))
	if err != nil {
		return nil, err
	}
	var out []mountEntry
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		out = append(out, mountEntry{unescapeMount(f[0]), unescapeMount(f[1]), f[2], f[3]})
	}
	return out, nil
}

func itemFSDiscovery(_ context.Context, r *itemReader, _ []string) (string, error) {
	ms, err := r.mounts()
	if err != nil {
		return "", err
	}
	out := []map[string]string{}
	for _, m := range ms {
		out = append(out, map[string]string{"{#FSNAME}": m.dir, "{#FSTYPE}": m.fstype, "{#FSDRIVETYPE}": "fixed", "{#FSOPTIONS}": m.opts})
	}
	return lldJSON(out)
}

// itemFSGet gives every file system with its usage, as vfs.fs.get of the
// Zabbix agent.
func itemFSGet(_ context.Context, r *itemReader, _ []string) (string, error) {
	ms, err := r.mounts()
	if err != nil {
		return "", err
	}
	type usage struct {
		Total uint64  `json:"total"`
		Free  uint64  `json:"free"`
		Used  uint64  `json:"used"`
		PFree float64 `json:"pfree"`
		PUsed float64 `json:"pused"`
	}
	type fsInfo struct {
		FSName  string `json:"fsname"`
		FSType  string `json:"fstype"`
		Options string `json:"options"`
		Bytes   usage  `json:"bytes"`
		Inodes  usage  `json:"inodes"`
	}
	out := []fsInfo{}
	for _, m := range ms {
		st, ok := statfs(r.path(m.dir))
		if !ok {
			continue
		}
		fi := fsInfo{FSName: m.dir, FSType: m.fstype, Options: m.opts}
		fi.Bytes = usageOf(st.size, st.free, st.avail)
		if total, free, ok := statInodes(r.path(m.dir)); ok {
			fi.Inodes = usageOf(total, free, free)
		}
		out = append(out, fi)
	}
	return lldJSON(out)
}

func usageOf(total, free, avail uint64) struct {
	Total uint64  `json:"total"`
	Free  uint64  `json:"free"`
	Used  uint64  `json:"used"`
	PFree float64 `json:"pfree"`
	PUsed float64 `json:"pused"`
} {
	u := struct {
		Total uint64  `json:"total"`
		Free  uint64  `json:"free"`
		Used  uint64  `json:"used"`
		PFree float64 `json:"pfree"`
		PUsed float64 `json:"pused"`
	}{Total: total, Free: avail}
	if free <= total {
		u.Used = total - free
	}
	// As the Zabbix agent: the space for root only does not count.
	if d := u.Used + avail; d > 0 {
		u.PUsed = float64(u.Used) * 100 / float64(d)
		u.PFree = 100 - u.PUsed
	}
	return u
}

func (r *itemReader) dirNames(p string) ([]string, error) {
	ents, err := os.ReadDir(r.path(p))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range ents {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out, nil
}

func itemIfDiscovery(_ context.Context, r *itemReader, _ []string) (string, error) {
	names, err := r.dirNames("/sys/class/net")
	if err != nil {
		return "", err
	}
	out := []map[string]string{}
	for _, n := range names {
		out = append(out, map[string]string{"{#IFNAME}": n})
	}
	return lldJSON(out)
}

func itemDevDiscovery(_ context.Context, r *itemReader, _ []string) (string, error) {
	names, err := r.dirNames("/sys/block")
	if err != nil {
		return "", err
	}
	out := []map[string]string{}
	for _, n := range names {
		typ := "disk"
		if _, err := os.Stat(filepath.Join(r.path("/sys/block"), n, "partition")); err == nil {
			typ = "partition"
		}
		out = append(out, map[string]string{"{#DEVNAME}": n, "{#DEVTYPE}": typ})
	}
	return lldJSON(out)
}

func itemCPUDiscovery(_ context.Context, r *itemReader, _ []string) (string, error) {
	b, err := os.ReadFile(r.path("/proc/stat"))
	if err != nil {
		return "", err
	}
	out := []map[string]any{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || !strings.HasPrefix(f[0], "cpu") || f[0] == "cpu" {
			continue
		}
		n, err := strconv.Atoi(strings.TrimPrefix(f[0], "cpu"))
		if err != nil {
			continue
		}
		out = append(out, map[string]any{"{#CPU.NUMBER}": n, "{#CPU.STATUS}": "online"})
	}
	return lldJSON(out)
}

// itemUnitDiscovery lists systemd units: systemd.unit.discovery[service].
func itemUnitDiscovery(ctx context.Context, r *itemReader, p []string) (string, error) {
	typ := param(p, 0)
	if typ == "" {
		typ = "service"
	}
	if typ != "all" && !unitPropRe.MatchString(typ) {
		return "", errors.New("ongeldig unittype")
	}
	args := []string{"list-units", "--all", "--plain", "--no-legend", "--no-pager"}
	if typ != "all" {
		args = append(args, "--type="+typ)
	}
	b, err := r.exec(ctx, "systemctl", args...)
	if err != nil {
		return "", errors.New("systemctl list-units mislukt")
	}
	out := []map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		out = append(out, map[string]string{
			"{#UNIT.NAME}": f[0], "{#UNIT.LOADSTATE}": f[1], "{#UNIT.ACTIVESTATE}": f[2], "{#UNIT.SUBSTATE}": f[3],
			"{#UNIT.DESCRIPTION}": strings.Join(f[4:], " "),
		})
	}
	return lldJSON(out)
}

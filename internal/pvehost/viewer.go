package pvehost

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

// viewerReads are the reads of the Proxmox API for a read-only user: the
// state and the settings the pages of Proxmox show. The API has many more,
// such as files in a VM or a backup and calls that contact an address from
// the request. Those, and paths that a newer Proxmox adds, are for
// administrators until they are in this list.
var viewerReads = regexp.MustCompile(`^/(` + strings.Join([]string{
	`version|nodes`,
	`(pools|storage)(/[^/]+)?`,
	`cluster/(status|resources|tasks|log|nextid|options)`,
	`cluster/acme/(account|directories)`,
	`cluster/backup(/[^/]+(/included_volumes)?)?`,
	`cluster/backup-info/not-backed-up`,
	`cluster/ceph/(status|metadata|flags)`,
	`cluster/config/(apiversion|nodes|qdevice|totem)`,
	`cluster/ha/(status/(current|manager_status)|(resources|groups|rules)(/[^/]+)?)`,
	`cluster/mapping/(pci|usb|dir)(/[^/]+)?`,
	`cluster/replication(/[^/]+)?`,
	`cluster/sdn/zones(/[^/]+)?`,
	`cluster/sdn/vnets(/[^/]+(/subnets(/[^/]+)?)?)?`,
	`(cluster|nodes/[^/]+(/(qemu|lxc)/[^/]+)?)/firewall/.+`,
	`nodes/[^/]+/(status|version|time|dns|hosts|netstat|config|aplinfo|journal|syslog|rrddata|qemu|lxc)`,
	`nodes/[^/]+/apt/(update|versions)`,
	`nodes/[^/]+/capabilities/qemu/(cpu|machines)`,
	`nodes/[^/]+/ceph/(status|osd|mon|mds|mgr|fs|pool|rules|crush|log)`,
	`nodes/[^/]+/disks/(list|smart|lvm|lvmthin|directory|zfs(/[^/]+)?)`,
	`nodes/[^/]+/hardware/(usb|pci(/[^/]+(/mdev)?)?)`,
	`nodes/[^/]+/network(/[^/]+)?`,
	`nodes/[^/]+/replication(/[^/]+/(status|log))?`,
	`nodes/[^/]+/sdn/zones(/[^/]+(/content)?)?`,
	`nodes/[^/]+/services(/[^/]+(/state)?)?`,
	`nodes/[^/]+/storage(/[^/]+/(status|content|prunebackups|rrddata))?`,
	`nodes/[^/]+/tasks(/[^/]+/(status|log))?`,
	`nodes/[^/]+/(qemu|lxc)/[^/]+/(config|pending|status/current|snapshot|feature|migrate|interfaces|rrddata)`,
	`nodes/[^/]+/qemu/[^/]+/agent/(info|network-get-interfaces|get-(fsinfo|host-name|osinfo|time|timezone|vcpus))`,
}, `|`) + `)$`)

// viewerMay says whether a read-only user may read this path.
func viewerMay(path string) bool { return viewerReads.MatchString(path) }

// hidden stands for a value a read-only user does not see.
const hidden = "•••"

var (
	ctSettings = regexp.MustCompile(`^/nodes/[^/]+/lxc/[^/]+/(config|pending)$`)
	urlSecret  = regexp.MustCompile(`(://[^\s/@:]*:)[^\s/]+@`)
)

// forViewer takes out what a read-only user does not see of an allowed path:
// the values of the environment of a container, as with Docker, and the
// password of the proxy of the datacenter.
func forViewer(path string, data json.RawMessage) json.RawMessage {
	proxy := path == "/cluster/options"
	if !proxy && !ctSettings.MatchString(path) {
		return data
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return json.RawMessage("null")
	}
	if m, ok := v.(map[string]any); ok && proxy {
		if s, ok := m["http_proxy"].(string); ok {
			m["http_proxy"] = urlSecret.ReplaceAllString(s, "${1}"+hidden+"@")
		}
	} else {
		hideEnv(v)
	}
	out, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return out
}

// hideEnv does the settings of a container and the list of its pending
// changes ({"key": "env", "value": …, "pending": …}).
func hideEnv(v any) {
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if m, ok := e.(map[string]any); ok && m["key"] == "env" {
				m["value"], m["pending"] = envNames(m["value"]), envNames(m["pending"])
			}
		}
	case map[string]any:
		if e, ok := x["env"]; ok {
			x["env"] = envNames(e)
		}
		// Settings of LXC itself: [["lxc.environment", "NAME=value"], …].
		list, _ := x["lxc"].([]any)
		for _, e := range list {
			if kv, ok := e.([]any); ok && len(kv) == 2 {
				if k, _ := kv[0].(string); strings.HasPrefix(k, "lxc.environment") {
					kv[1] = envNames(kv[1])
				}
			}
		}
	}
}

// envNames keeps the names of variables, which Proxmox separates with NUL.
func envNames(v any) any {
	s, ok := v.(string)
	if !ok || s == "" {
		return v
	}
	list := strings.Split(s, "\x00")
	for i, e := range list {
		name, _, _ := strings.Cut(e, "=")
		list[i] = name + "=" + hidden
	}
	return strings.Join(list, "\x00")
}

package pvehost

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestViewerMay(t *testing.T) {
	for _, p := range []string{
		"/version", "/nodes", "/storage", "/storage/local", "/pools", "/cluster/resources", "/cluster/options", "/cluster/nextid",
		"/cluster/tasks", "/cluster/backup", "/cluster/backup-info/not-backed-up", "/cluster/replication", "/cluster/ha/status/current",
		"/cluster/ha/resources", "/cluster/ha/rules", "/cluster/ha/groups", "/cluster/sdn/zones", "/cluster/sdn/vnets",
		"/cluster/sdn/vnets/lan/subnets", "/cluster/acme/account", "/cluster/firewall/options", "/cluster/firewall/groups/web",
		"/nodes/pve1/firewall/rules", "/nodes/pve1/lxc/101/firewall/ipset/beheer", "/nodes/pve1/qemu/105/firewall/log",
		"/nodes/pve1/status", "/nodes/pve1/config", "/nodes/pve1/journal", "/nodes/pve1/aplinfo", "/nodes/pve1/network",
		"/nodes/pve1/network/vmbr0", "/nodes/pve1/disks/list", "/nodes/pve1/disks/smart", "/nodes/pve1/disks/zfs/tank",
		"/nodes/pve1/disks/lvmthin", "/nodes/pve1/storage", "/nodes/pve1/storage/local/content", "/nodes/pve1/tasks",
		"/nodes/pve1/tasks/UPID:pve1:0001:0002:66E5:vzdump:101:root@pam:/log", "/nodes/pve1/lxc/101/config",
		"/nodes/pve1/lxc/101/interfaces", "/nodes/pve1/qemu/105/pending", "/nodes/pve1/qemu/105/migrate", "/nodes/pve1/qemu/105/snapshot",
		"/nodes/pve1/qemu/105/status/current", "/nodes/pve1/qemu/105/agent/network-get-interfaces",
	} {
		if !viewerMay(p) {
			t.Errorf("%s: a viewer sees this on the pages", p)
		}
	}
	for _, p := range []string{
		"/access/users", "/access", "/cluster/acme/plugins", "/cluster/acme/plugins/dns", "/cluster/acme/account/default",
		"/cluster/acme/tos", "/cluster/acme/meta", "/cluster/notifications/endpoints/webhook", "/cluster/sdn/dns/pdns",
		"/cluster/sdn/ipams/netbox", "/cluster/metrics/server/influx", "/cluster/config/join", "/cluster/jobs/realm-sync",
		"/nodes/pve1/certificates/info", "/nodes/pve1/report", "/nodes/pve1/subscription", "/nodes/pve1/query-url-metadata",
		"/nodes/pve1/scan/cifs", "/nodes/pve1/ceph/cfg/db", "/nodes/pve1/vzdump/extractconfig", "/nodes/pve1/vncwebsocket",
		"/nodes/pve1/storage/pbs/file-restore/list", "/nodes/pve1/storage/pbs/file-restore/download",
		"/nodes/pve1/qemu/105/agent/file-read", "/nodes/pve1/qemu/105/agent/exec-status", "/nodes/pve1/qemu/105/agent/get-users",
		"/nodes/pve1/qemu/105/cloudinit/dump", "/nodes/pve1/qemu/105/snapshot/s1/config", "/nodes/pve1/qemu/105/vncwebsocket",
		"/nodes/pve1/qemu/firewall", "/something/new", "//nodes", "/nodes/pve1/status/", "",
	} {
		if viewerMay(p) {
			t.Errorf("%s: only for administrators", p)
		}
	}
}

func TestForViewer(t *testing.T) {
	const ct = "/nodes/pve1/lxc/101/config"
	cases := []struct{ name, path, in, want string }{
		{"environment of a container", ct, `{"env":"TZ=Europe/Brussels\u0000PW=geheim=1\u0000LEEG=","memory":2147483648}`,
			`{"env":"TZ=•••\u0000PW=•••\u0000LEEG=•••","memory":2147483648}`},
		{"settings of LXC", ct, `{"lxc":[["lxc.environment","PW=geheim"],["lxc.environment.runtime","PW=geheim"],["lxc.mount.entry","/a b"]]}`,
			`{"lxc":[["lxc.environment","PW=•••"],["lxc.environment.runtime","PW=•••"],["lxc.mount.entry","/a b"]]}`},
		{"pending changes", "/nodes/pve1/lxc/101/pending", `[{"key":"env","pending":"PW=geheim"},{"key":"cores","value":2}]`,
			`[{"key":"env","pending":"PW=•••","value":null},{"key":"cores","value":2}]`},
		{"proxy with a password", "/cluster/options", `{"http_proxy":"http://proxy:geheim@10.0.0.9:3128","keyboard":"nl-be"}`,
			`{"http_proxy":"http://proxy:•••@10.0.0.9:3128","keyboard":"nl-be"}`},
		{"proxy without one", "/cluster/options", `{"http_proxy":"http://10.0.0.9:3128"}`, `{"http_proxy":"http://10.0.0.9:3128"}`},
		{"no container", ct, `null`, `null`},
		{"no JSON", ct, `PW=geheim`, `null`},
		{"another path stays as it is", "/cluster/resources", `[ {"id":"node/pve1"} ]`, `[ {"id":"node/pve1"} ]`},
	}
	for _, c := range cases {
		got := string(forViewer(c.path, json.RawMessage(c.in)))
		if got != c.want || strings.Contains(got, "geheim") {
			t.Errorf("%s:\n got %s\nwant %s", c.name, got, c.want)
		}
	}
}

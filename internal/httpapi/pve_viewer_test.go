package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

// TestPVEViewerReads: a read-only user reads what the pages of Proxmox show,
// without the environment of a container and the password of a proxy. The
// rest is for administrators and does not reach the host.
func TestPVEViewerReads(t *testing.T) {
	e, c := adminClient(t)
	pve, _, _ := newPVE(t)
	sim := &pveSim{t: t, pve: pve}
	sim.extra = func(cmd string, out io.Writer) (int, bool) {
		for prefix, answer := range map[string]string{
			"pvesh get /nodes/pve1/qemu/105/agent/file-read ":              `{"content":"geheim"}`,
			"pvesh get /nodes/pve1/qemu/105/agent/exec-status ":            `{"exited":1,"out-data":"geheim"}`,
			"pvesh get /nodes/pve1/qemu/105/cloudinit/dump ":               `"#cloud-config\npassword: $5$geheim"`,
			"pvesh get /nodes/pve1/vzdump/extractconfig ":                  `"cipassword: geheim"`,
			"pvesh get /nodes/pve1/storage/pbs/file-restore/download ":     `"geheim"`,
			"pvesh get /nodes/pve1/report ":                                `"user:geheim@pve"`,
			"pvesh get /nodes/pve1/query-url-metadata ":                    `{"filename":"geheim"}`,
			"pvesh get /cluster/notifications/endpoints/webhook ":          `[{"url":"https://hooks.example.com/geheim"}]`,
			"pvesh get /cluster/sdn/dns/pdns ":                             `{"key":"geheim"}`,
			"pvesh get /cluster/options ":                                  `{"tag-style":"color-map=prod:ff0000","http_proxy":"http://proxy:geheim@10.0.0.9:3128"}`,
			"pvesh get /nodes/pve1/lxc/101/config ":                        `{"hostname":"web-01","env":"TZ=Europe/Brussels\u0000DB_PASSWORD=geheim","lxc":[["lxc.environment","TOKEN=geheim"],["lxc.apparmor.profile","unconfined"]]}`,
			"pvesh get /nodes/pve1/lxc/101/pending ":                       `[{"key":"env","value":"DB_PASSWORD=geheim","pending":"DB_PASSWORD=geheim"},{"key":"cores","value":2}]`,
			"pvesh get /nodes/pve1/qemu/105/agent/network-get-interfaces ": `{"result":[{"name":"eth0"}]}`,
			"pvesh get /cluster/firewall/groups ":                          `[{"group":"web"}]`,
		} {
			if strings.HasPrefix(cmd, prefix) {
				_, _ = io.WriteString(out, answer)
				return 0, true
			}
		}
		if strings.HasPrefix(cmd, "pvesh get /cluster/status ") {
			_, _ = io.WriteString(out, `[{"type":"cluster","name":"thuislab","quorate":1},{"type":"node","name":"pve1","online":1}]`)
			return 0, true
		}
		return 0, false
	}
	startPVEHost(t, e, c, sim, []byte("x"))
	eventually(t, "datacenter", func() bool {
		var dcs struct {
			Items []struct {
				ID  string  `json:"id"`
				Via *string `json:"via"`
			} `json:"items"`
		}
		c.do("GET", "/api/v1/pve/datacenters", nil, &dcs)
		return len(dcs.Items) == 1 && dcs.Items[0].ID == "thuislab" && dcs.Items[0].Via != nil
	})
	e.createUser("kijker", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	if s, _, _ := v.login("kijker", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("login: %d", s)
	}
	read := func(path string, params map[string]string) string {
		q := url.Values{"path": {path}}
		if params != nil {
			b, _ := json.Marshal(params)
			q.Set("params", string(b))
		}
		return "/api/v1/pve/datacenters/thuislab/api?" + q.Encode()
	}
	for path, params := range map[string]map[string]string{
		"/nodes/pve1/qemu/105/agent/file-read":          {"file": "/srv/notes"},
		"/nodes/pve1/qemu/105/agent/exec-status":        {"pid": "812"},
		"/nodes/pve1/qemu/105/cloudinit/dump":           {"type": "user"},
		"/nodes/pve1/vzdump/extractconfig":              {"volume": "pbs:backup/vm/105/x"},
		"/nodes/pve1/storage/pbs/file-restore/download": {"volume": "pbs:backup/vm/105/x", "filepath": "L3Nydi9ub3Rlcw=="},
		"/nodes/pve1/report":                            nil,
		"/nodes/pve1/query-url-metadata":                {"url": "http://10.0.0.9/"},
		"/cluster/notifications/endpoints/webhook":      nil,
		"/cluster/sdn/dns/pdns":                         nil,
	} {
		if s, _, body := v.get(read(path, params)); s != http.StatusBadRequest || strings.Contains(body, "geheim") {
			t.Errorf("viewer %s: %d %s", path, s, body)
		}
		if n := sim.called("pvesh get " + path + " "); len(n) != 0 {
			t.Errorf("viewer %s reached the host: %v", path, n)
		}
		if s, _, body := c.get(read(path, params)); s != http.StatusOK || !strings.Contains(body, "geheim") {
			t.Errorf("administrator %s: %d %s", path, s, body)
		}
	}
	// What the pages show stays, without the values of the environment. The
	// administrator reads first, so the answer also comes from the cache.
	for path, want := range map[string]string{
		"/cluster/options":                                  "color-map=prod:ff0000",
		"/nodes/pve1/lxc/101/config":                        "unconfined",
		"/nodes/pve1/lxc/101/pending":                       "cores",
		"/cluster/firewall/groups":                          "web",
		"/nodes/pve1/qemu/105/agent/network-get-interfaces": "eth0",
	} {
		s, _, all := c.get(read(path, nil))
		if s != http.StatusOK || !strings.Contains(all, want) {
			t.Errorf("administrator %s: %d %s", path, s, all)
		}
		if s, _, body := v.get(read(path, nil)); s != http.StatusOK || !strings.Contains(body, want) || strings.Contains(body, "geheim") {
			t.Errorf("viewer %s: %d %s", path, s, body)
		}
	}
}

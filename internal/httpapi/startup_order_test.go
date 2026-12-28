package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/bootorder"
	"github.com/Jonasz1996/clusterforge/internal/proxmox/pvefake"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

type startupSetting struct {
	Order int `json:"order"`
	Up    int `json:"up"`
	Down  int `json:"down"`
}

func (s startupSetting) String() string {
	return bootorder.Startup{Order: s.Order, Up: s.Up, Down: s.Down}.String()
}

type startupLink struct {
	VMID  int      `json:"vmid"`
	Guest string   `json:"guest"`
	What  []string `json:"what"`
}

type startupGuest struct {
	VMID     int            `json:"vmid"`
	Type     string         `json:"type"`
	Name     string         `json:"name"`
	NodeID   *string        `json:"node_id"`
	Cluster  string         `json:"cluster"`
	OnBoot   bool           `json:"onboot"`
	State    string         `json:"state"`
	Pin      string         `json:"pin"`
	Current  startupSetting `json:"current"`
	Proposed startupSetting `json:"proposed"`
	Needs    []startupLink  `json:"needs"`
	NeededBy []startupLink  `json:"needed_by"`
	Notes    []string       `json:"notes"`
}

type startupHost struct {
	ConnectionID string         `json:"connection_id"`
	Connection   string         `json:"connection"`
	Host         string         `json:"host"`
	Online       bool           `json:"online"`
	Changes      int            `json:"changes"`
	Guests       []startupGuest `json:"guests"`
}

// plan gives the guests in the order of the page, as "vmid:state:proposed".
func (h startupHost) plan() string {
	var out []string
	for _, g := range h.Guests {
		out = append(out, fmt.Sprintf("%d:%s:%s", g.VMID, g.State, g.Proposed))
	}
	return strings.Join(out, " ")
}

func (h startupHost) guest(t *testing.T, vmid int) startupGuest {
	t.Helper()
	for _, g := range h.Guests {
		if g.VMID == vmid {
			return g
		}
	}
	t.Fatalf("guest %d is not on %s: %s", vmid, h.Host, h.plan())
	return startupGuest{}
}

type startupView struct {
	DelaySeconds    int           `json:"delay_seconds"`
	MaxDelaySeconds int           `json:"max_delay_seconds"`
	Hosts           []startupHost `json:"hosts"`
}

func (v startupView) host(t *testing.T, name string) startupHost {
	t.Helper()
	for _, h := range v.Hosts {
		if h.Host == name {
			return h
		}
	}
	t.Fatalf("host %s is not in the view: %+v", name, v)
	return startupHost{}
}

func startupNow(t *testing.T, c *client, query string) startupView {
	t.Helper()
	var v startupView
	if s := c.do("GET", "/api/v1/startup-order"+query, nil, &v); s != http.StatusOK {
		t.Fatalf("start order: %d", s)
	}
	return v
}

func TestStartupOrder(t *testing.T) {
	e, c := adminClient(t)
	ctx := context.Background()
	const base = "/api/v1/startup-order"

	// Off until an administrator turns the plugin on.
	var off struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if s := c.do("GET", base, nil, &off); s != http.StatusNotFound || off.Error+off.Code != "plugin_off" {
		t.Fatalf("plugin off: %d %+v", s, off)
	}
	if s := c.do("PUT", "/api/v1/plugins/"+bootorder.Plugin, map[string]any{"enabled": true}, nil); s != http.StatusOK {
		t.Fatalf("plugin on: %d", s)
	}
	// Without a Proxmox connection there is nothing to order.
	if v := startupNow(t, c, ""); len(v.Hosts) != 0 || v.DelaySeconds != bootorder.DefaultDelay || v.MaxDelaySeconds != bootorder.MaxDelay {
		t.Fatalf("empty view: %+v", v)
	}

	// pve1: a database VM, an application and a proxy that need each other
	// in a row, a guest of its own, one under Proxmox HA and one that does
	// not start at boot (101, from newPVE). pve2: the second database node
	// and a cache.
	pve, srv, fp := newPVE(t)
	boot := map[string]string{"onboot": "1"}
	pve.AddGuest(pvefake.Guest{Type: "qemu", VMID: 110, Name: "db01", Node: "pve1", Status: "running", Config: map[string]string{"onboot": "1"}})
	pve.AddGuest(pvefake.Guest{Type: "lxc", VMID: 111, Name: "app01", Node: "pve1", Status: "running", Config: map[string]string{"onboot": "1"}})
	pve.AddGuest(pvefake.Guest{Type: "lxc", VMID: 112, Name: "proxy01", Node: "pve1", Status: "running", Config: map[string]string{"onboot": "1", "startup": "order=5,down=120"}})
	pve.AddGuest(pvefake.Guest{Type: "lxc", VMID: 113, Name: "router", Node: "pve1", Status: "running", Config: map[string]string{"onboot": "1"}})
	pve.AddGuest(pvefake.Guest{Type: "qemu", VMID: 114, Name: "ha01", Node: "pve1", Status: "running", HAState: "started", Config: boot})
	pve.AddGuest(pvefake.Guest{Type: "lxc", VMID: 120, Name: "db02", Node: "pve2", Status: "running", Config: map[string]string{"onboot": "1"}})
	pve.AddGuest(pvefake.Guest{Type: "lxc", VMID: 121, Name: "cache01", Node: "pve2", Status: "running", Config: map[string]string{"onboot": "1"}})

	var conn pveConn
	if s := c.do("POST", "/api/v1/proxmox", map[string]any{
		"name": "Thuislab", "api_url": srv.URL, "token_id": "clusterforge@pve!cf", "token_secret": "geheim-secret", "tls_fingerprint": fp,
	}, &conn); s != http.StatusCreated {
		t.Fatalf("connect: %d", s)
	}
	connID := uuid.MustParse(conn.ID)
	var db struct{ ID string }
	if s := c.do("POST", "/api/v1/clusters", map[string]any{"slug": "db", "name": "Database", "type": "keepalived", "environment": "prod"}, &db); s != http.StatusCreated {
		t.Fatalf("cluster: %d", s)
	}
	nodes := map[string]string{}
	for _, n := range []struct {
		name    string
		vmid    int
		cluster string
	}{{"db01", 110, db.ID}, {"db02", 120, db.ID}, {"app01", 111, ""}, {"proxy01", 112, ""}, {"cache01", 121, ""}, {"ha01", 114, ""}} {
		body := map[string]any{"hostname": n.name, "proxmox": map[string]any{"connection_id": conn.ID, "vmid": n.vmid}}
		if n.cluster != "" {
			body["cluster_id"] = n.cluster
		}
		var out struct{ ID string }
		if s := c.do("POST", "/api/v1/nodes", body, &out); s != http.StatusCreated {
			t.Fatalf("node %s: %d", n.name, s)
		}
		nodes[n.name] = out.ID
	}
	if s := c.do("POST", "/api/v1/proxmox/"+conn.ID+"/sync", nil, nil); s != http.StatusOK {
		t.Fatalf("sync: %d", s)
	}

	// Until the configurations are read, ClusterForge does not know what
	// starts at boot.
	v := startupNow(t, c, "")
	if h := v.host(t, "pve1"); h.Connection != "Thuislab" || !h.Online || h.Changes != 0 || h.guest(t, 110).State != bootorder.StateUnread {
		t.Fatalf("before the read: %+v", h)
	}
	if err := e.pve.ReadConfigs(ctx, connID); err != nil {
		t.Fatal(err)
	}
	// Without dependencies every guest keeps its setting; the template is
	// not on the page.
	v = startupNow(t, c, "")
	if got, want := v.host(t, "pve1").plan(), "112:free:order=5,down=120 110:free: 111:free: 113:free: 114:ha: 101:off:"; got != want {
		t.Fatalf("pve1 without dependencies:\n got %s\nwant %s", got, want)
	}
	if got, want := v.host(t, "pve2").plan(), "120:free: 121:free: 102:off: 200:off:"; got != want {
		t.Fatalf("pve2 without dependencies:\n got %s\nwant %s", got, want)
	}
	var er apiErr
	apply := map[string]any{"connection_id": conn.ID, "host": "pve1"}
	if s := c.do("POST", base+"/apply", apply, &er); s != http.StatusConflict || !strings.Contains(er.Message, "staat al goed") {
		t.Fatalf("apply with nothing to do: %d %+v", s, er)
	}

	// The proxy needs the application, the application needs the database
	// cluster, a cache on the other host and a service on the guest under
	// Proxmox HA.
	svc := func(name, kind string, where map[string]any) string {
		t.Helper()
		body := map[string]any{"name": name, "kind": kind}
		for k, val := range where {
			body[k] = val
		}
		var out struct{ ID string }
		if s := c.do("POST", "/api/v1/services", body, &out); s != http.StatusCreated {
			t.Fatalf("service %s: %d", name, s)
		}
		return out.ID
	}
	needs := func(from, to string) string {
		t.Helper()
		var out struct{ ID string }
		if s := c.do("POST", "/api/v1/dependencies", map[string]any{"from_service_id": from, "to_service_id": to}, &out); s != http.StatusCreated {
			t.Fatalf("dependency: %d", s)
		}
		return out.ID
	}
	postgres := svc("postgres", "database", map[string]any{"cluster_id": db.ID})
	app := svc("app", "app", map[string]any{"node_id": nodes["app01"]})
	proxy := svc("proxy", "web", map[string]any{"node_id": nodes["proxy01"]})
	cache := svc("cache", "cache", map[string]any{"node_id": nodes["cache01"]})
	sso := svc("sso", "app", map[string]any{"node_id": nodes["ha01"]})
	needs(app, postgres)
	proxyDep := needs(proxy, app)
	cacheDep := needs(app, cache)
	needs(app, sso)

	v = startupNow(t, c, "")
	h := v.host(t, "pve1")
	if got, want := h.plan(), "110:change:order=2,up=30 111:change:order=3,up=30 112:change:order=4,down=120 113:free: 114:ha: 101:off:"; got != want || h.Changes != 3 {
		t.Fatalf("pve1:\n got %s (%d changes)\nwant %s", got, h.Changes, want)
	}
	// The second database node has nobody on its host that waits for it.
	if h2 := v.host(t, "pve2"); h2.Changes != 0 || h2.guest(t, 120).State != bootorder.StateFree || h2.guest(t, 120).Cluster != "Database" {
		t.Fatalf("pve2: %s", h2.plan())
	}
	a := h.guest(t, 111)
	if len(a.Needs) != 1 || a.Needs[0].VMID != 110 || a.Needs[0].Guest != "db01" || !slices.Equal(a.Needs[0].What, []string{"app in app01 → postgres in Database"}) ||
		len(a.NeededBy) != 1 || a.NeededBy[0].VMID != 112 || a.Name != "app01" || a.Type != "lxc" || !a.OnBoot || a.NodeID == nil || *a.NodeID != nodes["app01"] {
		t.Fatalf("app01: %+v", a)
	}
	// What the order cannot do is said: a provider on another host and one
	// that Proxmox HA starts.
	wantNotes := []string{
		"app in app01 → cache in cache01: draait op een andere host (pve2); tussen hosts kan Proxmox geen volgorde afdwingen",
		"app in app01 → sso in ha01: kan niet wachten op ha01, want die wordt door Proxmox HA gestart",
	}
	if !slices.Equal(a.Notes, wantNotes) {
		t.Fatalf("notes of app01:\n got %q\nwant %q", a.Notes, wantNotes)
	}
	en := startupNow(t, c, "?lang=en").host(t, "pve1").guest(t, 111)
	if len(en.Notes) != 2 || !strings.Contains(en.Notes[0], "runs on another host (pve2)") || !strings.Contains(en.Notes[1], "cannot wait for ha01") ||
		!strings.Contains(en.Notes[1], "Proxmox HA starts it") {
		t.Fatalf("notes of app01 in English: %q", en.Notes)
	}

	// A need that ClusterForge found itself and nobody confirmed yet counts
	// too, and says what it is.
	if _, err := e.pool.Exec(ctx, `UPDATE service_dependencies SET state = 'suggested' WHERE id = $1`, cacheDep); err != nil {
		t.Fatal(err)
	}
	if n := startupNow(t, c, "").host(t, "pve1").guest(t, 111).Notes; len(n) != 2 || !strings.HasPrefix(n[0], "app in app01 → cache in cache01 (voorgesteld): draait op een andere host") {
		t.Fatalf("a suggested need: %q", n)
	}
	if n := startupNow(t, c, "?lang=en").host(t, "pve1").guest(t, 111).Notes; len(n) != 2 || !strings.HasPrefix(n[0], "app in app01 → cache in cache01 (suggested): runs on another host") {
		t.Fatalf("a suggested need in English: %q", n)
	}

	// A viewer sees the plan but changes nothing.
	e.createUser("piet", "een-lang-wachtwoord", store.UserRoleViewer)
	piet := e.client()
	if s, _, _ := piet.login("piet", "een-lang-wachtwoord", ""); s != http.StatusOK {
		t.Fatalf("piet login: %d", s)
	}
	pin := func(vmid int) string { return fmt.Sprintf("%s/guests/%s/%d", base, conn.ID, vmid) }
	if s := piet.do("GET", base, nil, nil); s != http.StatusOK {
		t.Fatalf("viewer reads: %d", s)
	}
	if s := piet.do("PUT", base+"/settings", map[string]any{"delay_seconds": 10}, nil); s != http.StatusForbidden {
		t.Fatalf("viewer sets the wait: %d", s)
	}
	if s := piet.do("PUT", pin(113), map[string]any{"pin": "first"}, nil); s != http.StatusForbidden {
		t.Fatalf("viewer pins: %d", s)
	}
	if s := piet.do("POST", base+"/apply", apply, nil); s != http.StatusForbidden {
		t.Fatalf("viewer applies: %d", s)
	}

	// What the page refuses.
	for what, tc := range map[string]struct {
		method, path string
		body         map[string]any
		status       int
		message      string
	}{
		"negative wait":   {"PUT", base + "/settings", map[string]any{"delay_seconds": -1}, http.StatusBadRequest, "tussen 0 en 600"},
		"long wait":       {"PUT", base + "/settings", map[string]any{"delay_seconds": 601}, http.StatusBadRequest, "tussen 0 en 600"},
		"no wait":         {"PUT", base + "/settings", map[string]any{}, http.StatusBadRequest, "wachttijd"},
		"unknown pin":     {"PUT", pin(113), map[string]any{"pin": "last"}, http.StatusBadRequest, "kies vanzelf"},
		"unknown guest":   {"PUT", pin(999), map[string]any{"pin": "first"}, http.StatusNotFound, "kent ClusterForge niet"},
		"a template":      {"PUT", pin(9000), map[string]any{"pin": "first"}, http.StatusNotFound, "kent ClusterForge niet"},
		"unknown host":    {"POST", base + "/apply", map[string]any{"connection_id": conn.ID, "host": "pve9"}, http.StatusNotFound, "kent ClusterForge niet"},
		"unknown cluster": {"POST", base + "/apply", map[string]any{"connection_id": uuid.NewString(), "host": "pve1"}, http.StatusNotFound, "kent ClusterForge niet"},
	} {
		er = apiErr{}
		if s := c.do(tc.method, tc.path, tc.body, &er); s != tc.status || !strings.Contains(er.Message, tc.message) {
			t.Fatalf("%s: %d %+v", what, s, er)
		}
	}
	er = apiErr{}
	if s := c.do("PUT", base+"/settings?lang=en", map[string]any{"delay_seconds": 601}, &er); s != http.StatusBadRequest || !strings.Contains(er.Message, "between 0 and 600 seconds") {
		t.Fatalf("long wait in English: %d %+v", s, er)
	}

	// Another wait changes the proposal for the guests others wait for.
	if s := c.do("PUT", base+"/settings", map[string]any{"delay_seconds": 45}, nil); s != http.StatusNoContent {
		t.Fatalf("set the wait: %d", s)
	}
	// The router goes first; the proxy stays as it is.
	if s := c.do("PUT", pin(113), map[string]any{"pin": "first"}, nil); s != http.StatusNoContent {
		t.Fatalf("pin the router: %d", s)
	}
	if s := c.do("PUT", pin(112), map[string]any{"pin": "keep"}, nil); s != http.StatusNoContent {
		t.Fatalf("leave the proxy alone: %d", s)
	}
	v = startupNow(t, c, "")
	h = v.host(t, "pve1")
	if got, want := h.plan(), "113:change:order=1,up=45 110:change:order=2,up=45 111:change:order=3 112:keep:order=5,down=120 114:ha: 101:off:"; got != want ||
		h.Changes != 3 || v.DelaySeconds != 45 || h.guest(t, 113).Pin != "first" || h.guest(t, 112).Pin != "keep" {
		t.Fatalf("with pins:\n got %s (%d changes)\nwant %s", got, h.Changes, want)
	}
	// Back to the dependencies for the proxy; the same pin twice is one
	// line in the log.
	if s := c.do("PUT", pin(112), map[string]any{"pin": ""}, nil); s != http.StatusNoContent {
		t.Fatalf("proxy back to the dependencies: %d", s)
	}
	if s := c.do("PUT", pin(113), map[string]any{"pin": "first"}, nil); s != http.StatusNoContent {
		t.Fatalf("pin the router again: %d", s)
	}

	// The role the connection page proposes for the token does not let it
	// change the start order: Proxmox asks VM.Config.Options, and Sys.Modify
	// too for a VM. Applying says so before it starts a task.
	pve.SetPrivs("VM.Audit", "VM.PowerMgmt")
	er = apiErr{}
	if s := c.do("POST", base+"/apply", apply, &er); s != http.StatusConflict || !strings.Contains(er.Message, "het API-token van Thuislab") ||
		!strings.Contains(er.Message, "de rechten VM.Config.Options, Sys.Modify ontbreken. Geef ze aan de rol") ||
		!strings.Contains(er.Message, `pveum role modify ClusterForge --append 1 --privs "VM.Config.Options Sys.Modify"`) {
		t.Fatalf("apply without the privileges: %d %+v", s, er)
	}
	pve.SetPrivs("VM.Audit", "VM.Config.Options")
	er = apiErr{}
	if s := c.do("POST", base+"/apply?lang=en", apply, &er); s != http.StatusConflict || !strings.Contains(er.Message, "the privilege Sys.Modify is missing") ||
		!strings.Contains(er.Message, `--privs "Sys.Modify"`) {
		t.Fatalf("apply without Sys.Modify for the VM: %d %+v", s, er)
	}
	// When Proxmox does not tell the token its privileges, the task finds
	// out: every guest it may not change says why, and nothing changes.
	pve.SetPrivs("VM.Audit")
	pve.HidePermissions(true)
	var refused struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Error  string `json:"error"`
		Steps  []struct {
			Status string `json:"status"`
			Error  string `json:"error"`
		} `json:"steps"`
	}
	if s := c.do("POST", base+"/apply", apply, &refused); s != http.StatusAccepted {
		t.Fatalf("apply while the privileges cannot be read: %d", s)
	}
	waitJob(t, c, refused.ID)
	c.do("GET", "/api/v1/jobs/"+refused.ID, nil, &refused)
	if refused.Status != "failed" || len(refused.Steps) != 4 || !strings.Contains(refused.Error, "niet gelukt voor router (113), db01 (110), app01 (111), proxy01 (112)") {
		t.Fatalf("task without the privileges: %+v", refused)
	}
	for i, st := range refused.Steps {
		if st.Status != "failed" || !strings.Contains(st.Error, `--privs "VM.Config.Options Sys.Modify"`) {
			t.Fatalf("step %d without the privileges: %+v", i, st)
		}
	}
	if g, _ := pve.Guest(111); g.Config["startup"] != "" {
		t.Fatalf("a guest changed without the privileges: %v", g.Config)
	}
	pve.HidePermissions(false)
	pve.AllowAll()

	// Applying writes the settings to Proxmox: a container at once, a VM
	// through a task of Proxmox.
	var j job
	if s := c.do("POST", base+"/apply?lang=en", apply, &j); s != http.StatusAccepted || j.Title != "Apply start order on pve1 (4 guests)" ||
		j.RequestedBy == nil || *j.RequestedBy != "admin" {
		t.Fatalf("apply: %d %+v", s, j)
	}
	// One step per guest, in the order of the plan.
	if j = waitJob(t, c, j.ID); j.Status != "succeeded" || len(j.Steps) != 4 || j.Steps[0].Name != "router (113): order=1,up=45" ||
		j.Steps[1].Name != "db01 (110): order=2,up=45" || !slices.Contains(j.Steps[1].Log, "startup: - → order=2,up=45") ||
		!slices.Contains(j.Steps[3].Log, "startup: order=5,down=120 → order=4,down=120") {
		t.Fatalf("task: %+v", j)
	}
	for vmid, want := range map[int]string{110: "order=2,up=45", 111: "order=3,up=45", 112: "order=4,down=120", 113: "order=1,up=45"} {
		if g, _ := pve.Guest(vmid); g.Config["startup"] != want || g.Config["onboot"] != "1" {
			t.Fatalf("guest %d in Proxmox: %v, want startup %s", vmid, g.Config, want)
		}
	}
	// The page shows the new settings without a new read of Proxmox.
	h = startupNow(t, c, "").host(t, "pve1")
	if got, want := h.plan(), "113:ok:order=1,up=45 110:ok:order=2,up=45 111:ok:order=3,up=45 112:ok:order=4,down=120 114:ha: 101:off:"; got != want || h.Changes != 0 ||
		h.guest(t, 111).Current.Up != 45 {
		t.Fatalf("after applying:\n got %s (%d changes)\nwant %s", got, h.Changes, want)
	}
	if s := c.do("POST", base+"/apply", apply, &er); s != http.StatusConflict {
		t.Fatalf("apply twice: %d", s)
	}

	// A guest that fails does not stop the others, and a retry only does
	// what is left.
	if s := c.do("PUT", base+"/settings", map[string]any{"delay_seconds": 60}, nil); s != http.StatusNoContent {
		t.Fatalf("set the wait: %d", s)
	}
	pve.FailNext("qmconfig", "can't lock file")
	if s := c.do("POST", base+"/apply", apply, &j); s != http.StatusAccepted || j.Title != "Opstartvolgorde toepassen op pve1 (3 gasten)" {
		t.Fatalf("apply the new wait: %d %+v", s, j)
	}
	if j = waitJob(t, c, j.ID); j.Status != "failed" || !strings.Contains(j.Error, "niet gelukt voor db01 (110)") || len(j.Steps) != 3 ||
		j.Steps[0].Status != "succeeded" || j.Steps[1].Status != "failed" || j.Steps[2].Status != "succeeded" {
		t.Fatalf("task with a failure: %+v", j)
	}
	h = startupNow(t, c, "").host(t, "pve1")
	if got, want := h.plan(), "113:ok:order=1,up=60 110:change:order=2,up=60 111:ok:order=3,up=60 112:ok:order=4,down=120 114:ha: 101:off:"; got != want || h.Changes != 1 {
		t.Fatalf("after the failure:\n got %s (%d changes)\nwant %s", got, h.Changes, want)
	}
	before := len(pve.Calls())
	if s := c.do("POST", "/api/v1/jobs/"+j.ID+"/retry", nil, &j); s != http.StatusAccepted {
		t.Fatalf("retry: %d", s)
	}
	if j = waitJob(t, c, j.ID); j.Status != "succeeded" {
		t.Fatalf("retried task: %+v", j)
	}
	touched := 0
	for _, call := range pve.Calls()[before:] {
		if strings.HasSuffix(call, "/config") {
			touched++
			if !strings.Contains(call, "/110/") {
				t.Fatalf("the retry touched another guest: %s", call)
			}
		}
	}
	if h = startupNow(t, c, "").host(t, "pve1"); touched == 0 || h.Changes != 0 {
		t.Fatalf("after the retry: %d calls for the database, %s", touched, h.plan())
	}

	// A need that someone sets to ignore no longer counts: the proxy keeps
	// its setting, and so does the application nothing waits for now.
	if s := c.do("PATCH", "/api/v1/dependencies/"+proxyDep, map[string]any{"state": "ignored"}, nil); s != http.StatusOK {
		t.Fatalf("ignore the dependency: %d", s)
	}
	h = startupNow(t, c, "").host(t, "pve1")
	if got, want := h.plan(), "113:ok:order=1,up=60 110:ok:order=2,up=60 111:ok:order=3,up=60 112:free:order=4,down=120 114:ha: 101:off:"; got != want || h.Changes != 0 {
		t.Fatalf("with an ignored dependency:\n got %s (%d changes)\nwant %s", got, h.Changes, want)
	}

	// A guest that moved since the plan was made is not touched: the order
	// was worked out for the host it was on.
	if s := c.do("PUT", base+"/settings", map[string]any{"delay_seconds": 20}, nil); s != http.StatusNoContent {
		t.Fatalf("set the wait: %d", s)
	}
	pve.SetGuestStatus(113, "running", "pve2")
	// What someone set in Proxmox since the last read stays: the task reads
	// the setting again and only changes the place and the wait.
	pve.SetGuestConfig(110, "startup", "order=7,up=60,down=90")
	if s := c.do("POST", base+"/apply", apply, &j); s != http.StatusAccepted {
		t.Fatalf("apply after a move: %d", s)
	}
	j = waitJob(t, c, j.ID)
	moved := ""
	for _, st := range j.Steps {
		if st.Status == "failed" {
			moved += st.Name
		}
	}
	if j.Status != "failed" || !strings.Contains(j.Error, "router (113)") || !strings.HasPrefix(moved, "router (113)") {
		t.Fatalf("task after a move: %+v", j)
	}
	if g, _ := pve.Guest(113); g.Config["startup"] != "order=1,up=60" {
		t.Fatalf("the moved guest was changed: %v", g.Config)
	}
	if g, _ := pve.Guest(110); g.Config["startup"] != "order=2,up=20,down=90" {
		t.Fatalf("the database after the move of another guest: %v", g.Config)
	}
	if g := startupNow(t, c, "").host(t, "pve1").guest(t, 110); g.State != bootorder.StateOK || g.Current.Down != 90 {
		t.Fatalf("the database on the page: %+v", g)
	}

	// A configuration that was read before ClusterForge kept the start order
	// says nothing about it: the guest waits for the next read, instead of
	// getting a proposal that overwrites what it has.
	if _, err := e.pool.Exec(ctx, `UPDATE proxmox_guest_config SET startup = NULL WHERE vmid = 111`); err != nil {
		t.Fatal(err)
	}
	h = startupNow(t, c, "").host(t, "pve1")
	if g := h.guest(t, 111); g.State != bootorder.StateUnread || g.Proposed.Order != 0 || h.guest(t, 110).State != bootorder.StateFree {
		t.Fatalf("a configuration from before the start order was read: %s", h.plan())
	}

	// The log, in Dutch and in English.
	want := map[string][2]string{
		"startup_order.settings_changed": {"Wachttijd van de opstartvolgorde", "Wait of the start order"},
		"startup_order.pin_changed":      {" op pve1", " on pve1"},
		"startup_order.applied":          {"Opstartvolgorde toegepast op pve1", "Start order applied on pve1"},
	}
	wantCount := map[string]int{"startup_order.settings_changed": 3, "startup_order.pin_changed": 3, "startup_order.applied": 4}
	for i, lang := range []string{"nl", "en"} {
		var audit struct {
			Items []struct {
				Action  string `json:"action"`
				Summary string `json:"summary"`
			} `json:"items"`
		}
		if s := c.do("GET", "/api/v1/audit?limit=100&lang="+lang, nil, &audit); s != http.StatusOK {
			t.Fatalf("audit: %d", s)
		}
		count := map[string]int{}
		for _, it := range audit.Items {
			if w, ok := want[it.Action]; ok {
				count[it.Action]++
				if !strings.Contains(it.Summary, w[i]) {
					t.Fatalf("sentence of %s in %s: %q", it.Action, lang, it.Summary)
				}
			}
		}
		for action, n := range wantCount {
			if count[action] != n {
				t.Fatalf("%s in the log (%s): %d, want %d", action, lang, count[action], n)
			}
		}
	}
}

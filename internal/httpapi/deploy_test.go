package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/agent"
	"github.com/Jonasz1996/clusterforge/internal/agent/agenttest"
	"github.com/Jonasz1996/clusterforge/internal/proxmox/pvefake"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// fleet speelt de nieuwe VM's: zodra ClusterForge het aanmeldbestand via de
// guest agent schrijft, start er een agent op een nagespeelde Debian-machine.
type fleet struct {
	t     *testing.T
	group agenttest.Group
	// addrs is het adres per hostname, zoals cloud-init het zou instellen.
	addrs map[string]string
	// setup past een machine aan voor zijn agent start.
	setup func(hostname string, h *agenttest.Host)

	mu    sync.Mutex
	seq   int
	hosts map[string]*agenttest.Host
	stops []func()
	halts map[string]func()
}

func newFleet(t *testing.T, addrs map[string]string) *fleet {
	f := &fleet{t: t, addrs: addrs, hosts: map[string]*agenttest.Host{}, halts: map[string]func(){}}
	t.Cleanup(func() {
		f.mu.Lock()
		stops := slices.Clone(f.stops)
		f.mu.Unlock()
		for _, stop := range stops {
			stop()
		}
	})
	return f
}

func (f *fleet) host(name string) *agenttest.Host {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hosts[name]
}

func (f *fleet) boot(_ int, name, file, content string) {
	if file != "/etc/clusterforge/enroll.json" {
		f.t.Errorf("onverwacht bestand %s", file)
		return
	}
	var in agent.EnrollFile
	if err := json.Unmarshal([]byte(content), &in); err != nil {
		f.t.Errorf("aanmeldbestand: %v", err)
		return
	}
	f.start(name, func(root, _ string) (*agent.Config, error) {
		return agent.Enroll(context.Background(), agent.EnrollOptions{ServerURL: in.Server, Token: in.Token, AllowHTTP: in.AllowHTTP, Version: "test", Root: root})
	})
}

// start zet een nagespeelde machine op met een agent die zich aanmeldt met
// enroll.
func (f *fleet) start(name string, enroll func(root, addr string) (*agent.Config, error)) {
	f.mu.Lock()
	f.seq++
	machineID := fmt.Sprintf("%032x", 0xd0+f.seq)
	addr := f.addrs[name]
	f.mu.Unlock()

	root := f.t.TempDir()
	for p, c := range map[string]string{
		"etc/machine-id": machineID + "\n",
		"proc/uptime":    "120.00 100.00\n",
		"proc/meminfo":   "MemTotal: 2000000 kB\nMemAvailable: 1500000 kB\n",
		"proc/loadavg":   "0.10 0.05 0.01 1/100 1234\n",
	} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755)
		if err := os.WriteFile(filepath.Join(root, p), []byte(c), 0o644); err != nil {
			f.t.Error(err)
			return
		}
	}
	cfg, err := enroll(root, addr)
	if err != nil {
		f.t.Errorf("aanmelden %s: %v", name, err)
		return
	}
	h := agenttest.NewHost(root, addr)
	if f.setup != nil {
		f.setup(name, h)
	}
	f.group.Join(h)
	col := fakeCollector(root)
	col.Run = h.Exec
	col.Addresses = h.Addresses
	col.PrimaryAddress = func() string { return addr }
	col.Interfaces = func() []protocol.Interface {
		return []protocol.Interface{{Name: "eth0", Up: true, Addresses: []string{addr + "/24"}}}
	}
	ag := &agent.Agent{
		Config: cfg, Version: "test", Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Collector: col,
		HeartbeatInterval: 100 * time.Millisecond, MetricsInterval: time.Hour, FactsInterval: time.Hour,
		StatePath: filepath.Join(root, "var/lib/clusterforge/agent-state.json"), Exec: h.Exec, ExecStdin: h.ExecStdin, Root: root,
		// Dumps (zoals Dump vooraf van de plugin veiligheidskopie).
		Stream: h.Stream, DumpDir: filepath.Join(root, "var/backups/clusterforge-db"),
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = ag.Run(ctx) }()
	stop := sync.OnceFunc(func() { cancel(); <-done })
	f.mu.Lock()
	f.hosts[name] = h
	f.stops = append(f.stops, stop)
	f.halts[name] = stop
	f.mu.Unlock()
}

// halt zet de agent van een machine stop, zoals als zijn VM uitgaat.
func (f *fleet) halt(name string) {
	f.mu.Lock()
	stop := f.halts[name]
	f.mu.Unlock()
	if stop != nil {
		stop()
	}
}

type template struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	ClusterType string `json:"cluster_type"`
	Params      []struct {
		Name     string  `json:"name"`
		Type     string  `json:"type"`
		Optional bool    `json:"optional"`
		Default  *string `json:"default"`
	} `json:"params"`
	Roles []struct {
		Name       string  `json:"name"`
		CountParam *string `json:"count_param"`
	} `json:"roles"`
}

type deployErr struct {
	Code    string  `json:"code"`
	Message string  `json:"message"`
	Field   *string `json:"field"`
}

type retryJob struct {
	job
	Retryable bool `json:"retryable"`
}

func TestDeploy(t *testing.T) {
	e, c := adminClient(t)
	pve, srv, fp := newPVE(t)
	pve.AddGuest(pvefake.Guest{
		Type: "qemu", VMID: 9001, Name: "debian-13-cf", Node: "pve1", Status: "stopped", Template: true, MaxCPU: 1, MaxMem: 1 << 30,
		Config: map[string]string{
			"scsi0": "ceph:base-9001-disk-0,size=3G", "ide2": "ceph:vm-9001-cloudinit,media=cdrom",
			"boot": "order=scsi0", "agent": "enabled=1", "name": "debian-13-cf",
		},
	})
	pve.SetAgentDelay(200 * time.Millisecond)
	f := newFleet(t, map[string]string{"web-01": "10.0.20.11", "web-02": "10.0.20.12"})
	pve.OnFileWrite(f.boot)

	var tpls struct{ Items []template }
	if s := c.do("GET", "/api/v1/templates", nil, &tpls); s != 200 || len(tpls.Items) == 0 {
		t.Fatalf("templates: %d %+v", s, tpls)
	}
	kn := tpls.Items[slices.IndexFunc(tpls.Items, func(x template) bool { return x.Name == "keepalived-nginx" })]
	if kn.ClusterType != "keepalived" || len(kn.Roles) != 1 || kn.Roles[0].CountParam == nil || *kn.Roles[0].CountParam != "node_count" {
		t.Fatalf("keepalived-nginx: %+v", kn)
	}

	var conn pveConn
	if s := c.do("POST", "/api/v1/proxmox", map[string]any{
		"name": "Thuislab", "api_url": srv.URL, "token_id": "clusterforge@pve!cf", "token_secret": "geheim-secret", "tls_fingerprint": fp,
	}, &conn); s != 201 {
		t.Fatalf("koppelen: %d", s)
	}

	request := func(change func(in map[string]any)) map[string]any {
		in := map[string]any{
			"template": "keepalived-nginx",
			"cluster":  map[string]any{"name": "Web", "slug": "web", "environment": "prod"},
			"params":   map[string]any{"vip": "10.0.20.100", "auth_pass": "geheim12"},
			"target": map[string]any{
				"proxmox_id": conn.ID, "image_vmid": 9001, "network": "static",
				"first_ip": "10.0.20.11/24", "gateway": "10.0.20.1", "dns": []string{"10.0.20.1"},
				"ssh_keys": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGJvbmFzIGtleQ morgan@laptop",
			},
			"server_url": e.srv.URL,
		}
		if change != nil {
			change(in)
		}
		return in
	}
	target := func(in map[string]any) map[string]any { return in["target"].(map[string]any) }
	params := func(in map[string]any) map[string]any { return in["params"].(map[string]any) }

	for name, tc := range map[string]struct {
		change func(map[string]any)
		field  string
	}{
		"geen vip":          {func(in map[string]any) { delete(params(in), "vip") }, "params.vip"},
		"vip buiten subnet": {func(in map[string]any) { params(in)["vip"] = "10.0.30.100" }, "params.vip"},
		"vip is node":       {func(in map[string]any) { params(in)["vip"] = "10.0.20.12" }, "params.vip"},
		"geen golden image": {func(in map[string]any) { target(in)["image_vmid"] = 9000 }, "target.image_vmid"},
		"gewone VM":         {func(in map[string]any) { target(in)["image_vmid"] = 101 }, "target.image_vmid"},
		"eerste adres":      {func(in map[string]any) { target(in)["first_ip"] = "10.0.20.11" }, "target.first_ip"},
		"te weinig adressen": {func(in map[string]any) {
			target(in)["first_ip"] = "10.0.20.254/24"
		}, "target.first_ip"},
		"gateway":          {func(in map[string]any) { target(in)["gateway"] = "10.0.30.1" }, "target.gateway"},
		"ssh-sleutel":      {func(in map[string]any) { target(in)["ssh_keys"] = "geen sleutel" }, "target.ssh_keys"},
		"storage":          {func(in map[string]any) { target(in)["storage"] = "nergens" }, "target.storage"},
		"server":           {func(in map[string]any) { in["server_url"] = "" }, "server_url"},
		"template":         {func(in map[string]any) { in["template"] = "bestaat-niet" }, "template"},
		"te veel geheugen": {func(in map[string]any) { params(in)["memory"] = "30G" }, "params.memory"},
		"slug": {func(in map[string]any) {
			in["cluster"] = map[string]any{"name": "Web", "slug": "Web 1", "environment": "prod"}
		}, "cluster.slug"},
		"omgeving": {func(in map[string]any) {
			in["cluster"] = map[string]any{"name": "Web", "slug": "web", "environment": "productie"}
		}, "cluster.environment"},
	} {
		var er deployErr
		if s := c.do("POST", "/api/v1/deployments", request(tc.change), &er); s != http.StatusBadRequest || er.Field == nil || *er.Field != tc.field {
			field := "<nil>"
			if er.Field != nil {
				field = *er.Field
			}
			t.Errorf("%s: %d %s %q", name, s, field, er.Message)
		}
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), "SELECT count(*) FROM clusters").Scan(&n)
	if n != 0 {
		t.Fatalf("%d clusters na mislukte aanvragen", n)
	}

	var plan struct {
		Nodes []struct {
			Hostname  string `json:"hostname"`
			Address   string `json:"address"`
			Host      string `json:"host"`
			Cpu       int    `json:"cpu"`
			MemoryMib int    `json:"memory_mib"`
			DiskGib   int    `json:"disk_gib"`
		} `json:"nodes"`
		Vip  string `json:"vip"`
		Vrid *int   `json:"vrid"`
	}
	if s := c.do("POST", "/api/v1/deployments/plan", request(nil), &plan); s != 200 || len(plan.Nodes) != 2 ||
		plan.Nodes[0].Hostname != "web-01" || plan.Nodes[1].Address != "10.0.20.12/24" || plan.Nodes[0].Host == plan.Nodes[1].Host ||
		plan.Nodes[0].MemoryMib != 2048 || plan.Nodes[0].DiskGib != 20 || plan.Vip != "10.0.20.100" || plan.Vrid == nil || *plan.Vrid != 51 {
		t.Fatalf("plan: %d %+v", s, plan)
	}
	var er deployErr
	if s := c.do("POST", "/api/v1/deployments/plan", request(func(in map[string]any) { params(in)["node_count"] = 9 }), &er); s != 400 || er.Field == nil || *er.Field != "params.node_count" {
		t.Fatalf("plan met fout: %d %+v", s, er)
	}

	e.createUser("viewer", "een-lang-wachtwoord", store.UserRoleViewer)
	v := e.client()
	v.login("viewer", "een-lang-wachtwoord", "")
	if s := v.do("POST", "/api/v1/deployments", request(nil), nil); s != http.StatusForbidden {
		t.Fatalf("viewer: %d", s)
	}
	if s := v.do("POST", "/api/v1/deployments/plan", request(nil), nil); s != http.StatusForbidden {
		t.Fatalf("viewer plan: %d", s)
	}
	if s := v.do("GET", "/api/v1/templates", nil, nil); s != http.StatusOK {
		t.Fatalf("viewer templates: %d", s)
	}

	// De eerste uitrol loopt vast op apt op web-02.
	f.setup = func(name string, h *agenttest.Host) {
		if name == "web-02" {
			h.Fail("apt-get install", "E: Unable to fetch some archives\n")
		}
	}
	var res struct {
		Job       job    `json:"job"`
		ClusterID string `json:"cluster_id"`
	}
	if s := c.do("POST", "/api/v1/deployments", request(nil), &res); s != http.StatusAccepted {
		t.Fatalf("uitrollen: %d", s)
	}
	if res.Job.Title != "Uitrollen: Web" {
		t.Fatalf("taak: %+v", res.Job)
	}
	var cl struct {
		cluster
		Type            string  `json:"type"`
		TemplateName    *string `json:"template_name"`
		TemplateVersion *string `json:"template_version"`
		SpecRevision    int     `json:"spec_revision"`
		Status          string  `json:"status"`
		Nodes           []struct {
			ID        string  `json:"id"`
			Hostname  string  `json:"hostname"`
			Lifecycle string  `json:"lifecycle"`
			PrimaryIP *string `json:"primary_ip"`
		} `json:"nodes"`
		Vips []struct {
			Address       string  `json:"address"`
			Interface     string  `json:"interface"`
			Vrid          *int    `json:"vrid"`
			OwnerHostname *string `json:"owner_hostname"`
		} `json:"vips"`
	}
	c.do("GET", "/api/v1/clusters/"+res.ClusterID, nil, &cl)
	if cl.Type != "keepalived" || cl.TemplateName == nil || *cl.TemplateName != "keepalived-nginx" || cl.SpecRevision != 1 ||
		len(cl.Nodes) != 2 || cl.Nodes[0].Lifecycle != "provisioning" || len(cl.Vips) != 1 || cl.Vips[0].Vrid == nil || *cl.Vips[0].Vrid != 51 {
		t.Fatalf("cluster tijdens de uitrol: %+v", cl)
	}
	// De diensten van de template staan meteen in de graaf, nog onbekend
	// zolang de nodes worden opgezet.
	var dg depGraph
	c.do("GET", "/api/v1/dependency-graph?cluster_id="+res.ClusterID, nil, &dg)
	if got := strings.Join(dg.names(), " "); got != "Web/keepalived Web/nginx" || len(dg.Edges) != 1 || dg.Edges[0].Source != "template" ||
		dg.Edges[0].Strength != "hard" || dg.svc(t, "Web", "nginx").Status != "unknown" || dg.svc(t, "Web", "keepalived").Status != "unknown" {
		t.Fatalf("diensten uit de template: %s %+v", got, dg)
	}

	var j retryJob
	eventually(t, "uitrol mislukt", func() bool {
		c.do("GET", "/api/v1/jobs/"+res.Job.ID, nil, &j)
		return j.Status != "queued" && j.Status != "running"
	})
	if j.Status != "failed" || !j.Retryable || !strings.Contains(j.Error, "apt-get install: Unable to fetch some archives") {
		t.Fatalf("eerste uitrol: %+v", j)
	}
	if f.host("web-01") == nil || !f.host("web-01").Installed("nginx") || f.host("web-02").Installed("nginx") {
		t.Fatal("web-01 zou klaar zijn en web-02 niet")
	}
	if s := v.do("POST", "/api/v1/jobs/"+j.ID+"/retry", nil, nil); s != http.StatusForbidden {
		t.Fatalf("viewer opnieuw: %d", s)
	}
	if s := c.do("POST", "/api/v1/jobs/"+j.ID+"/retry", nil, &j); s != http.StatusAccepted || j.Status != "queued" {
		t.Fatalf("opnieuw: %d %+v", s, j)
	}
	j.job = waitJob(t, c, j.ID)
	if j.Status != "succeeded" {
		t.Fatalf("tweede poging: %+v", j)
	}
	var names []string
	for _, s := range j.Steps {
		names = append(names, s.Name+": "+s.Status)
	}
	want := []string{
		"VM web-01 maken: succeeded", "VM web-02 maken: succeeded", "Agents aanmelden: succeeded",
		"Software op web-01: succeeded", "Software op web-02: succeeded",
		"Controleren of het cluster werkt: succeeded", "Cluster in gebruik nemen: succeeded",
	}
	if !slices.Equal(names, want) {
		t.Fatalf("stappen: %v", names)
	}
	logs := ""
	for _, s := range j.Steps {
		logs += strings.Join(s.Log, "\n") + "\n"
	}
	for _, w := range []string{
		"klonen uit debian-13-cf", "cloud-init: ip=10.0.20.11/24,gw=10.0.20.1", "schijf scsi0 van 3 naar 20 GB",
		"guest agent antwoordt", "agent aangemeld", "bestand /etc/keepalived/keepalived.conf: aangepast",
		"10.0.20.100 staat op web-01", "http://10.0.20.100/ geeft 200",
	} {
		if !strings.Contains(logs, w) {
			t.Errorf("log mist %q:\n%s", w, logs)
		}
	}
	if s := c.do("POST", "/api/v1/jobs/"+j.ID+"/retry", nil, nil); s != http.StatusConflict {
		t.Fatalf("geslaagde taak opnieuw: %d", s)
	}

	// De VM's staan verdeeld over de hosts, met de gevraagde vorm.
	vms := map[string]pvefake.Guest{}
	for id := 100; id < 110; id++ {
		if g, ok := pve.Guest(id); ok && strings.HasPrefix(g.Name, "web-") {
			vms[g.Name] = g
		}
	}
	w1, w2 := vms["web-01"], vms["web-02"]
	if len(vms) != 2 || w1.Node == w2.Node || w1.Status != "running" || w1.Config["cores"] != "2" || w1.Config["memory"] != "2048" ||
		w1.Config["scsi0"] != "ceph:base-9001-disk-0,size=20G" || w2.Config["ipconfig0"] != "ip=10.0.20.12/24,gw=10.0.20.1" ||
		w1.Config["nameserver"] != "10.0.20.1" || !strings.HasPrefix(w1.Config["sshkeys"], "ssh-ed25519 ") ||
		w1.Config["tags"] != "clusterforge;web" || w1.Config["net0"] != "virtio,bridge=vmbr0" {
		t.Fatalf("VM's: %+v", vms)
	}

	conf, err := os.ReadFile(filepath.Join(f.host("web-02").Root, "etc/keepalived/keepalived.conf"))
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []string{"priority 140", "virtual_router_id 51", "unicast_src_ip 10.0.20.12", "10.0.20.11", "auth_pass geheim12", "10.0.20.100/24 dev eth0"} {
		if !strings.Contains(string(conf), w) {
			t.Errorf("keepalived.conf mist %q:\n%s", w, conf)
		}
	}
	if u, _ := f.host("web-02").Unit("keepalived"); !u.Enabled || !u.Active {
		t.Fatalf("keepalived op web-02: %+v", u)
	}
	if o := f.group.Owner("10.0.20.100"); o != f.host("web-01") {
		t.Fatal("VIP niet op web-01")
	}

	eventually(t, "cluster gezond", func() bool {
		c.do("GET", "/api/v1/clusters/"+res.ClusterID, nil, &cl)
		return cl.Status == "healthy"
	})
	if cl.Nodes[0].Lifecycle != "active" || cl.Nodes[1].Lifecycle != "active" || cl.Vips[0].OwnerHostname == nil || *cl.Vips[0].OwnerHostname != "web-01" ||
		cl.Vips[0].Interface != "eth0" {
		t.Fatalf("cluster na de uitrol: %+v", cl)
	}
	var pn pveNode
	c.do("GET", "/api/v1/nodes/"+cl.Nodes[0].ID, nil, &pn)
	if pn.Proxmox == nil || pn.Proxmox.VMID != w1.VMID {
		t.Fatalf("Proxmox-koppeling van web-01: %+v", pn.Proxmox)
	}
	if acts := eventActions(t, e, res.ClusterID); !slices.Contains(acts, "cluster.deployed") || !slices.Contains(acts, "cluster.spec_changed") ||
		!slices.Contains(acts, "secret.created") {
		t.Fatalf("events: %v", acts)
	}
	// Wat de agents moesten doen, staat in het logboek; een bestand alleen
	// met zijn vingerafdruk.
	var files int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events, jsonb_array_elements(payload->'steps') st
		WHERE action = 'agent.command' AND cluster_id = $1 AND st->>'kind' = 'file' AND length(st->>'fingerprint') = 64`, res.ClusterID).Scan(&files); err != nil || files == 0 {
		t.Fatalf("bestanden in agent.command: %d %v", files, err)
	}

	// Het geheim staat nergens leesbaar.
	var leaks int
	_ = e.pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM jobs WHERE params::text LIKE '%geheim12%') +
		(SELECT count(*) FROM clusters WHERE spec::text LIKE '%geheim12%') +
		(SELECT count(*) FROM cluster_spec_revisions WHERE spec::text LIKE '%geheim12%') +
		(SELECT count(*) FROM events WHERE payload::text LIKE '%geheim12%') +
		(SELECT count(*) FROM jobs WHERE error LIKE '%geheim12%') +
		(SELECT count(*) FROM job_steps WHERE state::text LIKE '%geheim12%' OR array_to_string(log, ' ') LIKE '%geheim12%' OR error LIKE '%geheim12%') +
		(SELECT count(*) FROM events WHERE payload::text LIKE '%geheim-secret%')`).Scan(&leaks)
	if leaks != 0 || strings.Contains(logs, "geheim12") {
		t.Fatalf("auth_pass staat %d keer in de database of in het log", leaks)
	}
	// De tools van de assistent geven geen geheimen door: niet de auth_pass,
	// het token of de vingerafdruk van Proxmox en niet de SSH-sleutel.
	var jobID string
	_ = e.pool.QueryRow(context.Background(), `SELECT id FROM jobs WHERE cluster_id = $1 ORDER BY created_at LIMIT 1`, res.ClusterID).Scan(&jobID)
	for tool, out := range e.runTools(t, "admin", toolInputs("Web", "web-01", jobID)) {
		for _, secret := range []string{"geheim12", "geheim-secret", fp, "AAAAC3NzaC1lZDI1NTE5AAAAIGJvbmFzIGtleQ"} {
			if strings.Contains(out, secret) {
				t.Errorf("tool %s geeft %q door", tool, secret)
			}
		}
		// De tools voor Kubernetes horen bij een ander soort cluster, en Web
		// heeft geen beheerde cronjob.
		if strings.Contains(out, "FOUT") && tool != "incident" && tool != "cron_runs" && !strings.HasPrefix(tool, "kube") {
			t.Errorf("%s: %s", tool, out)
		}
	}

	// De gewenste staat uit clusters.spec geeft precies de bestanden die de
	// uitrol op de nodes zette.
	clusterID := uuid.MustParse(res.ClusterID)
	desired, err := e.deploy.Desired(context.Background(), clusterID)
	if err != nil || desired.Revision != 1 || desired.Template.Version != kaLatest() || len(desired.Membership) != 0 {
		t.Fatalf("gewenste staat: %+v %v", desired, err)
	}
	for _, n := range cl.Nodes {
		steps, err := desired.Render(uuid.MustParse(n.ID))
		if err != nil {
			t.Fatalf("%s renderen: %v", n.Hostname, err)
		}
		files := 0
		for _, st := range steps {
			if st.File == nil {
				continue
			}
			files++
			got, err := os.ReadFile(filepath.Join(f.host(n.Hostname).Root, st.File.Path))
			if err != nil || string(got) != st.File.Content {
				t.Fatalf("%s %s wijkt af van de gewenste staat: %v", n.Hostname, st.File.Path, err)
			}
		}
		if files != 5 {
			t.Fatalf("%s: %d bestanden", n.Hostname, files)
		}
	}

	// De historie van de spec, ook voor een viewer, zonder geheimen.
	type specHistory struct {
		Template *struct {
			Name      string  `json:"name"`
			Version   string  `json:"version"`
			Available bool    `json:"available"`
			Latest    *string `json:"latest"`
		} `json:"template"`
		Revision int `json:"revision"`
		Params   []struct {
			Name   string  `json:"name"`
			Label  string  `json:"label"`
			Value  *string `json:"value"`
			Secret bool    `json:"secret"`
		} `json:"params"`
		Notes []string `json:"notes"`
		Items []struct {
			Revision        int       `json:"revision"`
			Source          string    `json:"source"`
			CreatedBy       *auditRef `json:"created_by"`
			TemplateVersion string    `json:"template_version"`
			Nodes           []string  `json:"nodes"`
			Changes         []any     `json:"changes"`
		} `json:"items"`
	}
	var hist specHistory
	if s := v.do("GET", "/api/v1/clusters/"+res.ClusterID+"/spec-revisions", nil, &hist); s != 200 {
		t.Fatalf("historie: %d", s)
	}
	if hist.Template == nil || hist.Template.Version != kaLatest() || !hist.Template.Available || hist.Revision != 1 || len(hist.Notes) != 0 ||
		len(hist.Items) != 1 || hist.Items[0].CreatedBy == nil || hist.Items[0].CreatedBy.Name != "admin" ||
		!slices.Equal(hist.Items[0].Nodes, []string{"web-01", "web-02"}) || len(hist.Items[0].Changes) != 0 {
		t.Fatalf("historie: %+v", hist)
	}
	for _, p := range hist.Params {
		if (p.Name == "auth_pass") != (p.Secret && p.Value == nil) {
			t.Fatalf("parameter %+v", p)
		}
		if p.Name == "vip" && (p.Value == nil || *p.Value != "10.0.20.100" || p.Label != "VIP") {
			t.Fatalf("vip: %+v", p)
		}
	}
	// Een node die met de hand bij het cluster komt, past niet bij de spec.
	var extra node
	c.do("POST", "/api/v1/nodes", map[string]any{"hostname": "web-09", "cluster_id": res.ClusterID}, &extra)
	c.do("GET", "/api/v1/clusters/"+res.ClusterID+"/spec-revisions", nil, &hist)
	if !slices.Equal(hist.Notes, []string{"web-09 is een actieve node van dit cluster, maar staat niet in de specificatie"}) {
		t.Fatalf("lidmaatschap: %q", hist.Notes)
	}
	c.do("DELETE", "/api/v1/nodes/"+extra.ID, nil, nil)
	// Een versie die de server niet kent: geen gewenste staat, wel een melding.
	if _, err := e.pool.Exec(context.Background(), `UPDATE clusters SET template_version = '0.9.0',
		spec = jsonb_set(spec, '{template,version}', '"0.9.0"') WHERE id = $1`, res.ClusterID); err != nil {
		t.Fatal(err)
	}
	c.do("GET", "/api/v1/clusters/"+res.ClusterID+"/spec-revisions", nil, &hist)
	if hist.Template.Available || len(hist.Notes) != 1 || !strings.Contains(hist.Notes[0], "keepalived-nginx 0.9.0 zit niet in deze server") {
		t.Fatalf("onbekende versie: %+v", hist)
	}
	if _, err := e.deploy.Desired(context.Background(), clusterID); err == nil {
		t.Fatal("gewenste staat met een onbekende versie")
	}
	if m, _ := e.deploy.MissingTemplates(context.Background()); !slices.Equal(m, []string{"Web gebruikt keepalived-nginx 0.9.0"}) {
		t.Fatalf("ontbrekende versies: %v", m)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE clusters SET template_version = $2,
		spec = jsonb_set(spec, '{template,version}', to_jsonb($2::text)) WHERE id = $1`, res.ClusterID, kaLatest()); err != nil {
		t.Fatal(err)
	}

	// Dezelfde VIP of slug kan niet nog eens.
	if s := c.do("POST", "/api/v1/deployments", request(func(in map[string]any) {
		in["cluster"] = map[string]any{"name": "Web 2", "slug": "web2", "environment": "prod"}
		target(in)["first_ip"] = "10.0.20.21/24"
	}), &er); s != http.StatusBadRequest || er.Field == nil || *er.Field != "params.vip" {
		t.Fatalf("zelfde VIP: %d %+v", s, er)
	}
	if s := c.do("POST", "/api/v1/deployments", request(func(in map[string]any) {
		params(in)["vip"] = "10.0.20.101"
		target(in)["first_ip"] = "10.0.20.21/24"
	}), &er); s != http.StatusBadRequest || er.Field == nil || *er.Field != "cluster.slug" {
		t.Fatalf("zelfde slug: %d %+v", s, er)
	}
	if s := c.do("POST", "/api/v1/deployments", request(func(in map[string]any) {
		in["cluster"] = map[string]any{"name": "Web 2", "slug": "web2", "environment": "prod"}
		params(in)["vip"] = "10.0.20.101"
	}), &er); s != http.StatusBadRequest || er.Field == nil || *er.Field != "target.first_ip" {
		t.Fatalf("zelfde adressen: %d %+v", s, er)
	}
}

func TestDeployGuestAgentTimeout(t *testing.T) {
	e, c := adminClient(t)
	e.deploy.GuestAgentTimeout = 300 * time.Millisecond
	pve, srv, fp := newPVE(t)
	pve.AddGuest(pvefake.Guest{
		Type: "qemu", VMID: 9001, Name: "kaal", Node: "pve1", Status: "stopped", Template: true, NoAgent: true,
		Config: map[string]string{"scsi0": "local:base-9001-disk-0,size=10G", "ide2": "local:vm-9001-cloudinit,media=cdrom"},
	})
	var conn pveConn
	c.do("POST", "/api/v1/proxmox", map[string]any{
		"name": "Lab", "api_url": srv.URL, "token_id": "clusterforge@pve!cf", "token_secret": "geheim-secret", "tls_fingerprint": fp,
	}, &conn)
	var res struct {
		Job job `json:"job"`
	}
	if s := c.do("POST", "/api/v1/deployments", map[string]any{
		"template":   "keepalived-nginx",
		"cluster":    map[string]any{"name": "Lab", "slug": "lab", "environment": "lab"},
		"params":     map[string]any{"vip": "10.0.20.100", "disk": "8G"},
		"target":     map[string]any{"proxmox_id": conn.ID, "image_vmid": 9001, "network": "dhcp"},
		"server_url": e.srv.URL,
	}, &res); s != http.StatusAccepted {
		t.Fatalf("uitrollen: %d", s)
	}
	j := waitJob(t, c, res.Job.ID)
	if j.Status != "failed" || !strings.Contains(j.Error, "guest agent antwoordt niet") {
		t.Fatalf("taak: %+v", j)
	}
	// Zonder gedeelde storage komen beide VM's op de host van de template,
	// en de schijf blijft groter dan gevraagd.
	logs := ""
	for _, s := range j.Steps {
		logs += strings.Join(s.Log, "\n") + "\n"
	}
	for _, w := range []string{"naar pve1", "cloud-init: ip=dhcp", "schijf scsi0 is 10 GB; groter dan gevraagd"} {
		if !strings.Contains(logs, w) {
			t.Errorf("log mist %q:\n%s", w, logs)
		}
	}
	if strings.Contains(logs, "naar pve2") {
		t.Errorf("kloon naar pve2 zonder gedeelde storage:\n%s", logs)
	}

	// Fase 48 (4.2): de mislukte uitrol opruimen, zodat slug en adressen
	// weer vrij zijn, en de aanvraag terug voor de wizard.
	var f struct {
		CanClean bool             `json:"can_clean"`
		Exists   bool             `json:"cluster_exists"`
		Slug     string           `json:"slug"`
		Nodes    []map[string]any `json:"nodes"`
		Request  map[string]any   `json:"request"`
		Cleanup  *string          `json:"cleanup_job_id"`
	}
	path := "/api/v1/deploy/failed/" + res.Job.ID
	if s := c.do("GET", path, nil, &f); s != http.StatusOK || !f.CanClean || !f.Exists || f.Slug != "lab" || len(f.Nodes) != 2 {
		t.Fatalf("mislukte uitrol: %d %+v", s, f)
	}
	if f.Request["template"] != "keepalived-nginx" || f.Request["params"].(map[string]any)["vip"] != "10.0.20.100" {
		t.Fatalf("aanvraag: %+v", f.Request)
	}
	// Een VM die er staat zonder dat de node eraan gekoppeld raakte (test
	// 19/12: koppelen faalde na het maken) toont toch zijn nummer, uit de
	// stap die hem maakte, zodat Opruimen hem kent.
	want := map[string]any{}
	for _, n := range f.Nodes {
		want[n["hostname"].(string)] = n["vmid"]
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE nodes SET pve_vmid = NULL, proxmox_id = NULL WHERE hostname LIKE 'lab-%'`); err != nil {
		t.Fatal(err)
	}
	if s := c.do("GET", path, nil, &f); s != http.StatusOK {
		t.Fatalf("mislukte uitrol: %d", s)
	}
	for _, n := range f.Nodes {
		if v := n["vmid"]; v == nil || v != want[n["hostname"].(string)] {
			t.Fatalf("nummer uit de stap: %+v, wil %+v", f.Nodes, want)
		}
	}
	if s := c.do("POST", path+"/cleanup", map[string]any{"confirm": "verkeerd"}, nil); s != http.StatusBadRequest {
		t.Fatalf("zonder de slug: %d", s)
	}
	var cj job
	if s := c.do("POST", path+"/cleanup", map[string]any{"confirm": "lab"}, &cj); s != http.StatusAccepted {
		t.Fatalf("opruimen: %d", s)
	}
	if done := waitJob(t, c, cj.ID); done.Status != "succeeded" {
		t.Fatalf("opruimen: %+v", done)
	}
	if s := c.do("GET", path, nil, &f); s != http.StatusOK || f.Exists || f.CanClean || f.Cleanup == nil {
		t.Fatalf("na opruimen: %d %+v", s, f)
	}
	var cnt int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM nodes WHERE hostname LIKE 'lab-%'`).Scan(&cnt); err != nil || cnt != 0 {
		t.Fatalf("nodes over: %d %v", cnt, err)
	}
	// Fase 48 (4.3): het netwerk bij een eerste adres.
	var nh struct {
		Prefix  string   `json:"prefix"`
		Gateway string   `json:"gateway"`
		Free    []string `json:"free"`
	}
	if s := c.do("GET", "/api/v1/deploy/network?ip=10.0.30.20", nil, &nh); s != http.StatusOK || nh.Prefix != "10.0.30.0/24" ||
		nh.Gateway != "10.0.30.1" || len(nh.Free) == 0 || nh.Free[0] != "10.0.30.20" {
		t.Fatalf("netwerk: %d %+v", s, nh)
	}
	// Opnieuw proberen kan niet meer: het cluster is weg.
	if s := c.do("POST", "/api/v1/jobs/"+res.Job.ID+"/retry", nil, nil); s != http.StatusConflict {
		t.Fatalf("opnieuw na opruimen: %d", s)
	}
}

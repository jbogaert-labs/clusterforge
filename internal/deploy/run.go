package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"

	"github.com/Jonasz1996/clusterforge/internal/agents"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// enrollPath is waar cf-agent in een nieuwe VM naar een aanmeldbestand kijkt.
const enrollPath = "/etc/clusterforge/enroll.json"

type runCtx struct {
	s     *Service
	j     *jobs.Job
	p     params
	tpl   *templates.Template
	api   proxmox.API
	actor events.Actor
	// docker: de template installeert Docker, dus een nieuwe CT krijgt
	// keyctl=1.
	docker bool
}

func (s *Service) run(ctx context.Context, j *jobs.Job) error {
	r := &runCtx{s: s, j: j, actor: events.System()}
	if err := j.Decode(&r.p); err != nil {
		return err
	}
	if j.RequestedBy != nil {
		r.actor = events.User(*j.RequestedBy)
	}
	// Altijd de versie van de aanvraag, ook als de server intussen een
	// nieuwere kent.
	tpl, ok := s.Templates.Get(r.p.Template, r.p.Version)
	if !ok {
		return fmt.Errorf("template %s %s zit niet meer in deze server", r.p.Template, r.p.Version)
	}
	r.tpl = tpl
	// Op bestaande nodes (CT's met een agent) komen er geen VM's.
	if r.p.Target.Network != NetworkExisting {
		api, err := s.pve.API(ctx, r.p.Target.ProxmoxID)
		if err != nil {
			return err
		}
		r.api = api
		defer func() {
			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			_ = s.pve.Sync(sctx, r.p.Target.ProxmoxID)
		}()

		r.docker = r.p.Target.NewCT() && usesDocker(tpl, &r.p)
		for i := range r.p.Nodes {
			n := &r.p.Nodes[i]
			kind := r.kind()
			if n.VM.Own != nil {
				kind = "CT"
			}
			if err := j.Step(ctx, kind+" "+n.Hostname+" maken", func(ctx context.Context, st *jobs.Step) error {
				if r.p.Target.NewCT() || n.VM.Own != nil {
					return r.createCT(ctx, st, n)
				}
				return r.createVM(ctx, st, n)
			}); err != nil {
				return err
			}
		}
		if err := j.Step(ctx, "Agents aanmelden", r.enrollAll); err != nil {
			return err
		}
	}
	for i := range r.p.Nodes {
		n := &r.p.Nodes[i]
		if err := j.Step(ctx, "Software op "+n.Hostname, func(ctx context.Context, st *jobs.Step) error {
			return r.apply(ctx, st, n, false)
		}); err != nil {
			return err
		}
	}
	// Bug 19/12: stappen met after_all (wachten op de andere nodes) komen pas
	// als alle nodes hun software hebben.
	for i := range r.p.Nodes {
		n := &r.p.Nodes[i]
		late, err := r.lateSteps(ctx, n)
		if err != nil {
			return err
		}
		if len(late) == 0 {
			continue
		}
		if err := j.Step(ctx, "Laatste stappen op "+n.Hostname, func(ctx context.Context, st *jobs.Step) error {
			return r.apply(ctx, st, n, true)
		}); err != nil {
			return err
		}
	}
	// Bug 14/12: een template met een eigen database (homepage, cssthema)
	// zet het VIP pas als die database antwoordt. Ze komt dus vóór de
	// controle, met haar gebruikers erbij.
	if tpl.Database != nil && s.databaseBeforeCheck != nil {
		if err := j.Step(ctx, "Database van de template klaarzetten", func(ctx context.Context, st *jobs.Step) error {
			return s.databaseBeforeCheck(ctx, j.Job, st.Logf, func() { _ = st.Flush(ctx) })
		}); err != nil {
			return err
		}
	}
	if tpl.FirstStart != nil {
		if err := j.Step(ctx, "App voor het eerst starten", func(ctx context.Context, st *jobs.Step) error {
			err := firstStart(ctx, s.bus, tpl.FirstStart, r.p.Nodes, r.j.ID.String(), 10*s.Poll, st.Logf, func() { _ = st.Flush(ctx) })
			if err == nil || ctx.Err() != nil {
				return err
			}
			if why := r.diagnose(ctx, st); len(why) > 0 {
				return fmt.Errorf("%w; laatste fout op %s", err, strings.Join(why, "; "))
			}
			return err
		}); err != nil {
			return err
		}
	}
	if err := j.Step(ctx, "Controleren of het cluster werkt", r.check); err != nil {
		return err
	}
	return j.Step(ctx, "Cluster in gebruik nemen", r.activate)
}

func (r *runCtx) guest(st vmState, n *plannedNode) proxmox.Guest {
	return proxmox.Guest{Type: r.guestType(), Node: n.Host, VMID: st.VMID}
}

// guestType is qemu voor VM's uit een golden image en lxc voor CT's uit een
// CT-template.
func (r *runCtx) guestType() string {
	if r.p.Target.ImageType == "lxc" || r.p.Target.NewCT() {
		return "lxc"
	}
	return "qemu"
}

// kind is VM of CT, voor de stappen en het logboek.
func (r *runCtx) kind() string {
	if r.guestType() == "lxc" {
		return "CT"
	}
	return "VM"
}

// vmState is de bewaarde voortgang van het maken van één VM.
type vmState struct {
	VMID  int    `json:"vmid"`
	Phase string `json:"phase"`
	UPID  string `json:"upid,omitempty"`
	// CloneHost is de host waar de kloon staat tot hij verhuist (fase
	// migrate): de host van een template op niet-gedeelde storage.
	CloneHost string `json:"clone_host,omitempty"`
	// OSTemplate en Run horen bij een nieuwe CT (fase 17): de
	// containertemplate, en de state van de run die op de host loopt.
	OSTemplate string          `json:"ostemplate,omitempty"`
	Run        json.RawMessage `json:"run,omitempty"`
}

func (r *runCtx) saveVM(ctx context.Context, st *jobs.Step, vs vmState) error {
	if err := st.SetState(ctx, vs); err != nil {
		return err
	}
	return st.Flush(ctx)
}

// task start een Proxmox-taak en wacht erop. Het id staat in de state, zodat
// een hervatte stap op dezelfde taak verder wacht.
func (r *runCtx) task(ctx context.Context, st *jobs.Step, vs *vmState, start func() (string, error)) error {
	if vs.UPID == "" {
		upid, err := start()
		if err != nil {
			return err
		}
		if upid == "" {
			return nil
		}
		vs.UPID = upid
		if err := r.saveVM(ctx, st, *vs); err != nil {
			return err
		}
	}
	err := r.waitTask(ctx, st, vs.UPID)
	vs.UPID = ""
	return err
}

// waitTask wacht tot een Proxmox-taak klaar is. De voortgangsregels van
// Proxmox blijven weg; bij een fout komen de laatste regels in de stap.
func (r *runCtx) waitTask(ctx context.Context, st *jobs.Step, upid string) error {
	failures := 0
	t := time.NewTicker(r.s.Poll)
	defer t.Stop()
	for {
		status, err := r.api.TaskStatus(ctx, upid)
		switch {
		case err != nil && ctx.Err() == nil:
			failures++
			if failures >= 5 {
				return fmt.Errorf("status van de Proxmox-taak opvragen: %w", err)
			}
		case err == nil && !status.Running():
			if status.OK() {
				return nil
			}
			if lines, err := r.api.TaskLog(ctx, upid); err == nil {
				for _, l := range lines[max(0, len(lines)-10):] {
					st.Logf("  %s", l)
				}
			}
			return fmt.Errorf("taak in Proxmox mislukt: %s", status.ExitStatus)
		case err == nil:
			failures = 0
		}
		select {
		case <-ctx.Done():
			cause := context.Cause(ctx)
			if errors.Is(cause, jobs.ErrCanceled) {
				sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
				defer cancel()
				if err := r.api.StopTask(sctx, upid); err == nil {
					st.Logf("Proxmox-taak gestopt")
				}
			}
			return cause
		case <-t.C:
		}
	}
}

func (r *runCtx) createVM(ctx context.Context, st *jobs.Step, n *plannedNode) error {
	var vs vmState
	st.State(&vs)
	img := proxmox.Guest{Type: r.guestType(), VMID: r.p.Target.ImageVMID}
	if vs.VMID == 0 {
		res, err := r.api.Resources(ctx)
		if err != nil {
			return err
		}
		for _, x := range res {
			if x.Type == img.Type && x.VMID == img.VMID {
				img.Node = x.Node
			}
		}
		if img.Node == "" {
			return fmt.Errorf("de template (%s %d) bestaat niet meer in Proxmox", r.kind(), img.VMID)
		}
		id := n.VMID
		if !n.VMIDChosen || id == 0 {
			var err error
			if id, err = r.api.NextID(ctx); err != nil {
				return err
			}
		}
		vs = vmState{VMID: id, Phase: "clone"}
		if err := r.saveVM(ctx, st, vs); err != nil {
			return err
		}
	} else if vs.Phase == "clone" && vs.UPID == "" {
		// Onderbroken voor de kloon begon: de golden image opnieuw opzoeken.
		res, err := r.api.Resources(ctx)
		if err != nil {
			return err
		}
		for _, x := range res {
			if x.Type == img.Type && x.VMID == img.VMID {
				img.Node = x.Node
			}
		}
	}
	g := r.guest(vs, n)
	storage := or(n.Storage, r.p.Target.Storage)

	if vs.Phase == "clone" {
		// Een template op niet-gedeelde storage kan Proxmox alleen op zijn
		// eigen host klonen; de kopie verhuist daarna.
		if vs.UPID == "" && img.Node != "" && img.Node != n.Host && !r.imageShared(ctx) {
			vs.CloneHost = img.Node
		}
		target, cloneStorage := n.Host, storage
		if vs.CloneHost != "" {
			target = vs.CloneHost
			if !r.storageOn(ctx, storage, vs.CloneHost) {
				cloneStorage = ""
			}
		}
		if cloneStorage != "" {
			st.Logf("%s %d klonen uit %s naar %s, schijf op %s", r.kind(), vs.VMID, r.p.ImageName, target, cloneStorage)
		} else {
			st.Logf("%s %d klonen uit %s naar %s", r.kind(), vs.VMID, r.p.ImageName, target)
		}
		err := r.task(ctx, st, &vs, func() (string, error) {
			return r.api.Clone(ctx, img, vs.VMID, n.Hostname, target, cloneStorage)
		})
		if err != nil {
			return fmt.Errorf("klonen: %w", err)
		}
		if err := r.s.linkCreated(ctx, st, r.actor, n, &r.p.Target.ProxmoxID, vs.VMID); err != nil {
			return err
		}
		r.s.noteClonedFrom(ctx, st, n.ID, "VM-template "+r.p.ImageName)
		vs.Phase = "config"
		if vs.CloneHost != "" {
			vs.Phase = "migrate"
		}
		if err := r.saveVM(ctx, st, vs); err != nil {
			return err
		}
	}

	if vs.Phase == "migrate" {
		src := proxmox.Guest{Type: r.guestType(), Node: vs.CloneHost, VMID: vs.VMID}
		// Bij een hervatting kan de verhuizing al klaar zijn.
		done := false
		if res, err := r.api.Resources(ctx); err == nil {
			for _, x := range res {
				if x.Type == src.Type && x.VMID == vs.VMID && x.Node == n.Host {
					done = true
				}
			}
		}
		if !done {
			// Op gedeelde storage verhuist alleen de configuratie.
			to := storage
			if r.storageShared(ctx, storage) {
				to = ""
			}
			st.Logf("%s %d verhuizen van %s naar %s", r.kind(), vs.VMID, vs.CloneHost, n.Host)
			if err := r.task(ctx, st, &vs, func() (string, error) { return r.api.MigrateTo(ctx, src, n.Host, to) }); err != nil {
				return fmt.Errorf("verhuizen naar %s: %w", n.Host, err)
			}
		}
		vs.Phase = "config"
		if err := r.saveVM(ctx, st, vs); err != nil {
			return err
		}
	}

	if vs.Phase == "config" {
		form := r.vmConfig(n)
		if r.guestType() == "lxc" {
			form = r.ctConfig(n)
		}
		st.Logf("%d vCPU, %d MB geheugen, netwerk %s", n.VM.CPU, n.VM.MemoryMiB, form.Get("net0"))
		if ip := form.Get("ipconfig0"); ip != "" {
			st.Logf("cloud-init: %s", ip)
		}
		if err := r.task(ctx, st, &vs, func() (string, error) { return r.api.SetConfig(ctx, g, form) }); err != nil {
			return fmt.Errorf("configureren: %w", err)
		}
		vs.Phase = "resize"
		if err := r.saveVM(ctx, st, vs); err != nil {
			return err
		}
	}

	if vs.Phase == "resize" {
		cfg, err := r.api.Config(ctx, g)
		if err != nil {
			return err
		}
		disk, _, size, ok := proxmox.BootDisk(cfg)
		switch {
		case !ok:
			return fmt.Errorf("de nieuwe %s heeft geen schijf om van op te starten", r.kind())
		case size >= n.VM.DiskGiB:
			st.Logf("schijf %s is %d GB; groter dan gevraagd, dus zo gelaten", disk, size)
		default:
			st.Logf("schijf %s van %d naar %d GB", disk, size, n.VM.DiskGiB)
			if err := r.task(ctx, st, &vs, func() (string, error) {
				return r.api.Resize(ctx, g, disk, strconv.Itoa(n.VM.DiskGiB)+"G")
			}); err != nil {
				return fmt.Errorf("schijf vergroten: %w", err)
			}
		}
		vs.Phase = "start"
		if err := r.saveVM(ctx, st, vs); err != nil {
			return err
		}
	}

	if vs.Phase == "start" {
		running := false
		if res, err := r.api.Resources(ctx); err == nil {
			for _, x := range res {
				if x.Type == g.Type && x.VMID == vs.VMID {
					running = x.Status == "running"
				}
			}
		}
		if !running {
			st.Logf("%s %d starten", r.kind(), vs.VMID)
			if err := r.task(ctx, st, &vs, func() (string, error) { return r.api.Power(ctx, g, "start") }); err != nil {
				return fmt.Errorf("starten: %w", err)
			}
		}
		vs.Phase = "done"
		if err := r.saveVM(ctx, st, vs); err != nil {
			return err
		}
	}
	st.Logf("%s %d draait op %s", r.kind(), vs.VMID, n.Host)
	return nil
}

// imageShared zegt of de schijf van de template op gedeelde storage staat.
func (r *runCtx) imageShared(ctx context.Context) bool {
	if r.p.ImageStorage == "" {
		return r.p.ImageShared
	}
	return r.storageShared(ctx, r.p.ImageStorage)
}

func (r *runCtx) storageShared(ctx context.Context, name string) bool {
	list, err := r.s.pve.Storages(ctx, r.p.Target.ProxmoxID)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(list, func(st proxmox.StorageInfo) bool { return st.Name == name && st.Shared })
}

// storageOn zegt of een storage op host bestaat.
func (r *runCtx) storageOn(ctx context.Context, name, host string) bool {
	if name == "" {
		return true
	}
	list, err := r.s.pve.Storages(ctx, r.p.Target.ProxmoxID)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(list, func(st proxmox.StorageInfo) bool { return st.Name == name && st.On(host) })
}

// vmConfig is de configuratie van een nieuwe VM: vorm, netwerk en
// cloud-init.
func (r *runCtx) vmConfig(n *plannedNode) url.Values {
	t := r.p.Target
	net0 := "virtio,bridge=" + t.Bridge
	if t.VLAN != nil {
		net0 += ",tag=" + strconv.Itoa(*t.VLAN)
	}
	form := url.Values{
		"cores":  {strconv.Itoa(n.VM.CPU)},
		"memory": {strconv.Itoa(n.VM.MemoryMiB)},
		"net0":   {net0},
		"agent":  {"enabled=1"},
		"onboot": {"1"},
		"tags":   {"clusterforge;" + r.p.Cluster.Slug},
		"description": {fmt.Sprintf("Beheerd door ClusterForge: cluster %s, rol %s, template %s %s.",
			r.p.Cluster.Name, n.Role, r.p.Template, r.p.Version)},
	}
	if t.Network == "static" {
		form.Set("ipconfig0", fmt.Sprintf("ip=%s/%d,gw=%s", n.Address, n.Prefix, t.Gateway))
		if len(t.DNS) > 0 {
			form.Set("nameserver", strings.Join(t.DNS, " "))
		}
	} else {
		form.Set("ipconfig0", "ip=dhcp")
	}
	if t.SSHKeys != "" {
		// Proxmox wil de sleutels nog eens URL-gecodeerd, met %20 voor spaties.
		form.Set("sshkeys", strings.ReplaceAll(url.QueryEscape(t.SSHKeys+"\n"), "+", "%20"))
	}
	return form
}

// ctConfig is de configuratie van een nieuwe CT: vorm en netwerk. Een CT
// heeft geen cloud-init; Proxmox zet hostname en adres zelf bij het starten.
func (r *runCtx) ctConfig(n *plannedNode) url.Values {
	t := r.p.Target
	net0 := "name=eth0,bridge=" + t.Bridge
	if t.VLAN != nil {
		net0 += ",tag=" + strconv.Itoa(*t.VLAN)
	}
	// Een CT uit een CT-template kan alleen met een vast adres (checkTarget).
	net0 += fmt.Sprintf(",ip=%s/%d,gw=%s", n.Address, n.Prefix, t.Gateway)
	form := url.Values{
		"hostname": {n.Hostname},
		"cores":    {strconv.Itoa(n.VM.CPU)},
		"memory":   {strconv.Itoa(n.VM.MemoryMiB)},
		"net0":     {net0},
		"onboot":   {"1"},
		"tags":     {"clusterforge;" + r.p.Cluster.Slug},
		"description": {fmt.Sprintf("Beheerd door ClusterForge: cluster %s, rol %s, template %s %s.",
			r.p.Cluster.Name, n.Role, r.p.Template, r.p.Version)},
	}
	if len(t.DNS) > 0 {
		form.Set("nameserver", strings.Join(t.DNS, " "))
	}
	return form
}

// enrollAll schrijft in elke nieuwe VM een aanmeldbestand voor cf-agent en
// wacht tot alle agents zich gemeld hebben.
func (r *runCtx) enrollAll(ctx context.Context, st *jobs.Step) error {
	var mu sync.Mutex
	logf := func(format string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		st.Logf(format, a...)
		_ = st.Flush(ctx)
	}
	g, gctx := errgroup.WithContext(ctx)
	for i := range r.p.Nodes {
		n := &r.p.Nodes[i]
		g.Go(func() error { return r.enroll(gctx, n, logf) })
	}
	return g.Wait()
}

func (r *runCtx) enrolled(ctx context.Context, n *plannedNode) (bool, error) {
	row, err := r.s.q.GetDeployNode(ctx, n.ID)
	if err != nil {
		return false, err
	}
	// Ook de facts moeten er zijn: de software-stap leest de netwerkkaart
	// daaruit, en ze kunnen na de eerste heartbeat binnenkomen.
	return row.AgentProtocol != nil && row.HeartbeatAt != nil && time.Since(*row.HeartbeatAt) < status.HeartbeatLate && len(row.Facts) > 0, nil
}

func (r *runCtx) enroll(ctx context.Context, n *plannedNode, logf func(string, ...any)) error {
	if ok, err := r.enrolled(ctx, n); err != nil || ok {
		if ok {
			logf("%s: agent is al aangemeld", n.Hostname)
		}
		return err
	}
	row, err := r.s.q.GetNode(ctx, n.ID)
	if err != nil {
		return err
	}
	if row.Node.PveVmid == nil {
		return fmt.Errorf("%s heeft nog geen %s", n.Hostname, r.kind())
	}
	if r.p.Target.NewCT() || n.VM.Own != nil {
		// De agent op de host zette cf-agent met een aanmeldbestand in de CT
		// (createCT); hier alleen wachten tot hij zich meldt.
		logf("%s: wachten tot cf-agent in de CT zich aanmeldt", n.Hostname)
		start := time.Now()
		if err := r.poll(ctx, r.s.EnrollTimeout, func(ctx context.Context) (bool, error) { return r.enrolled(ctx, n) }); err != nil {
			return fmt.Errorf("%s: cf-agent meldt zich niet aan; kan de CT %s bereiken, en NATS op poort 4222? Zie journalctl -u cf-agent in de CT (pct enter %d). (%w)",
				n.Hostname, r.p.ServerURL, *row.Node.PveVmid, err)
		}
		logf("%s: agent aangemeld na %s", n.Hostname, seconds(time.Since(start)))
		return nil
	}
	if r.guestType() == "lxc" {
		return r.enrollCT(ctx, n, logf)
	}
	g := proxmox.Guest{Type: "qemu", Node: n.Host, VMID: int(*row.Node.PveVmid)}
	// De VM kan intussen verhuisd zijn.
	if res, err := r.api.Resources(ctx); err == nil {
		for _, x := range res {
			if x.Type == "qemu" && x.VMID == g.VMID {
				g.Node = x.Node
			}
		}
	}

	logf("%s: wachten op de QEMU guest agent", n.Hostname)
	start := time.Now()
	if err := r.poll(ctx, r.s.GuestAgentTimeout, func(ctx context.Context) (bool, error) {
		return r.api.AgentPing(ctx, g) == nil, nil
	}); err != nil {
		return fmt.Errorf("%s: de QEMU guest agent antwoordt niet; staat qemu-guest-agent in de golden image? (%w)", n.Hostname, err)
	}
	logf("%s: guest agent antwoordt na %s", n.Hostname, seconds(time.Since(start)))

	by := uuid.Nil
	if r.j.RequestedBy != nil {
		by = *r.j.RequestedBy
	}
	token, _, err := r.s.agents.CreateToken(ctx, by, agents.TokenInput{
		Description: "Uitrol " + r.p.Cluster.Name, NodeID: &n.ID, MaxUses: 1, TTL: time.Hour,
	})
	if err != nil {
		return err
	}
	// Een http-adres stelde de beheerder zelf zo in; de agent weigert http
	// anders (zie agent.EnrollFile).
	file := map[string]any{
		"server": r.p.ServerURL, "token": token, "allow_http": strings.HasPrefix(r.p.ServerURL, "http://"),
	}
	if r.s.PinFor != nil {
		if pin := r.s.PinFor(r.p.ServerURL); pin != "" {
			file["pin"] = pin
		}
	}
	body, _ := json.Marshal(file)
	if err := r.api.AgentFileWrite(ctx, g, enrollPath, string(body)+"\n"); err != nil {
		return fmt.Errorf("%s: aanmeldbestand schrijven: %w", n.Hostname, err)
	}
	logf("%s: aanmeldbestand geschreven; wachten op cf-agent", n.Hostname)
	start = time.Now()
	if err := r.poll(ctx, r.s.EnrollTimeout, func(ctx context.Context) (bool, error) { return r.enrolled(ctx, n) }); err != nil {
		return fmt.Errorf("%s: cf-agent meldt zich niet aan; kan de VM %s bereiken, en NATS op poort 4222? (%w)", n.Hostname, r.p.ServerURL, err)
	}
	logf("%s: agent aangemeld na %s", n.Hostname, seconds(time.Since(start)))
	return nil
}

// enrollCT zet een token klaar waarmee de agent in de nieuwe CT zich zelf
// aanmeldt (agents/claim): een CT heeft geen guest agent om een
// aanmeldbestand in te zetten. Het token geldt alleen voor deze node, en
// alleen vanaf het adres dat de CT van de uitrol kreeg.
func (r *runCtx) enrollCT(ctx context.Context, n *plannedNode, logf func(string, ...any)) error {
	if n.Address == "" {
		return fmt.Errorf("%s heeft geen vast adres; een CT meldt zich alleen aan vanaf een vast adres", n.Hostname)
	}
	by := uuid.Nil
	if r.j.RequestedBy != nil {
		by = *r.j.RequestedBy
	}
	if _, _, err := r.s.agents.CreateToken(ctx, by, agents.TokenInput{
		Description: "Uitrol " + r.p.Cluster.Name + " (CT)", NodeID: &n.ID, MaxUses: 1, TTL: time.Hour, ClaimIP: n.Address,
	}); err != nil {
		return err
	}
	logf("%s: wachten tot cf-agent in de CT zich aanmeldt vanaf %s", n.Hostname, n.Address)
	start := time.Now()
	if err := r.poll(ctx, r.s.GuestAgentTimeout+r.s.EnrollTimeout, func(ctx context.Context) (bool, error) { return r.enrolled(ctx, n) }); err != nil {
		return fmt.Errorf("%s: cf-agent meldt zich niet aan. Is de CT gemaakt met ct-template.sh (claim.json met het adres van ClusterForge), "+
			"kan hij ClusterForge bereiken, en NATS op poort 4222? Komt zijn verkeer bij ClusterForge aan vanaf %s, dus zonder NAT? (%w)",
			n.Hostname, n.Address, err)
	}
	logf("%s: agent aangemeld na %s", n.Hostname, seconds(time.Since(start)))
	return nil
}

var errTimeout = errors.New("wachten duurde te lang")

func (r *runCtx) poll(ctx context.Context, limit time.Duration, check func(context.Context) (bool, error)) error {
	return r.s.poll(ctx, limit, check)
}

func (s *Service) poll(ctx context.Context, limit time.Duration, check func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeoutCause(ctx, limit, errTimeout)
	defer cancel()
	t := time.NewTicker(s.Poll)
	defer t.Stop()
	for {
		ok, err := check(ctx)
		if err != nil && ctx.Err() == nil {
			return err
		}
		if ok {
			return nil
		}
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-t.C:
		}
	}
}

func seconds(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%d s", int(d.Seconds()))
	}
	return fmt.Sprintf("%d min %d s", int(d.Minutes()), int(d.Seconds())%60)
}

// renderContext bouwt wat de sjablonen zien, met de adressen en
// netwerkkaarten uit de facts van de nodes.
func (r *runCtx) renderContext(ctx context.Context) (templates.Context, error) {
	secrets, nodes, err := r.renderInputs(ctx)
	if err != nil {
		return templates.Context{}, err
	}
	return r.p.spec().Context(r.tpl, secrets, nodes)
}

// renderInputs leest de geheimen van het cluster en wat de server van de
// nodes weet.
func (r *runCtx) renderInputs(ctx context.Context) (map[string]string, map[uuid.UUID]NodeState, error) {
	secrets, err := r.s.openSecrets(ctx, r.p.ClusterID, r.p.Secrets)
	if err != nil {
		return nil, nil, err
	}
	nodes := map[uuid.UUID]NodeState{}
	for _, n := range r.p.Nodes {
		row, err := r.s.q.GetDeployNode(ctx, n.ID)
		if err != nil {
			return nil, nil, err
		}
		nodes[n.ID] = nodeState(row.PrimaryIp, row.Facts)
	}
	return secrets, nodes, nil
}

// apply voert de stappen van de template op één node uit.
// apply zet de stappen van een node: zonder late alle stappen behalve die
// met after_all, met late alleen die.
func (r *runCtx) apply(ctx context.Context, st *jobs.Step, n *plannedNode, late bool) error {
	row, err := r.s.q.GetDeployNode(ctx, n.ID)
	if err != nil {
		return err
	}
	if row.AgentProtocol == nil || *row.AgentProtocol < protocol.ApplySince {
		return fmt.Errorf("de agent op %s is te oud voor deploystappen; bouw de golden image opnieuw", n.Hostname)
	}
	steps, err := r.nodeSteps(ctx, n)
	if err != nil {
		return err
	}
	steps = PhaseSteps(steps, late)
	id := r.j.ID.String() + "-" + n.ID.String()
	if late {
		id += "-laat"
	}
	var as applyState
	st.State(&as)
	_, err = ApplySteps(ctx, r.s.bus, ApplyOptions{
		Pending: as.Pending, SavePending: func(list []protocol.ServiceStep) error {
			as.Pending = list
			return st.SetState(ctx, as)
		},
		NodeID: n.ID, Hostname: n.Hostname, CommandID: id, Retry: 5 * r.s.Poll,
		Logf: st.Logf, Flush: func() { _ = st.Flush(ctx) },
	}, steps)
	return err
}

// nodeSteps rendert alle stappen van een node.
func (r *runCtx) nodeSteps(ctx context.Context, n *plannedNode) ([]templates.Step, error) {
	secrets, nodes, err := r.renderInputs(ctx)
	if err != nil {
		return nil, err
	}
	return RenderNode(r.tpl, r.p.spec(), secrets, nodes, n.ID)
}

// lateSteps zijn de stappen met after_all van een node.
func (r *runCtx) lateSteps(ctx context.Context, n *plannedNode) ([]templates.Step, error) {
	steps, err := r.nodeSteps(ctx, n)
	if err != nil {
		return nil, err
	}
	return PhaseSteps(steps, true), nil
}

// applyState is de state van een stap die software zet: de herstarts die nog
// moeten, zodat een volgende poging ze niet vergeet.
type applyState struct {
	Pending []protocol.ServiceStep `json:"pending,omitempty"`
}

// PhaseSteps geeft de stappen zonder after_all (late false) of alleen die
// met after_all (late true), in hun volgorde.
func PhaseSteps(steps []templates.Step, late bool) []templates.Step {
	var out []templates.Step
	for _, s := range steps {
		if s.AfterAll == late {
			out = append(out, s)
		}
	}
	return out
}

// check voert de controles van de template uit.
func (r *runCtx) check(ctx context.Context, st *jobs.Step) error {
	c, err := r.renderContext(ctx)
	if err != nil {
		return err
	}
	err = r.s.Check(ctx, r.p.ClusterID, r.tpl, c, 0, st.Logf, func() { _ = st.Flush(ctx) })
	if err == nil || ctx.Err() != nil {
		return err
	}
	if why := r.diagnose(ctx, st); len(why) > 0 {
		return fmt.Errorf("%w; laatste fout op %s", err, strings.Join(why, "; "))
	}
	return err
}

// Check voert de controles van een template uit: een node heeft het VIP en
// de HTTP-controle slaagt. Is limit groter dan nul, dan wacht elke controle
// hoogstens zo lang, ook als de template meer tijd geeft. flush bewaart wat
// logf schreef en mag nil zijn.
func (s *Service) Check(ctx context.Context, clusterID uuid.UUID, tpl *templates.Template, c templates.Context, limit time.Duration,
	logf func(string, ...any), flush func()) error {
	if flush == nil {
		flush = func() {}
	}
	checks, err := tpl.RenderChecks(c)
	if err != nil {
		return err
	}
	for _, ch := range checks {
		within := ch.Within()
		if limit > 0 && limit < within {
			within = limit
		}
		start := time.Now()
		switch {
		case ch.VIPOwned != nil:
			vip := ch.VIPOwned.VIP
			logf("wachten tot een node %s heeft", vip)
			flush()
			var owner string
			err := s.poll(ctx, within, func(ctx context.Context) (bool, error) {
				vips, err := s.q.ListVIPsByCluster(ctx, clusterID)
				if err != nil {
					return false, err
				}
				for _, v := range vips {
					if v.Vip.Address.String() == vip && v.OwnerHostname != nil {
						owner = *v.OwnerHostname
						return true, nil
					}
				}
				return false, nil
			})
			if err != nil {
				return fmt.Errorf("geen enkele node heeft %s na %s; kijk naar keepalived met journalctl -u keepalived", vip, seconds(within))
			}
			logf("%s staat op %s (na %s)", vip, owner, seconds(time.Since(start)))
		case ch.HTTP != nil:
			logf("GET %s", ch.HTTP.URL)
			flush()
			var last string
			err := s.poll(ctx, within, func(ctx context.Context) (bool, error) {
				code, err := s.HTTPGet(ctx, ch.HTTP.URL)
				if err != nil {
					var ue *url.Error
					if errors.As(err, &ue) {
						err = ue.Err
					}
					last = err.Error()
					return false, nil
				}
				last = fmt.Sprintf("status %d", code)
				return code == ch.HTTP.Expect, nil
			})
			if err != nil {
				return fmt.Errorf("%s geeft na %s nog geen %d; laatste antwoord: %s", ch.HTTP.URL, seconds(within), ch.HTTP.Expect, last)
			}
			logf("%s geeft %d", ch.HTTP.URL, ch.HTTP.Expect)
		case ch.KubeReady != nil:
			want := make([]string, 0, len(c.Nodes))
			for _, n := range c.Nodes {
				want = append(want, n.Hostname)
			}
			logf("wachten tot %s Ready zijn in Kubernetes", strings.Join(want, ", "))
			flush()
			if s.Kube == nil {
				return errors.New("ClusterForge kan Kubernetes niet bevragen; de kube-brug ontbreekt")
			}
			last := ""
			err := s.poll(ctx, within, func(ctx context.Context) (bool, error) {
				missing, err := s.Kube.NotReady(ctx, clusterID, want)
				switch {
				case err != nil:
					last = err.Error()
				case len(missing) > 0:
					last = "nog niet Ready: " + strings.Join(missing, ", ")
				}
				return err == nil && len(missing) == 0, nil
			})
			if err != nil {
				return fmt.Errorf("na %s is niet elke node Ready in Kubernetes (%s); kijk op een server met sudo kubectl get nodes", seconds(within), last)
			}
			logf("alle %d nodes zijn Ready (na %s)", len(want), seconds(time.Since(start)))
		case ch.UDP != nil:
			logf("UDP-vraag (%s) naar %s", ch.UDP.Probe, ch.UDP.Addr)
			flush()
			last := ""
			err := s.poll(ctx, within, func(ctx context.Context) (bool, error) {
				if s.UDPProbe == nil {
					return true, nil
				}
				if err := s.UDPProbe(ctx, ch.UDP.Addr, templates.UDPProbes[ch.UDP.Probe]); err != nil {
					last = err.Error()
					return false, nil
				}
				return true, nil
			})
			if err != nil {
				return fmt.Errorf("%s antwoordt na %s niet over UDP (%s). Komt het antwoord van het IP van de node in plaats van het VIP, "+
					"of laat een firewall UDP niet door?", ch.UDP.Addr, seconds(within), last)
			}
			logf("%s antwoordt over UDP vanaf het VIP (na %s)", ch.UDP.Addr, seconds(time.Since(start)))
		}
		flush()
	}
	return nil
}

// activate maakt de nodes actief, zodat ze meetellen voor het cluster.
func (r *runCtx) activate(ctx context.Context, st *jobs.Step) error {
	// De netwerkkaart van het VIP is die van de nodes, als ze overal gelijk is.
	iface := ""
	if r.p.VIP != "" {
		c, err := r.renderContext(ctx)
		if err != nil {
			return err
		}
		for i, n := range c.Nodes {
			if i == 0 {
				iface = n.Interface
			} else if n.Interface != iface {
				iface = ""
				break
			}
		}
	}
	err := pgx.BeginFunc(ctx, r.s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		// Backlog 342: dezelfde volgorde van sloten als de statusevaluator
		// (nodes, dan het cluster, dan de VIP's). Eerst de VIP en dan de
		// nodes gaf af en toe een deadlock met SetVIPOwner. De nodes op id,
		// zoals de evaluator ze leest.
		nodes := slices.Clone(r.p.Nodes)
		slices.SortFunc(nodes, func(a, b plannedNode) int { return strings.Compare(a.ID.String(), b.ID.String()) })
		for _, n := range nodes {
			row, err := q.SetNodeLifecycle(ctx, store.SetNodeLifecycleParams{NodeID: n.ID, Lifecycle: store.NodeLifecycleActive})
			if err != nil {
				return err
			}
			if row.Previous == store.NodeLifecycleActive {
				continue
			}
			if err := r.s.ev.Write(ctx, q, events.Event{
				Actor: r.actor, SubjectType: "node", SubjectID: n.ID.String(), ClusterID: &r.p.ClusterID,
				Action: "node.lifecycle_changed",
				Payload: map[string]any{
					"hostname": n.Hostname, "from": row.Previous, "to": store.NodeLifecycleActive,
					"job_id": r.j.ID, "title": r.j.Title,
				},
			}); err != nil {
				return err
			}
		}
		// De gewenste staat staat nu op alle nodes.
		if err := q.MarkSpecApplied(ctx, r.p.ClusterID); err != nil {
			return err
		}
		if iface != "" {
			if err := q.SetVIPInterface(ctx, store.SetVIPInterfaceParams{ClusterID: r.p.ClusterID, Address: r.p.VIP, Interface: iface}); err != nil {
				return err
			}
		}
		return r.s.ev.Write(ctx, q, events.Event{
			Actor: r.actor, SubjectType: "cluster", SubjectID: r.p.ClusterID.String(), ClusterID: &r.p.ClusterID,
			Action: "cluster.deployed",
			Payload: map[string]any{
				"name": r.p.Cluster.Name, "template": r.p.Template, "version": r.p.Version, "nodes": len(r.p.Nodes),
				"job_id": r.j.ID,
			},
		})
	})
	if err != nil {
		return err
	}
	if r.s.Changed != nil {
		r.s.Changed()
	}
	st.Logf("%d nodes zijn actief en tellen mee voor de status van %s", len(r.p.Nodes), r.p.Cluster.Name)
	return nil
}

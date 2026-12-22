package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/drift"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/health"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// nodeState is de state van een nodestap. AppliedAt en Steps staan vast
// voor het eerste commando de deur uitgaat. Een hervatte stap vergelijkt dan
// niet opnieuw, want het herstel was al begonnen en de vingerafdrukken
// kloppen daarna vanzelf niet meer, en past dezelfde stappen toe, zodat de
// agent elk commando aan zijn id herkent.
type nodeState struct {
	AppliedAt *time.Time `json:"applied_at,omitempty"`
	Steps     []string   `json:"steps,omitempty"`
	// Pending zijn de herstarts die nog moeten na een gewijzigd bestand. Een
	// volgende poging ziet dat bestand ongewijzigd en zou ze anders vergeten
	// (storing 22/12).
	Pending []protocol.ServiceStep `json:"pending,omitempty"`
}

// run voert cluster.apply uit. Stappen worden aan hun volgorde herkend en
// het plan ligt vast in de parameters, dus elke poging doorloopt dezelfde
// nodes in dezelfde volgorde.
func (s *Service) run(ctx context.Context, j *jobs.Job) error {
	var p Plan
	if err := j.Decode(&p); err != nil {
		return err
	}
	if p.Mode != ModeRemediate && p.Mode != ModeChange {
		return fmt.Errorf("onbekende modus %q", p.Mode)
	}
	// Bovenaan elke poging, ook na een herstart van de server.
	d, err := s.current(ctx, p)
	if err != nil {
		return err
	}
	// Dump vooraf (plugin veiligheidskopie): vóór er iets verandert.
	if p.Mode == ModeChange && p.PreDump && s.Dumps != nil {
		if err := s.Dumps.DumpBeforeUpdate(ctx, j, p.ClusterID); err != nil {
			return err
		}
	}
	// Omhoog schalen: eerst de nieuwe VM's met hun agents, zodat de
	// bestaande nodes ze met hun adres en netwerkkaart kunnen renderen.
	if len(p.NewNodes) > 0 {
		g, err := s.dep.Grow(ctx, j, p.ClusterID, d.Spec, p.ServerURL, p.NewNodes)
		if err != nil {
			return err
		}
		defer g.Close(ctx)
		for i, n := range p.NewNodes {
			if err := j.Step(ctx, "VM "+n.Hostname+" maken", func(ctx context.Context, st *jobs.Step) error {
				return g.CreateVM(ctx, st, i)
			}); err != nil {
				return err
			}
		}
		if err := j.Step(ctx, "Agents aanmelden", g.Enroll); err != nil {
			return err
		}
	}
	for i := range p.Nodes {
		n := &p.Nodes[i]
		name, step := "Herstel op "+n.Hostname, s.remediate
		if p.Mode == ModeChange {
			name, step = "Toepassen op "+n.Hostname, s.change
		}
		if len(n.VIPs) > 0 {
			name += " (VIP-eigenaar)"
		}
		if p.Mode == ModeChange && n.Start {
			if err := j.Step(ctx, n.Hostname+" starten", func(ctx context.Context, st *jobs.Step) error {
				return s.startOffline(ctx, st, n)
			}); err != nil {
				return err
			}
		}
		if p.Mode == ModeChange {
			if err := s.snapshotBefore(ctx, j, p.ClusterID, n, d.Template, p.PreSnapshot); err != nil {
				return err
			}
		}
		if err := j.Step(ctx, name, func(ctx context.Context, st *jobs.Step) error {
			return step(ctx, j, st, p, n)
		}); err != nil {
			return err
		}
	}
	// De nieuwe nodes als laatste: nu kennen de bestaande hun adres al.
	for _, n := range p.NewNodes {
		if err := j.Step(ctx, "Toepassen op "+n.Hostname+" (nieuw)", func(ctx context.Context, st *jobs.Step) error {
			return s.join(ctx, j, st, p, n)
		}); err != nil {
			return err
		}
	}
	if err := s.checkBetween(ctx, j, p); err != nil {
		return err
	}
	if s.PVE != nil && d.Template != nil && d.Template.Autostart && len(p.Nodes) > 0 {
		return j.Step(ctx, "Meestarten met de host", func(ctx context.Context, st *jobs.Step) error {
			s.autostart(ctx, st, p.Nodes)
			return nil
		})
	}
	return nil
}

// checkBetween zet na de laatste node de stappen met after_all op elke node
// van het cluster, ook op een node waar niets veranderde: die moet de andere
// nog vertrouwen. Zonder zulke stappen gebeurt er niets.
func (s *Service) checkBetween(ctx context.Context, j *jobs.Job, p Plan) error {
	d, err := s.current(ctx, p)
	if err != nil {
		return err
	}
	late := map[uuid.UUID][]templates.Step{}
	for _, n := range d.Spec.Nodes {
		rendered, err := d.Render(n.NodeID)
		if err != nil {
			return fmt.Errorf("de stappen van %s zijn niet te renderen: %w", n.Hostname, err)
		}
		if steps := deploy.PhaseSteps(rendered, true); len(steps) > 0 {
			late[n.NodeID] = steps
		}
	}
	if len(late) == 0 {
		return nil
	}
	return j.Step(ctx, "Controle tussen de nodes", func(ctx context.Context, st *jobs.Step) error {
		var errs []error
		for _, n := range d.Spec.Nodes {
			steps := late[n.NodeID]
			if len(steps) == 0 {
				continue
			}
			rows, err := s.q.ListDriftNodes(ctx, store.ListDriftNodesParams{NodeID: &n.NodeID})
			if err != nil {
				return err
			}
			if len(rows) == 0 {
				continue
			}
			if err := nodeUsable(rows[0], ModeChange); err != nil {
				// Een node buiten de taak die uit staat, houdt haar niet tegen.
				if slices.ContainsFunc(p.Nodes, func(pn PlanNode) bool { return pn.NodeID == n.NodeID }) {
					errs = append(errs, fmt.Errorf("%s is niet gecontroleerd: %w", n.Hostname, err))
				}
				st.Logf("%s overgeslagen: %v", n.Hostname, err)
				continue
			}
			st.Logf("controle op %s", n.Hostname)
			_ = st.Flush(ctx)
			if _, err := deploy.ApplySteps(ctx, s.bus, deploy.ApplyOptions{
				NodeID: n.NodeID, Hostname: n.Hostname, CommandID: j.ID.String() + "-" + n.NodeID.String() + "-controle", Retry: s.Retry,
				Logf: st.Logf, Flush: func() { _ = st.Flush(ctx) },
			}, steps); err != nil {
				if ctx.Err() != nil {
					return err
				}
				// Verder kijken: welke nodes elkaar niet meer vertrouwen, zie je
				// pas als elke node geprobeerd is.
				st.Logf("%s: %v", n.Hostname, err)
				errs = append(errs, fmt.Errorf("%s: %w", n.Hostname, err))
			}
		}
		return errors.Join(errs...)
	})
}

// memState is de state van één PVE-actie binnen een stap die zijn eigen
// state niet deelt. Na een herstart van de server begint de actie opnieuw;
// onboot zetten mag twee keer.
type memState struct{ v []byte }

func (m *memState) State(v any) bool {
	if m.v == nil {
		return false
	}
	return json.Unmarshal(m.v, v) == nil
}

func (m *memState) SetState(_ context.Context, v any) error {
	b, err := json.Marshal(v)
	m.v = b
	return err
}

// autostart zet onboot aan op de Proxmox-gast van elke node waar het uit
// staat. Nooit fataal: een node zonder gast of zonder agent op zijn host
// krijgt een regel in de log.
func (s *Service) autostart(ctx context.Context, st *jobs.Step, nodes []PlanNode) {
	on := true
	for _, n := range nodes {
		row, err := s.q.GetNode(ctx, n.NodeID)
		if err != nil {
			st.Logf("%s: niet gevonden (%v)", n.Hostname, err)
			continue
		}
		if row.Node.ProxmoxID == nil || row.Node.PveVmid == nil {
			// Bug 8/12 (punt 6): een overgenomen node zonder koppeling; de
			// gast zelf zoeken (naam of adres) en koppelen.
			ok, why, err := s.PVE.LinkNode(ctx, n.NodeID)
			if err == nil && ok {
				row, err = s.q.GetNode(ctx, n.NodeID)
			}
			if err != nil || !ok || row.Node.ProxmoxID == nil || row.Node.PveVmid == nil {
				if err != nil {
					why = err.Error()
				}
				st.Logf("%s: geen Proxmox-gast gevonden (%s); zet automatisch starten zelf aan", n.Hostname, why)
				continue
			}
			st.Logf("%s: gekoppeld aan %s %d in Proxmox", n.Hostname, "gast", *row.Node.PveVmid)
		}
		host, _, g, err := s.PVE.FindGuest(ctx, *row.Node.ProxmoxID, int(*row.Node.PveVmid))
		if err != nil {
			st.Logf("%s: niet nagekeken (%v)", n.Hostname, err)
			continue
		}
		if g.OnBoot {
			st.Logf("%s: %s %d start al mee met de host", n.Hostname, guestWord(g.Type), g.VMID)
			continue
		}
		res, err := s.PVE.Do(ctx, st, &memState{}, host, protocol.PVERun{Action: protocol.PVESet, Type: g.Type, VMID: g.VMID,
			Set: &protocol.PVESetting{OnBoot: &on}}, "automatisch starten")
		switch {
		case err != nil:
			st.Logf("%s: onboot aanzetten mislukte: %v", n.Hostname, err)
		case res.State != protocol.RunOK:
			st.Logf("%s: onboot aanzetten mislukte: %s", n.Hostname, noderun.Describe(res))
		default:
			st.Logf("%s: %s %d start nu mee met de host (onboot stond uit)", n.Hostname, guestWord(g.Type), g.VMID)
		}
	}
}

func guestWord(typ string) string {
	if typ == "qemu" {
		return "VM"
	}
	return "CT"
}

// current leest de gewenste staat en controleert dat die nog is zoals bij
// de aanvraag.
func (s *Service) current(ctx context.Context, p Plan) (*deploy.Desired, error) {
	d, err := s.dep.Desired(ctx, p.ClusterID)
	if err != nil {
		return nil, fmt.Errorf("de gewenste staat is niet te lezen: %w", err)
	}
	again := "vraag het herstel opnieuw aan vanuit de drift van nu"
	if p.Mode == ModeChange {
		again = "de taak past alleen de revisie toe die goedgekeurd is"
	}
	switch {
	case d.Revision != p.Revision:
		return nil, fmt.Errorf("de specificatie veranderde sinds de aanvraag (revisie %d, nu %d); %s", p.Revision, d.Revision, again)
	case d.Spec.Template.Version != p.Version:
		return nil, fmt.Errorf("de templateversie veranderde sinds de aanvraag (%s, nu %s); %s", p.Version, d.Spec.Template.Version, again)
	case len(d.Membership) > 0:
		return nil, errors.New("het lidmaatschap wijkt nu af van de specificatie: " + strings.Join(d.Membership, "; "))
	}
	return d, nil
}

// remediate herstelt één node: opnieuw kijken, toepassen en wachten tot de
// node en het cluster gezond zijn.
func (s *Service) remediate(ctx context.Context, j *jobs.Job, st *jobs.Step, p Plan, n *PlanNode) error {
	flush := func() { _ = st.Flush(ctx) }
	d, err := s.current(ctx, p)
	if err != nil {
		return err
	}
	rows, err := s.q.ListDriftNodes(ctx, store.ListDriftNodesParams{NodeID: &n.NodeID})
	if err != nil {
		return err
	}
	if len(rows) == 0 || rows[0].ClusterID == nil || *rows[0].ClusterID != p.ClusterID || !d.Has(n.NodeID) {
		return fmt.Errorf("%s hoort niet meer bij dit cluster", n.Hostname)
	}
	if err := nodeUsable(rows[0], p.Mode); err != nil {
		return err
	}
	var ns nodeState
	st.State(&ns)

	ids := ns.Steps
	if ns.AppliedAt == nil {
		ids = make([]string, 0, len(n.Steps))
		for _, ps := range n.Steps {
			ids = append(ids, ps.Step)
		}
		ignored, err := s.drift.IgnoredSteps(ctx, p.ClusterID, n.NodeID, ids)
		if err != nil {
			return err
		}
		for _, id := range ignored {
			st.Logf("%s wordt nu genegeerd en blijft zoals het is", id)
		}
		ids = slices.DeleteFunc(ids, func(id string) bool { return slices.Contains(ignored, id) })
		if len(ids) == 0 {
			st.Logf("niets meer te herstellen op %s", n.Hostname)
			return nil
		}
	}
	rendered, err := d.Render(n.NodeID)
	if err != nil {
		return fmt.Errorf("de stappen van %s zijn niet te renderen: %w", n.Hostname, err)
	}
	ids = withVerifies(rendered, ids)
	steps := deploy.PhaseSteps(Select(rendered, ids), false)

	if ns.AppliedAt == nil {
		st.Logf("%s opnieuw bekijken", n.Hostname)
		flush()
		findings, err := s.drift.InspectSteps(ctx, n.NodeID, steps)
		if err != nil {
			return fmt.Errorf("%s bekijken: %w; er is niets toegepast", n.Hostname, err)
		}
		if changed := Changed(n.Steps, ids, findings); len(changed) > 0 {
			titles := make([]string, 0, len(changed))
			for _, ps := range n.Steps {
				if slices.Contains(changed, ps.Step) {
					titles = append(titles, lowerFirst(ps.Title))
				}
			}
			return fmt.Errorf("op %s veranderde %s sinds je het herstel aanvroeg; er is niets toegepast. Controleer opnieuw en kies wat je wilt herstellen",
				n.Hostname, strings.Join(titles, " en "))
		}
		st.Logf("de afwijkingen zijn nog zoals bij de aanvraag")
	} else {
		st.Logf("hervat na een onderbreking; het herstel was al begonnen, dus %s opnieuw toepassen", n.Hostname)
	}

	var kn *kubeNode
	prepare := func() (err error) {
		kn, err = s.kubePrepare(ctx, st, p, n, d, steps)
		return err
	}
	if err := s.apply(ctx, j, st, p, n, &ns, ids, steps, prepare); err != nil {
		return kn.stays(err)
	}
	if err := s.settle(ctx, st, p, n, d, rendered, "het herstel van "+n.Hostname, n.Hostname+" is hersteld"); err != nil {
		return kn.stays(err)
	}
	return s.kubeFinish(ctx, st, p, kn)
}

// apply past de stappen toe op een node die een eventueel VIP kan
// afstaan. De stappen liggen vast voor het eerste commando de deur uitgaat.
// prepare loopt daarvoor, zoals het leegmaken van een node in Kubernetes;
// nil is niets.
func (s *Service) apply(ctx context.Context, j *jobs.Job, st *jobs.Step, p Plan, n *PlanNode, ns *nodeState, ids []string, steps []templates.Step,
	prepare func() error) error {
	if ns.AppliedAt == nil {
		if err := s.vipLoss(ctx, st, p, n, steps); err != nil {
			return err
		}
		if err := s.loadGate(ctx, j, st, n); err != nil {
			return err
		}
	}
	if err := s.takeover(ctx, p, n, st); err != nil {
		return err
	}
	if prepare != nil {
		if err := prepare(); err != nil {
			return err
		}
	}
	if ns.AppliedAt == nil {
		now := time.Now()
		ns.AppliedAt, ns.Steps = &now, ids
		if err := st.SetState(ctx, *ns); err != nil {
			return err
		}
	}
	_, err := deploy.ApplySteps(ctx, s.bus, deploy.ApplyOptions{
		NodeID: n.NodeID, Hostname: n.Hostname, CommandID: j.ID.String() + "-" + n.NodeID.String(), Retry: s.Retry,
		Logf: st.Logf, Flush: func() { _ = st.Flush(ctx) },
		Pending: ns.Pending, SavePending: func(list []protocol.ServiceStep) error {
			ns.Pending = list
			return st.SetState(ctx, *ns)
		},
	}, steps)
	return err
}

// settle wacht na het toepassen tot de node gezond is, elk VIP één houder
// heeft en de controles van de template slagen. after zegt waarna, zoals
// "het herstel van web-02".
func (s *Service) settle(ctx context.Context, st *jobs.Step, p Plan, n *PlanNode, d *deploy.Desired, rendered []templates.Step, after, done string) error {
	flush := func() { _ = st.Flush(ctx) }
	since := time.Now()
	progress := func(msg string) {
		st.Logf("%s", msg)
		flush()
	}
	services := activeServices(rendered)
	st.Logf("wachten tot %s gezond is (%s active)", n.Hostname, strings.Join(services, ", "))
	flush()
	rctx, cancel := context.WithTimeoutCause(ctx, s.ReadyTimeout, fmt.Errorf("%s gaf in %s geen twee gezonde heartbeats", n.Hostname, s.ReadyTimeout))
	err := s.Gate.NodeReady(rctx, n.NodeID, since, services, progress)
	cancel()
	if err != nil {
		return fmt.Errorf("%s komt niet gezond terug: %w; de taak stopt hier", n.Hostname, err)
	}
	vips, err := s.vips(ctx, p.ClusterID)
	if err != nil {
		return err
	}
	if len(vips) > 0 {
		// Ook een nieuwe node die nog niet meetelt, mag geen tweede houder
		// zijn.
		sctx, cancel := context.WithTimeoutCause(ctx, s.SettleTimeout, fmt.Errorf("de VIP's hadden na %s nog geen vaste houder", s.SettleTimeout))
		_, err := s.Gate.Settled(sctx, p.ClusterID, vips, since, nil, progress, p.newIDs()...)
		cancel()
		if err != nil {
			return fmt.Errorf("na %s: %w; de taak stopt hier", after, err)
		}
	}
	c, err := d.Context()
	if err != nil {
		return err
	}
	// Een nieuwe node die nog niet aan de beurt was, draait de software van
	// de template nog niet; de controles wachten niet op hem.
	waiting := map[string]bool{}
	for _, nn := range p.NewNodes {
		if nn.NodeID == n.NodeID {
			continue
		}
		if row, err := s.q.GetNode(ctx, nn.NodeID); err == nil && row.Node.Lifecycle == store.NodeLifecycleProvisioning {
			waiting[nn.Hostname] = true
		}
	}
	c.Nodes = slices.DeleteFunc(c.Nodes, func(x templates.NodeInfo) bool { return waiting[x.Hostname] })
	if err := s.dep.Check(ctx, p.ClusterID, d.Template, c, s.CheckTimeout, st.Logf, flush); err != nil {
		return fmt.Errorf("controle na %s: %w; de taak stopt hier", after, err)
	}
	st.Logf("%s", done)
	return nil
}

// change past op één node de stappen van een nieuwe revisie toe en wacht
// tot de node en het cluster gezond zijn. Met All zijn dat alle stappen,
// behalve wat nu genegeerd wordt.
func (s *Service) change(ctx context.Context, j *jobs.Job, st *jobs.Step, p Plan, n *PlanNode) error {
	d, err := s.current(ctx, p)
	if err != nil {
		return err
	}
	rows, err := s.q.ListDriftNodes(ctx, store.ListDriftNodesParams{NodeID: &n.NodeID})
	if err != nil {
		return err
	}
	if len(rows) == 0 || rows[0].ClusterID == nil || *rows[0].ClusterID != p.ClusterID || !d.Has(n.NodeID) {
		return fmt.Errorf("%s hoort niet meer bij dit cluster", n.Hostname)
	}
	if err := nodeUsable(rows[0], p.Mode); err != nil {
		return err
	}
	rendered, err := d.Render(n.NodeID)
	if err != nil {
		return fmt.Errorf("de stappen van %s zijn niet te renderen: %w", n.Hostname, err)
	}
	var ns nodeState
	st.State(&ns)
	ids := ns.Steps
	switch {
	case ns.AppliedAt != nil:
		st.Logf("hervat na een onderbreking; het toepassen was al begonnen, dus %s opnieuw toepassen", n.Hostname)
	case p.All:
		ids = nil
		for _, ts := range rendered {
			ids = append(ids, drift.StepIDs(ts)...)
		}
		ignored, err := s.drift.IgnoredSteps(ctx, p.ClusterID, n.NodeID, ids)
		if err != nil {
			return err
		}
		for _, id := range ignored {
			st.Logf("%s wordt genegeerd en blijft zoals het is", id)
		}
		ids = slices.DeleteFunc(ids, func(id string) bool { return slices.Contains(ignored, id) })
	default:
		ids = make([]string, 0, len(n.Steps))
		for _, ps := range n.Steps {
			ids = append(ids, ps.Step)
		}
		ids = s.withNodeDrift(ctx, st, p, n, rendered, ids)
		ids = withFollowingCommands(rendered, ids)
	}
	ids = withVerifies(rendered, ids)
	steps := deploy.PhaseSteps(Select(rendered, ids), false)
	if len(steps) == 0 {
		st.Logf("niets toe te passen op %s", n.Hostname)
		return nil
	}
	titles := make([]string, 0, len(steps))
	for _, ts := range steps {
		titles = append(titles, lowerFirst(title(ts, drift.StepIDs(ts)[0])))
	}
	if !p.All {
		st.Logf("revisie %d toepassen: %s", p.Revision, strings.Join(titles, ", "))
	} else {
		st.Logf("revisie %d toepassen: alle %d stappen", p.Revision, len(steps))
	}
	var kn *kubeNode
	prepare := func() (err error) {
		kn, err = s.kubePrepare(ctx, st, p, n, d, steps)
		return err
	}
	if err := s.apply(ctx, j, st, p, n, &ns, ids, steps, prepare); err != nil {
		return kn.stays(err)
	}
	if err := s.settle(ctx, st, p, n, d, rendered, "het toepassen op "+n.Hostname, n.Hostname+" is bijgewerkt"); err != nil {
		return kn.stays(err)
	}
	return s.kubeFinish(ctx, st, p, kn)
}

// withNodeDrift bekijkt vlak voor het toepassen elke stap van de template op
// de node en neemt de bestanden die er anders staan dan de template mee, ook
// als de revisie ze niet verandert: een wijziging die alleen in de template
// zit (een nieuwere ClusterForge met een ander script) komt zo mee, zonder
// apart Drift herstellen. Een genegeerde stap blijft ongemoeid. Lukt het
// kijken niet, dan blijft het bij de stappen uit het plan.
func (s *Service) withNodeDrift(ctx context.Context, st *jobs.Step, p Plan, n *PlanNode, rendered []templates.Step, ids []string) []string {
	findings, err := s.drift.InspectSteps(ctx, n.NodeID, rendered)
	if err != nil {
		st.Logf("%s niet kunnen nakijken op drift (%v); alleen de stappen uit het plan", n.Hostname, err)
		return ids
	}
	var extra []string
	for _, f := range findings {
		// Alleen bestanden uit de template (scripts, units, configuratie);
		// pakketten, diensten en commando's blijven voor Drift herstellen.
		if strings.HasPrefix(f.Step, "file:") && !slices.Contains(ids, f.Step) && !slices.Contains(extra, f.Step) {
			extra = append(extra, f.Step)
		}
	}
	if len(extra) == 0 {
		return ids
	}
	ignored, err := s.drift.IgnoredSteps(ctx, p.ClusterID, n.NodeID, extra)
	if err != nil {
		st.Logf("de negeerregels van %s niet kunnen lezen (%v); alleen de stappen uit het plan", n.Hostname, err)
		return ids
	}
	extra = slices.DeleteFunc(extra, func(id string) bool { return slices.Contains(ignored, id) })
	if len(extra) > 0 {
		st.Logf("ook meegenomen, want het staat op %s anders dan de template: %s", n.Hostname, strings.Join(extra, ", "))
	}
	return append(ids, extra...)
}

// join past alle stappen van de template toe op een nieuwe node, wacht tot
// hij en het cluster gezond zijn, ook zonder tweede houder van een VIP, en
// neemt hem dan in gebruik.
func (s *Service) join(ctx context.Context, j *jobs.Job, st *jobs.Step, p Plan, n deploy.NewNode) error {
	d, err := s.current(ctx, p)
	if err != nil {
		return err
	}
	rows, err := s.q.ListDriftNodes(ctx, store.ListDriftNodesParams{NodeID: &n.NodeID})
	if err != nil {
		return err
	}
	if len(rows) == 0 || rows[0].ClusterID == nil || *rows[0].ClusterID != p.ClusterID || !d.Has(n.NodeID) {
		return fmt.Errorf("%s hoort niet meer bij dit cluster", n.Hostname)
	}
	switch row := rows[0]; {
	case !row.HasAgent || row.AgentProtocol < int32(protocol.ApplySince):
		return fmt.Errorf("de agent op %s is te oud voor deploystappen; bouw de golden image opnieuw", n.Hostname)
	case row.HeartbeatAt == nil || time.Since(*row.HeartbeatAt) > status.HeartbeatDown:
		return fmt.Errorf("de agent op %s is niet verbonden", n.Hostname)
	}
	rendered, err := d.Render(n.NodeID)
	if err != nil {
		return fmt.Errorf("de stappen van %s zijn niet te renderen: %w", n.Hostname, err)
	}
	var ns nodeState
	st.State(&ns)
	ids := ns.Steps
	if ns.AppliedAt == nil {
		ids = nil
		for _, ts := range rendered {
			ids = append(ids, drift.StepIDs(ts)...)
		}
		st.Logf("revisie %d toepassen op de nieuwe node: alle %d stappen", p.Revision, len(rendered))
	} else {
		st.Logf("hervat na een onderbreking; het toepassen was al begonnen, dus %s opnieuw toepassen", n.Hostname)
	}
	pn := &PlanNode{NodeID: n.NodeID, Hostname: n.Hostname}
	if err := s.apply(ctx, j, st, p, pn, &ns, ids, deploy.PhaseSteps(Select(rendered, ids), false), nil); err != nil {
		return err
	}
	if err := s.settle(ctx, st, p, pn, d, rendered, "het toepassen op "+n.Hostname, n.Hostname+" is gezond"); err != nil {
		return err
	}
	return s.activate(ctx, j, st, p, n)
}

// activate neemt een nieuwe node in gebruik: vanaf nu telt hij mee voor de
// status van het cluster.
func (s *Service) activate(ctx context.Context, j *jobs.Job, st *jobs.Step, p Plan, n deploy.NewNode) error {
	actor := events.System()
	if j.RequestedBy != nil {
		actor = events.User(*j.RequestedBy)
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := q.SetNodeLifecycle(ctx, store.SetNodeLifecycleParams{NodeID: n.NodeID, Lifecycle: store.NodeLifecycleActive})
		if err != nil || row.Previous == store.NodeLifecycleActive {
			return err
		}
		return s.ev.Write(ctx, q, events.Event{
			Actor: actor, SubjectType: "node", SubjectID: n.NodeID.String(), ClusterID: &p.ClusterID, Action: "node.lifecycle_changed",
			Payload: map[string]any{"hostname": n.Hostname, "from": row.Previous, "to": store.NodeLifecycleActive, "job_id": j.ID, "title": j.Title},
		})
	})
	if err != nil {
		return err
	}
	if s.Changed != nil {
		s.Changed()
	}
	st.Logf("%s is actief en telt mee voor de status van %s", n.Hostname, p.Cluster)
	return nil
}

// takeover controleert dat een andere node de VIP's van deze node kan
// overnemen, als hij er nu een heeft.
func (s *Service) takeover(ctx context.Context, p Plan, n *PlanNode, st *jobs.Step) error {
	clusterID := p.ClusterID
	rt, err := s.q.GetNodeRuntime(ctx, n.NodeID)
	if err != nil {
		return err
	}
	vips, err := s.vips(ctx, clusterID)
	if err != nil {
		return err
	}
	var held []string
	for _, v := range vips {
		if slices.Contains(rt.Addresses, v) {
			held = append(held, v)
		}
	}
	if len(held) == 0 {
		return nil
	}
	peers, err := s.q.ListClusterPeers(ctx, store.ListClusterPeersParams{ClusterID: &clusterID, NodeID: n.NodeID})
	if err != nil {
		return err
	}
	others := 0
	for _, peer := range peers {
		state, has := health.ServiceStates(peer.Services)["keepalived"]
		if has && !slices.Contains(p.newIDs(), peer.ID) {
			others++
		}
		if peer.Lifecycle == store.NodeLifecycleActive && peer.HeartbeatAt != nil && time.Since(*peer.HeartbeatAt) <= s.Fresh && state == "active" {
			st.Logf("%s heeft %s; %s kan het overnemen", n.Hostname, strings.Join(held, ", "), peer.Hostname)
			return nil
		}
	}
	// Eén node met keepalived die er nodes bij krijgt, zoals een
	// Kubernetes-cluster dat van één naar drie servers gaat: zonder deze
	// stap kunnen de nieuwe nodes het VIP nooit delen.
	if others == 0 && len(p.NewNodes) > 0 {
		st.Logf("%s is de enige node met keepalived en er komen nodes bij; %s blijft op %s en valt hoogstens even weg als keepalived herlaadt",
			n.Hostname, strings.Join(held, ", "), n.Hostname)
		return nil
	}
	// Een Kubernetes-cluster met één server heeft geen tweede houder; dat
	// koos de beheerder bij het aantal servers.
	if others == 0 && p.Kubernetes {
		st.Logf("%s is de enige server; %s kan nergens heen en valt even weg als k3s of keepalived herstart", n.Hostname, strings.Join(held, ", "))
		return nil
	}
	return fmt.Errorf("%s heeft %s en geen andere node kan het nu overnemen: er is geen actieve, online node waarop keepalived draait. Er is niets toegepast",
		n.Hostname, strings.Join(held, ", "))
}

func (s *Service) vips(ctx context.Context, clusterID uuid.UUID) ([]string, error) {
	rows, err := s.q.ListVIPsByCluster(ctx, clusterID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Vip.Address.String())
	}
	return out, nil
}

// Select kiest uit de stappen van een node de stappen met deze ids
// (Finding.Step), in hun volgorde. Een pakketstap houdt alleen de gekozen
// pakketten.
func Select(steps []templates.Step, ids []string) []templates.Step {
	var out []templates.Step
	for _, ts := range steps {
		if ts.Package != nil {
			var names []string
			for _, name := range ts.Package.Names {
				if slices.Contains(ids, "package:"+name) {
					names = append(names, name)
				}
			}
			if len(names) > 0 {
				pkg := *ts.Package
				pkg.Names = names
				ts.Step = protocol.Step{Package: &pkg}
				ts.Title = "Pakket " + strings.Join(names, ", ")
				out = append(out, ts)
			}
			continue
		}
		if slices.ContainsFunc(drift.StepIDs(ts), func(id string) bool { return slices.Contains(ids, id) }) {
			out = append(out, ts)
		}
	}
	return out
}

// withFollowingCommands zet bij een gewijzigd bestand ook elk commando dat
// er in de template na komt bij de stappen. Bug 8/12: een nieuwe
// platform_ref veranderde alleen camera-ctl.sh; de commando's src en up
// erna stonden niet in het plan (hun --check slaagde nog met het oude
// script) en de opnemer bleef op de oude versie. Hetzelfde met
// platform-camera.env en camera-koppel. Elk commando heeft een unless of
// creates, dus een commando dat al klopt, doet niets.
func withFollowingCommands(rendered []templates.Step, ids []string) []string {
	seenFile := false
	for _, ts := range rendered {
		sids := drift.StepIDs(ts)
		selected := slices.ContainsFunc(sids, func(id string) bool { return slices.Contains(ids, id) })
		switch {
		case ts.File != nil && selected:
			seenFile = true
		case ts.Command != nil && seenFile && !selected:
			ids = append(ids, sids...)
		}
	}
	return ids
}

// withVerifies zet de stappen met verifies erbij zodra er iets toegepast
// wordt: een node waarvan een eerdere poging het bestand al schreef maar de
// service niet herstartte, heeft geen gewijzigd bestand meer en valt alleen
// zo nog op.
func withVerifies(rendered []templates.Step, ids []string) []string {
	if len(ids) == 0 {
		return ids
	}
	for _, ts := range rendered {
		if len(ts.Verifies) == 0 {
			continue
		}
		for _, id := range drift.StepIDs(ts) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// Changed geeft de stappen waarvan de afwijkingen nu andere
// vingerafdrukken hebben dan in het plan, ook als een afwijking verdween.
func Changed(planned []PlanStep, ids []string, findings []drift.Finding) []string {
	now := map[string][]string{}
	for _, f := range findings {
		now[f.Step] = append(now[f.Step], f.Fingerprint)
	}
	var out []string
	for _, ps := range planned {
		if slices.Contains(ids, ps.Step) && !sameSet(ps.Fingerprints, now[ps.Step]) {
			out = append(out, ps.Step)
		}
	}
	return out
}

// activeServices zijn de services die na het toepassen active moeten zijn.
func activeServices(steps []templates.Step) []string {
	var out []string
	for _, ts := range steps {
		if svc := ts.Service; svc != nil && (svc.State == "started" || svc.State == "restarted" || svc.State == "reloaded") &&
			!slices.Contains(out, svc.Name) {
			out = append(out, svc.Name)
		}
	}
	return out
}

func lowerFirst(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[n:]
}

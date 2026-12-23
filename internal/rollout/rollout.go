// Package rollout past een wijziging die meer dan één node raakt toe met
// één taak, cluster.apply: node voor node, met de VIP-eigenaar als laatste,
// en na elke node de gezondheidspoort. De taak stopt zodra iets niet gezond
// is, zodat de nodes daarna ongemoeid blijven. Er zijn twee modi: drift
// herstellen, en een nieuwe revisie van de gewenste staat toepassen, zoals
// een goedgekeurde wijziging uit Git.
package rollout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/drift"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/health"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/kube"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/internal/status"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Kind is de soort taak.
const Kind = "cluster.apply"

// ModeRemediate: alleen de gekozen afwijkende stappen opnieuw toepassen.
const ModeRemediate = "remediate"

// ModeChange: een nieuwe revisie toepassen. Per node de stappen die
// veranderen, of met All alle stappen behalve wat genegeerd wordt. Na een
// geslaagde taak is de revisie toegepast.
const ModeChange = "change"

// FieldError is een fout in één veld van de invoer.
type FieldError struct{ Field, Message string }

func (e *FieldError) Error() string { return e.Message }

// ConflictError betekent dat het nu niet kan, met een stabiele code.
type ConflictError struct{ Code, Msg string }

func (e *ConflictError) Error() string { return e.Msg }

var ErrNotFound = errors.New("niet gevonden")

type Service struct {
	pool  *pgxpool.Pool
	q     *store.Queries
	ev    *events.Writer
	log   *slog.Logger
	jobs  *jobs.Runner
	bus   deploy.Commander
	dep   *deploy.Service
	drift *drift.Service

	// Gate wacht op verse heartbeats.
	Gate *health.Gate
	// ReadyTimeout is hoe lang een node na het toepassen mag doen over twee
	// gezonde heartbeats; SettleTimeout hoe lang daarna elk VIP over één
	// houder mag doen.
	ReadyTimeout, SettleTimeout time.Duration
	// CheckTimeout is de langste wachttijd per controle van de template na
	// een node; 0 is wat de template zegt.
	CheckTimeout time.Duration
	// Fresh is hoe oud de heartbeat van een node mag zijn die een VIP kan
	// overnemen.
	Fresh time.Duration
	// Retry is de pauze voor een nieuwe poging om de agent te bereiken.
	Retry time.Duration
	// Changed wordt aangeroepen na een taak, zodat de status meteen opnieuw
	// berekend wordt. Mag nil zijn.
	Changed func()
	// Kube maakt bij een Kubernetes-cluster een node leeg voor hij een
	// nieuwe k3s krijgt, en geeft hem daarna weer pods. Zonder Kube gebeurt
	// dat niet.
	Kube *kube.Service
	// KubeReadyTimeout is hoe lang de taak na het toepassen wacht tot de
	// node Ready is met de nieuwe k3s.
	KubeReadyTimeout time.Duration
	// PVE zet bij een template met autostart onboot aan op de Proxmox-gast
	// van elke node. Zonder PVE gebeurt dat niet.
	PVE *pvehost.Service
	// Snaps neemt vóór Toepassen op een bestaande node een snapshot van zijn
	// gast (backlog 270). Zonder Snaps gebeurt dat niet.
	Snaps Snapshotter
	// Dumps maakt bij Dump vooraf de dumps van de databases van het
	// cluster (components.DumpBeforeUpdate). Zonder Dumps gebeurt dat niet.
	Dumps Dumper
	// LoadWait is hoe lang de taak wacht tot de load van een node zakt
	// (preflight.go); 0 is LoadWait.
	LoadWait time.Duration
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, runner *jobs.Runner, bus deploy.Commander,
	dep *deploy.Service, drf *drift.Service) *Service {
	s := &Service{
		pool: pool, q: store.New(pool), ev: ev, log: log, jobs: runner, bus: bus, dep: dep, drift: drf,
		Gate: health.NewGate(pool), ReadyTimeout: 2 * time.Minute, SettleTimeout: time.Minute,
		Fresh: status.HeartbeatLate, Retry: 5 * time.Second, KubeReadyTimeout: 5 * time.Minute,
	}
	// Een herstel kan niet opnieuw: dat is een nieuw herstel vanuit wat nu
	// op de nodes staat. Een wijziging (Toepassen) wel: de nodes die al
	// lukten, slaat de taak over (bug 7/12: homepage half bijgewerkt, alleen
	// homepage2 op b6eec42).
	runner.RetryableIf(Kind, RetryCheck)
	runner.Register(Kind, s.run)
	runner.OnFinished(Kind, s.finished)
	return s
}

// finished zet na een geslaagde wijziging de toegepaste revisie en
// controleert het cluster meteen opnieuw, zodat verdwenen drift het event
// drift.resolved met deze taak krijgt.
func (s *Service) finished(ctx context.Context, j store.Job) {
	var p Plan
	if j.ClusterID != nil && j.Status == store.JobStatusSucceeded && json.Unmarshal(j.Params, &p) == nil && p.Mode == ModeChange {
		if err := s.q.SetAppliedRevision(ctx, store.SetAppliedRevisionParams{ID: *j.ClusterID, Revision: int32(p.Revision)}); err != nil {
			s.log.Warn("saving the applied revision failed", "job", j.ID, "err", err)
		}
	}
	if j.ClusterID != nil {
		if err := s.drift.CheckAfterJob(ctx, *j.ClusterID, j.ID); err != nil {
			s.log.Warn("drift check after recovery failed", "job", j.ID, "err", err)
		}
	}
	if s.Changed != nil {
		s.Changed()
	}
}

// ErrRemediateRetry: een herstel gaat niet opnieuw vanaf de mislukte stap.
var ErrRemediateRetry = errors.New("een herstel kan niet opnieuw vanaf de mislukte stap; vraag een nieuw herstel aan vanuit de drift van nu")

// RetryCheck zegt of een cluster.apply opnieuw kan vanaf de mislukte stap:
// alleen een wijziging (Toepassen), geen herstel.
func RetryCheck(j store.Job) error {
	var p Plan
	if err := json.Unmarshal(j.Params, &p); err != nil || p.Mode != ModeChange {
		return ErrRemediateRetry
	}
	return nil
}

// Choice is wat een beheerder op één node koos om te herstellen.
type Choice struct {
	NodeID uuid.UUID
	Steps  []StepChoice
}

// StepChoice is één afwijkende stap, zoals file:/etc/keepalived/keepalived.conf,
// met de vingerafdrukken van de afwijkingen die de beheerder zag.
type StepChoice struct {
	Step         string
	Fingerprints []string
}

// Plan is wat de taak gaat doen, in haar volgorde. Het venster toont het en
// de taak krijgt het als parameters.
type Plan struct {
	Mode        string     `json:"mode"`
	ClusterID   uuid.UUID  `json:"cluster_id"`
	Cluster     string     `json:"cluster"`
	Slug        string     `json:"slug"`
	Environment string     `json:"environment"`
	Template    string     `json:"template"`
	Version     string     `json:"version"`
	Revision    int        `json:"revision"`
	Nodes       []PlanNode `json:"nodes"`
	// Notes zeggen in gewone zinnen wat er hoogstens kan gebeuren.
	Notes []string `json:"notes"`
	// All: bij een wijziging alle stappen toepassen, niet alleen die
	// veranderen, zodat de nodes ook bijkomen na een eerdere toepassing
	// die mislukte.
	All bool `json:"all,omitempty"`
	// ChangeID en Commit wijzen naar de wijziging uit Git.
	ChangeID *uuid.UUID `json:"change_id,omitempty"`
	Commit   string     `json:"commit,omitempty"`
	// NewNodes komen bij omhoog schalen bij het cluster. De taak maakt eerst
	// hun VM's en meldt hun agents aan met ServerURL; na de bestaande nodes
	// past ze de template op elke nieuwe node toe en neemt ze hem in
	// gebruik.
	NewNodes  []deploy.NewNode `json:"new_nodes,omitempty"`
	ServerURL string           `json:"server_url,omitempty"`
	// Kubernetes: de servers gaan voor de workers, en een node die een
	// nieuwe k3s krijgt, wordt eerst leeggemaakt.
	Kubernetes bool `json:"kubernetes,omitempty"`
	// PreSnapshot is het vinkje "Snapshot vooraf" bij Bijwerken (plugin
	// veiligheidskopie); nil volgt clusters.apply_snapshot.
	PreSnapshot *bool `json:"pre_snapshot,omitempty"`
	// PreDump is het vinkje "Dump vooraf": eerst een dump van elke
	// database van het cluster; mislukt die, dan begint de update niet.
	PreDump bool `json:"pre_dump,omitempty"`
	// Skipped zijn nodes die uit stonden en bewust overgeslagen worden.
	Skipped []string `json:"skipped,omitempty"`
}

// newIDs zijn de ids van de nieuwe nodes.
func (p Plan) newIDs() []uuid.UUID {
	out := make([]uuid.UUID, 0, len(p.NewNodes))
	for _, n := range p.NewNodes {
		out = append(out, n.NodeID)
	}
	return out
}

// NeedsConfirmation: op prod moet de beheerder de slug intikken.
func (p Plan) NeedsConfirmation() bool { return p.Environment == string(store.EnvironmentProd) }

// PlanNode is één node van de taak.
type PlanNode struct {
	NodeID   uuid.UUID `json:"node_id"`
	Hostname string    `json:"hostname"`
	// Role is de rol uit de template, zoals server of worker.
	Role string   `json:"role,omitempty"`
	VIPs []string `json:"vips"`
	// DBPrimary: de primary van een database staat op deze node; hij komt
	// na de gewone nodes, vóór de eigenaar van het VIP van het cluster.
	DBPrimary bool `json:"db_primary,omitempty"`
	// AppVIP: de node heeft een VIP van het cluster dat niet het eigen VIP
	// van een database is; hij komt altijd als allerlaatste (7/12).
	AppVIP bool       `json:"app_vip,omitempty"`
	Steps  []PlanStep `json:"steps"`
	// Ignored zijn genegeerde stappen die blijven zoals ze zijn.
	Ignored []string `json:"ignored"`
	// Services zijn de services die het herstel herlaadt, herstart of
	// stopt.
	Services []string `json:"services"`
	// Start: de node stond uit toen het plan gemaakt werd en de beheerder
	// koos Eerst starten; de taak start zijn Proxmox-gast en wacht op de
	// agent vóór ze toepast.
	Start bool `json:"start,omitempty"`
}

// Wat een wijziging doet met een node waarvan de agent niet verbonden is
// (vaultx2, 19/12: de update weigerde alleen).
const (
	// OfflineRefuse (leeg): het plan kan niet.
	OfflineRefuse = ""
	// OfflineStart: eerst de Proxmox-gast starten en op de agent wachten.
	OfflineStart = "start"
	// OfflineSkip: de node overslaan; als hij terug is, toont Drift wat er
	// ontbreekt en haalt Drift herstellen het in.
	OfflineSkip = "skip"
)

// PlanStep is één stap die opnieuw wordt toegepast.
type PlanStep struct {
	Step         string   `json:"step"`
	Title        string   `json:"title"`
	Action       string   `json:"action"`
	Fingerprints []string `json:"fingerprints"`
}

// minProtocol: herstel inspecteert eerst (state.inspect) en past dan toe.
const minProtocol = max(protocol.InspectSince, protocol.ApplySince)

// PlanRemediation controleert een keuze en zet haar om in een plan: per node
// de gekozen stappen in de volgorde van de template, de nodes zonder VIP
// eerst en de eigenaar als laatste. Er verandert nog niets.
func (s *Service) PlanRemediation(ctx context.Context, clusterID uuid.UUID, choices []Choice) (Plan, error) {
	c, err := s.q.GetCluster(ctx, clusterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Plan{}, ErrNotFound
	}
	if err != nil {
		return Plan{}, err
	}
	notTemplate := &ConflictError{Code: "not_template",
		Msg: "herstellen kan alleen bij een cluster uit een template; van een baseline kent ClusterForge bij bestanden alleen een vingerafdruk"}
	if c.TemplateName == nil {
		return Plan{}, notTemplate
	}
	d, err := s.dep.Desired(ctx, clusterID)
	switch {
	case errors.Is(err, deploy.ErrNoSpec):
		return Plan{}, notTemplate
	case err != nil:
		return Plan{}, &ConflictError{Code: "no_desired_state", Msg: "de gewenste staat is niet te lezen, dus herstellen kan niet: " + err.Error()}
	}
	if len(d.Membership) > 0 {
		return Plan{}, &ConflictError{Code: "membership", Msg: "het lidmaatschap wijkt af van de specificatie (" + strings.Join(d.Membership, "; ") +
			"); een herstel zou de lijst met peers herschrijven en een node buitensluiten"}
	}
	if len(choices) == 0 {
		return Plan{}, &FieldError{Field: "nodes", Message: "kies minstens één afwijking om te herstellen"}
	}
	rep, err := s.drift.Report(ctx, clusterID, nil)
	if err != nil {
		return Plan{}, err
	}
	rows, err := s.q.ListDriftNodes(ctx, store.ListDriftNodesParams{ClusterID: &clusterID})
	if err != nil {
		return Plan{}, err
	}
	owned, appVIP, err := s.ownedVIPs(ctx, clusterID)
	if err != nil {
		return Plan{}, err
	}
	primaries, err := s.dbPrimaries(ctx, clusterID)
	if err != nil {
		return Plan{}, err
	}

	byNode := map[uuid.UUID]PlanNode{}
	for _, ch := range choices {
		if _, dup := byNode[ch.NodeID]; dup {
			return Plan{}, &FieldError{Field: "nodes", Message: "elke node mag maar één keer in de keuze staan"}
		}
		i := slices.IndexFunc(rows, func(r store.ListDriftNodesRow) bool { return r.ID == ch.NodeID })
		if i < 0 || !d.Has(ch.NodeID) {
			return Plan{}, &FieldError{Field: "nodes", Message: "een gekozen node hoort niet bij de gewenste staat van dit cluster"}
		}
		n := rows[i]
		if err := nodeUsable(n, ModeRemediate); err != nil {
			return Plan{}, err
		}
		j := slices.IndexFunc(rep.Nodes, func(r drift.NodeReport) bool { return r.NodeID == n.ID })
		if j < 0 {
			return Plan{}, &ConflictError{Code: "drift_changed", Msg: n.Hostname + " is nog niet gecontroleerd; controleer eerst"}
		}
		nr := rep.Nodes[j]
		if nr.CheckedAt == nil || nr.SpecRevision != d.Revision {
			return Plan{}, &ConflictError{Code: "drift_changed",
				Msg: fmt.Sprintf("de laatste controle van %s hoort niet bij spec-revisie %d; controleer opnieuw", n.Hostname, d.Revision)}
		}
		steps, err := d.Render(n.ID)
		if err != nil {
			return Plan{}, &ConflictError{Code: "no_desired_state", Msg: fmt.Sprintf("de stappen van %s zijn niet te renderen: %v", n.Hostname, err)}
		}
		pn, err := planNode(n.Hostname, steps, nr.Findings, ch.Steps)
		if err != nil {
			return Plan{}, err
		}
		pn.NodeID, pn.VIPs, pn.DBPrimary, pn.AppVIP = n.ID, owned[n.ID], primaries[n.ID], appVIP[n.ID]
		if k := slices.IndexFunc(d.Spec.Nodes, func(sn deploy.SpecNode) bool { return sn.NodeID == n.ID }); k >= 0 {
			pn.Role = d.Spec.Nodes[k].Role
		}
		byNode[n.ID] = pn
	}

	p := Plan{
		Mode: ModeRemediate, ClusterID: c.ID, Cluster: c.Name, Slug: c.Slug, Environment: string(c.Environment),
		Template: d.Spec.Template.Name, Version: d.Spec.Template.Version, Revision: d.Revision, Nodes: []PlanNode{},
		Kubernetes: c.Type == "kubernetes",
	}
	order := make([]uuid.UUID, len(d.Spec.Nodes))
	for i, sn := range d.Spec.Nodes {
		order[i] = sn.NodeID
	}
	p.Nodes = orderPlan(p.Kubernetes, order, byNode)
	p.Notes = append(notes(p), kubeNotes(p, servers(d.Spec.Nodes, func(sn deploy.SpecNode) (string, string) { return sn.Hostname, sn.Role }))...)
	return p, nil
}

// nodeUsable zegt of herstel of een wijziging nu op deze node kan. Herstel
// inspecteert eerst en vraagt dus een nieuwere agent.
func nodeUsable(n store.ListDriftNodesRow, mode string) error {
	what, need := "herstel", minProtocol
	if mode == ModeChange {
		what, need = "een wijziging", protocol.ApplySince
	}
	switch {
	case n.Lifecycle != store.NodeLifecycleActive:
		return &ConflictError{Code: "node_not_active", Msg: n.Hostname + " is niet actief; " + what + " kan alleen op een actieve node"}
	case !n.HasAgent || n.AgentProtocol < int32(need):
		return &ConflictError{Code: "agent_too_old", Msg: fmt.Sprintf("de agent op %s is te oud voor %s; werk hem bij met install.sh --upgrade", n.Hostname, what)}
	case n.HeartbeatAt == nil || time.Since(*n.HeartbeatAt) > status.HeartbeatDown:
		return &ConflictError{Code: "agent_offline", Msg: fmt.Sprintf("de agent op %s is niet verbonden", n.Hostname)}
	}
	return nil
}

// ownedVIPs geeft per node de VIP's die hij volgens de laatste heartbeat
// heeft, en de nodes met een VIP van het cluster dat niet het eigen VIP van
// een database is.
func (s *Service) ownedVIPs(ctx context.Context, clusterID uuid.UUID) (map[uuid.UUID][]string, map[uuid.UUID]bool, error) {
	vips, err := s.q.ListVIPsByCluster(ctx, clusterID)
	if err != nil {
		return nil, nil, err
	}
	dbVIPs, err := s.dbOwnVIPs(ctx, clusterID)
	if err != nil {
		return nil, nil, err
	}
	out, app := map[uuid.UUID][]string{}, map[uuid.UUID]bool{}
	for _, v := range vips {
		if v.Vip.OwnerNodeID != nil {
			addr := v.Vip.Address.String()
			out[*v.Vip.OwnerNodeID] = append(out[*v.Vip.OwnerNodeID], addr)
			if !dbVIPs[addr] {
				app[*v.Vip.OwnerNodeID] = true
			}
		}
	}
	return out, app, nil
}

// dbOwnVIPs zijn de eigen VIP's van de databases van het cluster.
func (s *Service) dbOwnVIPs(ctx context.Context, clusterID uuid.UUID) (map[string]bool, error) {
	out := map[string]bool{}
	if s.pool == nil {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT spec -> 'vip' ->> 'address' FROM cluster_components
		WHERE cluster_id = $1 AND coalesce((spec -> 'vip' ->> 'own')::boolean, false)
		  AND coalesce(spec -> 'vip' ->> 'address', '') <> ''`, clusterID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			return nil, err
		}
		if p, err := netip.ParsePrefix(a); err == nil {
			a = p.Addr().String()
		}
		out[a] = true
	}
	return out, rows.Err()
}

// planNode zet de keuze voor één node om in stappen, in de volgorde van de
// template. findings zijn de afwijkingen van de laatste controle, met de
// negeerregels van nu.
func planNode(hostname string, steps []templates.Step, findings []drift.Finding, chosen []StepChoice) (PlanNode, error) {
	pn := PlanNode{Hostname: hostname, Steps: []PlanStep{}, Ignored: []string{}, Services: []string{}}
	if len(chosen) == 0 {
		return pn, &FieldError{Field: "nodes", Message: "kies op " + hostname + " minstens één afwijking"}
	}
	want := map[string][]string{}
	for _, sc := range chosen {
		if _, dup := want[sc.Step]; dup {
			return pn, &FieldError{Field: "nodes", Message: sc.Step + " staat twee keer in de keuze voor " + hostname}
		}
		var fps []string
		ignored := false
		for _, f := range findings {
			if f.Step != sc.Step {
				continue
			}
			if f.Ignored {
				ignored = true
				continue
			}
			fps = append(fps, f.Fingerprint)
		}
		switch {
		case ignored && len(fps) == 0:
			return pn, &ConflictError{Code: "ignored", Msg: fmt.Sprintf("%s op %s wordt genegeerd; hef de regel op als je het wilt herstellen", sc.Step, hostname)}
		case len(fps) == 0:
			return pn, &ConflictError{Code: "drift_changed", Msg: fmt.Sprintf("%s op %s wijkt niet (meer) af; controleer opnieuw", sc.Step, hostname)}
		case !sameSet(fps, sc.Fingerprints):
			return pn, &ConflictError{Code: "drift_changed", Msg: fmt.Sprintf("%s op %s is veranderd sinds je het bekeek; controleer opnieuw", sc.Step, hostname)}
		}
		want[sc.Step] = fps
	}
	for _, ts := range steps {
		for _, id := range drift.StepIDs(ts) {
			fps, ok := want[id]
			if !ok {
				continue
			}
			pn.Steps = append(pn.Steps, PlanStep{Step: id, Title: title(ts, id), Action: Action(ts, id), Fingerprints: sorted(fps)})
			delete(want, id)
			for _, svc := range touched(ts) {
				if !slices.Contains(pn.Services, svc) {
					pn.Services = append(pn.Services, svc)
				}
			}
		}
	}
	for id := range want {
		return pn, &FieldError{Field: "nodes", Message: id + " is geen stap van de template op " + hostname}
	}
	for _, f := range findings {
		if f.Ignored && !slices.Contains(pn.Ignored, f.Step) {
			pn.Ignored = append(pn.Ignored, f.Step)
		}
	}
	return pn, nil
}

// Order zet de nodes in de volgorde van de taak: eerst die zonder VIP, dan
// de primary van een database en de houders van alleen een database-VIP,
// en de eigenaar van het VIP van het cluster als allerlaatste (7/12: het
// VIP verhuist hoogstens één keer, ook als de primary op een andere node
// staat), elk in de volgorde van de spec.
func Order(spec []uuid.UUID, nodes map[uuid.UUID]PlanNode) []PlanNode {
	out := []PlanNode{}
	rank := func(n PlanNode) int {
		switch {
		case n.AppVIP:
			return 2
		case n.DBPrimary || len(n.VIPs) > 0:
			return 1
		}
		return 0
	}
	for r := range 3 {
		for _, id := range spec {
			if n, ok := nodes[id]; ok && rank(n) == r {
				out = append(out, n)
			}
		}
	}
	return out
}

// orderPlan is Order, en bij Kubernetes eerst de servers en dan de rest:
// een kubelet mag niet nieuwer zijn dan de API-server.
func orderPlan(kubernetes bool, spec []uuid.UUID, nodes map[uuid.UUID]PlanNode) []PlanNode {
	if !kubernetes {
		return Order(spec, nodes)
	}
	servers, rest := map[uuid.UUID]PlanNode{}, map[uuid.UUID]PlanNode{}
	for id, n := range nodes {
		if n.Role == KubeServerRole {
			servers[id] = n
		} else {
			rest[id] = n
		}
	}
	return append(Order(spec, servers), Order(spec, rest)...)
}

func title(ts templates.Step, id string) string {
	if name, ok := strings.CutPrefix(id, "package:"); ok && ts.Package != nil {
		return "Pakket " + name
	}
	if ts.Title != "" {
		return ts.Title
	}
	return id
}

var serviceStates = map[string]string{"started": "starten", "stopped": "stoppen", "restarted": "herstarten", "reloaded": "herladen"}

// Action zegt in gewone woorden wat het opnieuw toepassen van een stap doet,
// met de services die daarna herladen of herstart worden. id kiest bij een
// pakketstap het pakket.
func Action(ts templates.Step, id string) string {
	var out string
	switch {
	case ts.Package != nil:
		name, _ := strings.CutPrefix(id, "package:")
		if ts.Package.State == "absent" {
			out = "pakket " + name + " verwijderen"
		} else {
			out = "pakket " + name + " installeren"
		}
	case ts.File != nil:
		out = "bestand " + ts.File.Path + " overschrijven"
	case ts.Directory != nil:
		out = "map " + ts.Directory.Path + " aanmaken en rechten zetten"
	case ts.Service != nil:
		var parts []string
		if e := ts.Service.Enabled; e != nil {
			parts = append(parts, map[bool]string{true: "enablen", false: "disablen"}[*e])
		}
		if st := serviceStates[ts.Service.State]; st != "" {
			parts = append(parts, st)
		}
		if len(parts) == 0 {
			parts = []string{"controleren"}
		}
		out = "service " + ts.Service.Name + " " + strings.Join(parts, " en ")
	case ts.User != nil:
		out = "gebruiker " + ts.User.Name + " aanmaken"
	case ts.Command != nil && ts.Command.Creates != "":
		out = "het commando opnieuw uitvoeren dat " + ts.Command.Creates + " maakt"
	case ts.Command != nil:
		out = "het commando opnieuw uitvoeren"
	default:
		out = id + " opnieuw toepassen"
	}
	var then []string
	for _, h := range ts.Notify {
		then = append(then, h.Name+" "+serviceStates[h.State])
	}
	if len(then) > 0 {
		out += ", daarna " + strings.Join(then, " en ")
	}
	return out
}

// touched geeft de services die het toepassen van een stap kan herladen,
// herstarten of stoppen.
func touched(ts templates.Step) []string {
	var out []string
	if ts.Service != nil && ts.Service.State != "" && ts.Service.State != "started" {
		out = append(out, ts.Service.Name)
	}
	for _, h := range ts.Notify {
		out = append(out, h.Name)
	}
	return out
}

// notes zeggen wat er hoogstens kan gebeuren.
func notes(p Plan) []string {
	out := []string{"De taak gaat node voor node. Na elke node wacht ze tot die node gezond is, elk VIP één houder heeft en de controles van de template slagen; lukt dat niet, dan stopt ze en blijven de nodes daarna ongemoeid."}
	for _, n := range p.Nodes {
		if len(n.VIPs) == 0 {
			continue
		}
		if slices.Contains(n.Services, "keepalived") {
			out = append(out, fmt.Sprintf("%s heeft nu %s en komt daarom als laatste. Daar wordt keepalived herladen of herstart, dus het VIP kan kort naar een andere node gaan; de taak gaat alleen door als een andere node het kan overnemen.",
				n.Hostname, strings.Join(n.VIPs, ", ")))
		}
	}
	for _, n := range p.Nodes {
		if n.DBPrimary {
			out = append(out, fmt.Sprintf("Op %s schrijft de database (primary); die node komt na de gewone nodes (vóór de eigenaar van het VIP), en pas als zijn load laag is.", n.Hostname))
		}
	}
	if slices.ContainsFunc(p.Nodes, func(n PlanNode) bool {
		return slices.ContainsFunc(n.Steps, func(ps PlanStep) bool { return ps.Step == "file:"+templates.KeepalivedConf })
	}) {
		out = append(out, "Voor een node met een nieuwe keepalived.conf kijkt de taak of daarmee geen VIP verdwijnt (ook het eigen VIP van de database in conf.d); anders past ze er niets toe.")
	}
	if len(p.NewNodes) > 0 {
		hosts := make([]string, len(p.NewNodes))
		for i, n := range p.NewNodes {
			hosts[i] = n.Hostname
		}
		out = append(out, fmt.Sprintf("Eerst maakt de taak de VM van %s en meldt ze de agent aan. Dan komen de bestaande nodes aan de beurt, en pas daarna "+
			"krijgt %s de software van de template, zodat geen node start met een peer die de andere nog niet kennen. Pas als %s gezond is, telt hij mee.",
			strings.Join(hosts, " en "), strings.Join(hosts, " en "), strings.Join(hosts, " en ")))
	}
	var ignored []string
	for _, n := range p.Nodes {
		for _, id := range n.Ignored {
			ignored = append(ignored, id+" op "+n.Hostname)
		}
	}
	if len(ignored) > 0 {
		out = append(out, "Genegeerd en dus niet hersteld: "+strings.Join(ignored, ", ")+".")
	}
	return out
}

func sameSet(a, b []string) bool {
	return slices.Equal(sorted(a), sorted(b))
}

func sorted(xs []string) []string {
	out := slices.Clone(xs)
	slices.Sort(out)
	return slices.Compact(out)
}

// StartRemediation zet het plan in de wachtrij, door het clusterslot, met
// het event drift.remediation_requested in dezelfde transactie.
func (s *Service) StartRemediation(ctx context.Context, actor events.Actor, p Plan) (store.Job, error) {
	var j store.Job
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		var err error
		j, err = s.jobs.EnqueueForClusterTx(ctx, q, jobs.Spec{
			Kind: Kind, Title: "Drift herstellen in " + p.Cluster, Params: p, ClusterID: &p.ClusterID, Actor: actor,
		})
		if err != nil {
			return err
		}
		hosts := make([]string, len(p.Nodes))
		plan := make([]map[string]any, len(p.Nodes))
		steps := 0
		for i, n := range p.Nodes {
			ids := make([]string, len(n.Steps))
			for k, st := range n.Steps {
				ids[k] = st.Step
			}
			hosts[i], steps = n.Hostname, steps+len(ids)
			plan[i] = map[string]any{"hostname": n.Hostname, "steps": ids}
		}
		return s.ev.Write(ctx, q, events.Event{
			Actor: actor, SubjectType: "cluster", SubjectID: p.ClusterID.String(), ClusterID: &p.ClusterID,
			Action: "drift.remediation_requested", Payload: map[string]any{
				"name": p.Cluster, "job_id": j.ID, "environment": p.Environment, "nodes": hosts, "steps": steps, "plan": plan,
			},
		})
	})
	var busy jobs.BusyError
	if errors.As(err, &busy) {
		return store.Job{}, &ConflictError{Code: "busy", Msg: busy.Error()}
	}
	if err != nil {
		return store.Job{}, err
	}
	s.jobs.Kick()
	return j, nil
}

// ChangeNode is een node van een wijziging, met de stappen die veranderen
// en de services die het toepassen herlaadt, herstart of stopt.
type ChangeNode struct {
	NodeID   uuid.UUID
	Hostname string
	// Role is de rol uit de template; bij Kubernetes gaan de servers eerst.
	Role     string
	Steps    []PlanStep
	Services []string
}

// ChangeInput is een revisie van de gewenste staat die de taak toepast.
type ChangeInput struct {
	ClusterID uuid.UUID
	// Revision is de revisie die de taak toepast, met haar template.
	Revision          int
	Template, Version string
	// Nodes staan in de volgorde van de spec. Zonder All blijft een node
	// zonder stappen ongemoeid.
	Nodes    []ChangeNode
	All      bool
	ChangeID *uuid.UUID
	Commit   string
	// New zijn de nodes die erbij komen, met het adres waarmee ze zich
	// aanmelden. Hun id mag nog een plan-id zijn; de aanroeper zet het
	// echte voor EnqueueTx.
	New       []deploy.NewNode
	ServerURL string
	// Offline zegt wat er gebeurt met een node waarvan de agent niet
	// verbonden is: OfflineRefuse, OfflineStart of OfflineSkip.
	Offline string
}

// PlanChange zet een wijziging om in een plan: de nodes zonder VIP eerst,
// de eigenaar als laatste, en nieuwe nodes daarna. Elke bestaande node moet
// nu actief en verbonden zijn, zodat een goedkeuring niet pas in de taak
// strandt. Er verandert nog niets.
func (s *Service) PlanChange(ctx context.Context, in ChangeInput) (Plan, error) {
	c, err := s.q.GetCluster(ctx, in.ClusterID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Plan{}, ErrNotFound
	}
	if err != nil {
		return Plan{}, err
	}
	rows, err := s.q.ListDriftNodes(ctx, store.ListDriftNodesParams{ClusterID: &in.ClusterID})
	if err != nil {
		return Plan{}, err
	}
	owned, appVIP, err := s.ownedVIPs(ctx, in.ClusterID)
	if err != nil {
		return Plan{}, err
	}
	primaries, err := s.dbPrimaries(ctx, in.ClusterID)
	if err != nil {
		return Plan{}, err
	}
	byNode := map[uuid.UUID]PlanNode{}
	order := make([]uuid.UUID, 0, len(in.Nodes))
	var skipped []string
	for _, cn := range in.Nodes {
		if !in.All && len(cn.Steps) == 0 {
			continue
		}
		i := slices.IndexFunc(rows, func(r store.ListDriftNodesRow) bool { return r.ID == cn.NodeID })
		if i < 0 {
			return Plan{}, &ConflictError{Code: "membership", Msg: cn.Hostname + " is geen node van dit cluster meer; de gewenste staat klopt niet met het cluster"}
		}
		start := false
		if err := nodeUsable(rows[i], ModeChange); err != nil {
			var ce *ConflictError
			switch {
			case !errors.As(err, &ce) || ce.Code != "agent_offline" || in.Offline == OfflineRefuse:
				return Plan{}, err
			case in.Offline == OfflineSkip:
				skipped = append(skipped, cn.Hostname)
				continue
			case in.Offline == OfflineStart:
				start = true
			default:
				return Plan{}, &FieldError{Field: "offline", Message: "offline moet leeg, start of skip zijn"}
			}
		}
		pn := PlanNode{Start: start, NodeID: cn.NodeID, Hostname: cn.Hostname, Role: cn.Role, VIPs: owned[cn.NodeID], DBPrimary: primaries[cn.NodeID], AppVIP: appVIP[cn.NodeID],
			Steps: cn.Steps, Ignored: []string{}, Services: cn.Services}
		if pn.VIPs == nil {
			pn.VIPs = []string{}
		}
		if pn.Steps == nil {
			pn.Steps = []PlanStep{}
		}
		if pn.Services == nil {
			pn.Services = []string{}
		}
		byNode[cn.NodeID] = pn
		order = append(order, cn.NodeID)
	}
	if len(order) == 0 && len(in.New) == 0 {
		if len(skipped) > 0 {
			return Plan{}, &ConflictError{Code: "all_offline", Msg: "alle nodes met een wijziging staan uit (" + strings.Join(skipped, ", ") + "); start er minstens één"}
		}
		return Plan{}, &ConflictError{Code: "nothing", Msg: "er is op geen enkele node iets toe te passen"}
	}
	if len(in.New) > 0 && in.ServerURL == "" {
		return Plan{}, &ConflictError{Code: "no_server_url", Msg: "nieuwe nodes hebben het adres van ClusterForge nodig om zich aan te melden"}
	}
	p := Plan{
		Mode: ModeChange, ClusterID: c.ID, Cluster: c.Name, Slug: c.Slug, Environment: string(c.Environment),
		Template: in.Template, Version: in.Version, Revision: in.Revision, All: in.All, ChangeID: in.ChangeID, Commit: in.Commit,
		NewNodes: in.New, ServerURL: in.ServerURL, Kubernetes: c.Type == "kubernetes",
	}
	p.Nodes = orderPlan(p.Kubernetes, order, byNode)
	p.Skipped = skipped
	p.Notes = append(notes(p), kubeNotes(p, servers(in.Nodes, func(cn ChangeNode) (string, string) { return cn.Hostname, cn.Role }))...)
	for _, h := range skipped {
		p.Notes = append(p.Notes, h+" staat uit en wordt overgeslagen. Als hij terug is, toont Drift wat er ontbreekt; Drift herstellen haalt het in.")
	}
	for _, n := range p.Nodes {
		if n.Start {
			p.Notes = append(p.Notes, n.Hostname+" staat uit: de taak start eerst zijn gast in Proxmox en wacht tot de agent verbonden is.")
		}
	}
	if p.All {
		p.Notes = append(p.Notes, "Op elke node worden alle stappen van de template opnieuw toegepast, behalve wat genegeerd wordt; wat al goed staat, blijft zoals het is.")
	}
	return p, nil
}

// EnqueueTx zet een plan in de wachtrij, door het clusterslot, in de
// transactie van de aanvrager. Een bezet slot is een ConflictError busy.
func (s *Service) EnqueueTx(ctx context.Context, q *store.Queries, actor events.Actor, title string, p Plan) (store.Job, error) {
	j, err := s.jobs.EnqueueForClusterTx(ctx, q, jobs.Spec{Kind: Kind, Title: title, Params: p, ClusterID: &p.ClusterID, Actor: actor})
	var busy jobs.BusyError
	if errors.As(err, &busy) {
		return store.Job{}, &ConflictError{Code: "busy", Msg: busy.Error()}
	}
	return j, err
}

// Kick laat de taken meteen starten, na de commit van EnqueueTx.
func (s *Service) Kick() { s.jobs.Kick() }

// Touched geeft de services die het toepassen van een stap kan herladen,
// herstarten of stoppen.
func Touched(ts templates.Step) []string { return touched(ts) }

// OnFinished laat fn weten dat een cluster.apply klaar is, na de eigen
// afronding van deze service.
func (s *Service) OnFinished(fn jobs.FinishedFunc) { s.jobs.OnFinished(Kind, fn) }

// Package deploy rolt een nieuw cluster uit een template uit: VM's klonen
// uit een golden image in Proxmox, de agent erin aanmelden, de stappen van
// de template op elke node uitvoeren en controleren of het cluster werkt.
package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/agents"
	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/inventory"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Kind is het soort taak van een uitrol.
const Kind = "cluster.deploy"

// ValidationError is een fout in de aanvraag. Field wijst het veld aan,
// zoals "params.vip" of "target.first_ip".
type ValidationError struct {
	Field string
	Msg   string
}

func (e ValidationError) Error() string { return e.Msg }

func invalid(field, format string, a ...any) error {
	return ValidationError{Field: field, Msg: fmt.Sprintf(format, a...)}
}

// Commander stuurt commando's naar agents.
type Commander interface {
	Command(ctx context.Context, nodeID uuid.UUID, cmd protocol.Command) (protocol.Result, error)
	Disconnect(nkeyPublic string)
}

type Service struct {
	// Diag haalt na mislukte controles van een uitrol de laatste
	// foutregels van de diensten op de nodes op (diagnose.go). Zonder Diag
	// gebeurt dat niet.
	Diag *noderun.Runner
	// PinFor gives the key pin for an agent address on ClusterForge's own
	// HTTPS listener (empty otherwise). Nil means no pins.
	PinFor func(server string) string

	pool   *pgxpool.Pool
	q      *store.Queries
	ev     *events.Writer
	log    *slog.Logger
	jobs   *jobs.Runner
	box    *secrets.Box
	pve    *proxmox.Service
	bus    Commander
	inv    *inventory.Service
	agents *agents.Service

	// Poll is hoe vaak een uitrol naar de toestand van VM's en agents kijkt.
	Poll time.Duration
	// GuestAgentTimeout is hoe lang een nieuwe VM mag doen over het starten
	// van de QEMU guest agent; EnrollTimeout hoe lang de agent daarna over
	// het aanmelden.
	GuestAgentTimeout time.Duration
	EnrollTimeout     time.Duration
	// HTTPGet doet de HTTP-controle; tests vervangen hem.
	HTTPGet func(ctx context.Context, url string) (int, error)
	// UDPProbe doet de udp-controle; tests vervangen hem.
	UDPProbe func(ctx context.Context, addr string, probe []byte) error
	// Changed wordt aangeroepen als nodes van lifecycle veranderen. Mag nil zijn.
	Changed func()
	// Templates zijn de templates die de server kent; tests zetten er andere.
	Templates *templates.Registry
	// Hosts zijn de agents op de Proxmox-hosts (fase 17); nodig voor een
	// uitrol met nieuwe CT's (Target.Create "ct").
	Hosts HostAgents
	// Kube vraagt voor de controle kube_ready de nodes op in Kubernetes.
	// Zonder Kube faalt die controle.
	Kube KubeNodes

	// databaseBeforeCheck zet de database die de template meebrengt
	// (Template.Database) vóór de controle; zie OnDatabaseBeforeCheck.
	databaseBeforeCheck DatabaseStep
}

// DatabaseStep zet tijdens een uitrol (job j) de database van de template
// klaar: toevoegen, wachten tot ze draait en de gebruikers maken. logf en
// flush schrijven in de stap van de uitrol.
type DatabaseStep func(ctx context.Context, j store.Job, logf func(string, ...any), flush func()) error

// OnDatabaseBeforeCheck laat fn de database van de template klaarzetten
// vóór de stap "Controleren of het cluster werkt" (bug 14/12): keepalived
// zet het VIP van zo'n app pas als de database antwoordt, dus de controle
// kon nooit slagen als de database pas na de uitrol kwam.
func (s *Service) OnDatabaseBeforeCheck(fn DatabaseStep) { s.databaseBeforeCheck = fn }

// KubeNodes geeft de namen uit want die geen Ready node zijn in de
// Kubernetes-API van een cluster.
type KubeNodes interface {
	NotReady(ctx context.Context, clusterID uuid.UUID, want []string) ([]string, error)
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, runner *jobs.Runner, box *secrets.Box,
	pve *proxmox.Service, bus Commander) *Service {
	s := &Service{
		pool: pool, q: store.New(pool), ev: ev, log: log, jobs: runner, box: box, pve: pve, bus: bus,
		inv: inventory.NewService(pool, ev), agents: agents.NewService(pool, ev, bus),
		Poll: 3 * time.Second, GuestAgentTimeout: 10 * time.Minute, EnrollTimeout: 5 * time.Minute,
		HTTPGet: httpGet, UDPProbe: udpProbe, Templates: templates.BuiltinRegistry(),
	}
	runner.Register(Kind, s.run)
	runner.Retryable(Kind)
	runner.Register(CleanupKind, s.cleanup)
	runner.Retryable(CleanupKind)
	return s
}

func httpGet(ctx context.Context, u string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	// Rechtstreeks naar het VIP, niet via een proxy uit de omgeving.
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}}
	resp, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

// udpProbe stuurt probe naar addr en wacht op een antwoord. De socket is
// verbonden: een antwoord van een ander adres (het IP van de node in plaats
// van het VIP) komt niet binnen en telt dus als geen antwoord.
func udpProbe(ctx context.Context, addr string, probe []byte) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "udp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	buf := make([]byte, 2048)
	for range 3 {
		if _, err := conn.Write(probe); err != nil {
			return err
		}
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		n, err := conn.Read(buf)
		if err == nil && n > 0 {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return fmt.Errorf("geen antwoord van %s", addr)
}

// Request is een aanvraag om een cluster uit te rollen.
type Request struct {
	Template string
	Cluster  ClusterInput
	Params   map[string]any
	Target   Target
	// ServerURL is het adres waarmee de nieuwe nodes ClusterForge bereiken.
	ServerURL string
	// Existing zijn bestaande nodes (bijvoorbeeld CT's met een agent) per
	// rol, in plaats van nieuwe VM's. Target blijft dan leeg.
	Existing []ExistingNode
}

// ExistingNode is een bestaande node die bij een uitrol een rol krijgt.
type ExistingNode struct {
	NodeID uuid.UUID
	Role   string
}

// NetworkExisting is Target.Network van een uitrol op bestaande nodes: er
// komen geen VM's, en Proxmox doet niet mee.
const NetworkExisting = "existing"

type ClusterInput struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Environment string `json:"environment"`
	Description string `json:"description"`
}

// Target zegt waar en hoe de VM's komen.
type Target struct {
	ProxmoxID uuid.UUID `json:"proxmox_id"`
	// ImageVMID is de VM-template (golden image) of CT-template om uit te
	// klonen.
	ImageVMID int `json:"image_vmid"`
	// ImageType is qemu (VM's, standaard) of lxc (CT's); de server zet het
	// zelf uit de template in Proxmox.
	ImageType string `json:"image_type,omitempty"`
	Storage   string `json:"storage,omitempty"`
	Bridge    string `json:"bridge"`
	VLAN      *int   `json:"vlan,omitempty"`
	// Network is dhcp of static.
	Network string `json:"network"`
	// FirstIP is het adres van de eerste node met prefix, zoals
	// 10.0.20.11/24; de volgende nodes krijgen de adressen erna.
	FirstIP string   `json:"first_ip,omitempty"`
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns,omitempty"`
	SSHKeys string   `json:"ssh_keys,omitempty"`
	// Placement kiest per node de Proxmox-host en de storage; wat er niet
	// in staat, kiest ClusterForge zelf.
	Placement []Placement `json:"placement,omitempty"`

	// Create is "ct" voor nieuwe CT's die de agent op de Proxmox-host maakt
	// (fase 17); ImageVMID valt dan weg. Leeg kloont uit ImageVMID.
	Create string `json:"create,omitempty"`
	// OSTemplate is de containertemplate van een nieuwe CT, zoals
	// local:vztmpl/debian-13-standard_13.1-2_amd64.tar.zst; leeg is de
	// nieuwste debian-13-standard, op TemplateStorage (standaard local).
	OSTemplate      string `json:"ostemplate,omitempty"`
	TemplateStorage string `json:"template_storage,omitempty"`
	// Privileged maakt bevoegde CT's; standaard onbevoegd.
	Privileged bool `json:"privileged,omitempty"`
}

// CreateCT is Target.Create voor nieuwe CT's via de agent op de host.
const CreateCT = "ct"

// NewCT zegt of de uitrol nieuwe CT's maakt via de agent op de host.
func (t Target) NewCT() bool { return t.Create == CreateCT }

// Placement zegt waar één node komt: de node met deze rol en dit
// volgnummer (1, 2, …). Een lege host of storage kiest ClusterForge.
type Placement struct {
	Role    string `json:"role"`
	Index   int    `json:"index"`
	Host    string `json:"host,omitempty"`
	Storage string `json:"storage,omitempty"`
	// VMID is het nummer van de nieuwe VM of CT; 0 kiest ClusterForge.
	VMID int `json:"vmid,omitempty"`
	// Address is het vaste adres zonder prefix; leeg is het volgende vrije
	// na FirstIP.
	Address string `json:"address,omitempty"`
	// CPU, MemoryMiB en DiskGiB vervangen die van de template; 0 laat ze.
	CPU       int `json:"cpu,omitempty"`
	MemoryMiB int `json:"memory_mib,omitempty"`
	DiskGiB   int `json:"disk_gib,omitempty"`
}

// plannedNode is een node zoals de aanvraag hem plant.
type plannedNode struct {
	ID       uuid.UUID `json:"id"`
	Hostname string    `json:"hostname"`
	Role     string    `json:"role"`
	Index    int       `json:"index"`
	// Address is leeg bij DHCP.
	Address string `json:"address,omitempty"`
	Prefix  int    `json:"prefix,omitempty"`
	Host    string `json:"host"`
	// Storage is de storage voor de schijf; leeg is die van de template.
	Storage string            `json:"storage,omitempty"`
	VM      templates.VMShape `json:"vm"`
	// VMID is het gekozen of voorgestelde nummer; VMIDChosen zegt of het
	// gekozen is (dan precies dit nummer, anders het eerste vrije vanaf).
	VMID       int  `json:"vmid,omitempty"`
	VMIDChosen bool `json:"vmid_chosen,omitempty"`
}

// params gaan met de taak mee. Geheimen staan er niet in; die staan
// versleuteld in de tabel secrets.
type params struct {
	Template    string                `json:"template"`
	Version     string                `json:"version"`
	ClusterID   uuid.UUID             `json:"cluster_id"`
	Cluster     templates.ClusterInfo `json:"cluster"`
	Params      map[string]any        `json:"params"`
	Secrets     []string              `json:"secrets"`
	Target      Target                `json:"target"`
	ServerURL   string                `json:"server_url"`
	Nodes       []plannedNode         `json:"nodes"`
	VIP         string                `json:"vip,omitempty"`
	ImageName   string                `json:"image_name"`
	ImageShared bool                  `json:"image_shared"`
	// ImageStorage en ImageSizeGiB zijn de storage en grootte van de
	// schijf van de template.
	ImageStorage string `json:"image_storage,omitempty"`
	ImageSizeGiB int    `json:"image_size_gib,omitempty"`
}

var (
	bridgeRe  = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,15}$`)
	storageRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,99}$`)
	sshKeyRe  = regexp.MustCompile(`^(ssh-(ed25519|rsa|dss)|ecdsa-sha2-nistp(256|384|521)|sk-(ssh-ed25519|ecdsa-sha2-nistp256)@openssh\.com) [A-Za-z0-9+/=]+( [^\r\n]*)?$`)
)

// Plan is wat een uitrol zou maken.
type Plan struct {
	Nodes []PlannedNode
	VIP   string
	VRID  int
}

type PlannedNode struct {
	Hostname string
	Role     string
	// Address is leeg bij DHCP.
	Address string
	Prefix  int
	Index   int
	Host    string
	// Storage is de storage van de schijf: gekozen, of die van de template.
	Storage string
	// Fixed zegt of host en storage gekozen zijn of door ClusterForge.
	HostChosen, StorageChosen bool
	VM                        templates.VMShape
	// VMID is het nummer van de nieuwe VM of CT; 0 als Proxmox het bij het
	// maken kiest.
	VMID       int
	VMIDChosen bool
}

// Plan controleert een aanvraag en zegt wat een uitrol zou maken, zonder
// iets te maken.
func (s *Service) Plan(ctx context.Context, req Request) (Plan, error) {
	_, p, err := s.planVersion(ctx, req, "", true)
	if err != nil {
		return Plan{}, err
	}
	out := Plan{VIP: p.VIP}
	out.VRID, _ = p.Params["vrid"].(int)
	chosen := placementIndex(req.Target.Placement)
	for _, n := range p.Nodes {
		pl := chosen[placementKey(n.Role, n.Index)]
		out.Nodes = append(out.Nodes, PlannedNode{
			Hostname: n.Hostname, Role: n.Role, Index: n.Index, Address: n.Address, Prefix: n.Prefix, Host: n.Host,
			Storage: or(n.Storage, p.ImageStorage), HostChosen: pl.Host != "", StorageChosen: pl.Storage != "", VM: n.VM,
			VMID: n.VMID, VMIDChosen: n.VMIDChosen,
		})
	}
	return out, nil
}

// planVersion controleert een aanvraag voor een templateversie; leeg is de
// nieuwste. Zonder needServer mag het adres van ClusterForge ontbreken.
func (s *Service) planVersion(ctx context.Context, req Request, version string, needServer bool) (*templates.Template, *params, error) {
	if s.box == nil {
		return nil, nil, invalid("", "de server heeft geen masterkey (CF_MASTER_KEY); die is nodig voor Proxmox en voor de geheimen van een cluster")
	}
	tpl, ok := s.Templates.Latest(req.Template)
	if version != "" {
		tpl, ok = s.Templates.Get(req.Template, version)
	}
	if !ok {
		if version != "" {
			return nil, nil, invalid("template", "onbekende template %s %s", req.Template, version)
		}
		return nil, nil, invalid("template", "onbekende template %q", req.Template)
	}
	values, err := tpl.Validate(req.Params)
	if err != nil {
		var fe templates.FieldError
		if errors.As(err, &fe) {
			return nil, nil, invalid("params."+fe.Field, "%s", fe.Msg)
		}
		return nil, nil, err
	}
	p := &params{Template: tpl.Name, Version: tpl.Version, Params: values, Secrets: tpl.Secrets()}
	p.Cluster = templates.ClusterInfo{
		Name: strings.TrimSpace(req.Cluster.Name), Slug: strings.TrimSpace(req.Cluster.Slug), Environment: req.Cluster.Environment,
	}
	if err := s.checkCluster(ctx, p.Cluster); err != nil {
		return nil, nil, err
	}
	if err := checkSingleDatabase(tpl, p); err != nil {
		return nil, nil, err
	}
	used, err := s.usedAddresses(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(req.Existing) > 0 {
		// Bestaande nodes: geen VM's en geen aanmelding, dus geen Proxmox
		// en geen adres van ClusterForge nodig.
		p.Target = Target{Network: NetworkExisting}
		if err := s.planExisting(ctx, tpl, p, req.Existing, used); err != nil {
			return nil, nil, err
		}
	} else {
		if needServer || req.ServerURL != "" {
			if p.ServerURL, err = serverURL(req.ServerURL); err != nil {
				return nil, nil, err
			}
		}
		if err := s.checkTarget(ctx, &req.Target, p); err != nil {
			return nil, nil, err
		}
		if req.Target.ImageType == "lxc" && tpl.ClusterType == "kubernetes" {
			field := "target.image_vmid"
			if req.Target.NewCT() {
				field = "target.create"
			}
			return nil, nil, invalid(field, "Kubernetes kan alleen op VM's; kies een golden image (VM-template)")
		}
		p.Target = req.Target
		if err := s.planNodes(ctx, tpl, p, used); err != nil {
			return nil, nil, err
		}
	}
	if err := s.checkVIP(ctx, tpl, p, used); err != nil {
		return nil, nil, err
	}
	return tpl, p, nil
}

// Request controleert de aanvraag, maakt het cluster met zijn nodes (in
// lifecycle provisioning) en zet de uitrol als taak in de wachtrij.
func (s *Service) Request(ctx context.Context, actor events.Actor, req Request) (store.Job, uuid.UUID, error) {
	return s.RequestWith(ctx, actor, req, RequestOptions{})
}

// RequestOptions passen een uitrol aan voor een andere bron dan de
// webinterface, zoals een goedgekeurd bestand uit Git.
type RequestOptions struct {
	// Version kiest de templateversie; leeg is de nieuwste.
	Version string
	// Source is de bron van spec-revisie 1: ui (standaard) of git, met
	// CommitSha.
	Source    string
	CommitSha *string
	Tags      []string
	// Payload komt erbij in het event cluster.spec_changed.
	Payload map[string]any
	// InTx draait aan het eind van de transactie, met het nieuwe cluster,
	// de spec-revisie en de taak.
	InTx func(ctx context.Context, q *store.Queries, c store.Cluster, revision int32, j store.Job) error
}

// RequestWith is Request met opties.
func (s *Service) RequestWith(ctx context.Context, actor events.Actor, req Request, o RequestOptions) (store.Job, uuid.UUID, error) {
	tpl, p, err := s.planVersion(ctx, req, o.Version, true)
	if err != nil {
		return store.Job{}, uuid.Nil, err
	}
	source := o.Source
	if source == "" {
		source = "ui"
	}
	tags := o.Tags
	if tags == nil {
		tags = []string{}
	}

	// Geheimen apart, de rest van de parameters gaat in de spec en de taak.
	secretValues := map[string]string{}
	for _, name := range p.Secrets {
		secretValues[name], _ = p.Params[name].(string)
		delete(p.Params, name)
	}
	var job store.Job
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		c, err := s.inv.CreateClusterTx(ctx, q, actor, inventory.ClusterFields{
			Slug: p.Cluster.Slug, Name: p.Cluster.Name, Description: strings.TrimSpace(req.Cluster.Description),
			Type: tpl.ClusterType, Environment: store.Environment(p.Cluster.Environment), Tags: tags,
		})
		if err != nil {
			return err
		}
		p.ClusterID = c.ID
		if p.VIP != "" {
			vrid, _ := p.Params["vrid"].(int)
			f := inventory.VIPFields{Address: p.VIP, Description: "Uitgerold met " + tpl.Name}
			if vrid > 0 {
				f.VRID = &vrid
			}
			if _, err := s.inv.CreateVIPTx(ctx, q, actor, c.ID, f); err != nil {
				return err
			}
		}
		for i := range p.Nodes {
			n := &p.Nodes[i]
			if p.Target.Network == NetworkExisting {
				// De node bestaat al: hij komt in het nieuwe cluster met zijn
				// rol, en is actief zodra de uitrol klaar is.
				if _, err := s.inv.UpdateNodeTx(ctx, q, actor, n.ID, func(f *inventory.NodeFields) {
					f.ClusterID, f.Role = &c.ID, n.Role
				}); err != nil {
					return err
				}
				continue
			}
			created, err := s.inv.CreateNodeTx(ctx, q, actor, inventory.NodeFields{
				ClusterID: &c.ID, Hostname: n.Hostname, Role: n.Role, Lifecycle: store.NodeLifecycleProvisioning,
				PrimaryIP: n.Address, Tags: []string{},
				Description: fmt.Sprintf("Uitgerold met %s %s", tpl.Name, tpl.Version),
			})
			if err != nil {
				return err
			}
			n.ID = created.ID
		}
		// De gewenste staat, nu de nodes hun id hebben.
		spec, err := json.Marshal(p.spec())
		if err != nil {
			return err
		}
		rev, err := q.SetClusterSpec(ctx, store.SetClusterSpecParams{
			ID: c.ID, Spec: spec, TemplateName: &tpl.Name, TemplateVersion: &tpl.Version,
		})
		if err != nil {
			return err
		}
		var by *uuid.UUID
		if id, err := uuid.Parse(actor.ID); err == nil && actor.Type == store.ActorTypeUser {
			by = &id
		}
		if err := q.InsertSpecRevision(ctx, store.InsertSpecRevisionParams{
			ClusterID: c.ID, Revision: rev, Spec: spec, Source: source, CreatedBy: by, CommitSha: o.CommitSha,
		}); err != nil {
			return err
		}
		payload := map[string]any{
			"name": c.Name, "revision": rev, "previous_revision": nil, "source": source,
			"template": tpl.Name, "template_version": tpl.Version,
		}
		for k, v := range o.Payload {
			payload[k] = v
		}
		err = s.ev.Write(ctx, q, events.Event{
			Actor: actor, SubjectType: "cluster", SubjectID: c.ID.String(), ClusterID: &c.ID, Action: "cluster.spec_changed",
			Payload: payload,
		})
		if err != nil {
			return err
		}
		// De diensten van de template komen meteen in de afhankelijkheidsgraaf.
		services, err := tpl.RenderServices(p.Params)
		if err != nil {
			return err
		}
		if err := deps.FromTemplateTx(ctx, q, s.ev, actor, c.ID, c.Name, services); err != nil {
			return err
		}
		names := make([]string, 0, len(secretValues))
		for name := range secretValues {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			if err := s.AddSecretTx(ctx, q, actor, c.ID, c.Name, name, secretValues[name]); err != nil {
				return err
			}
		}
		var pve *uuid.UUID
		if p.Target.ProxmoxID != uuid.Nil {
			pve = &p.Target.ProxmoxID
		}
		job, err = s.jobs.EnqueueForClusterTx(ctx, q, jobs.Spec{
			Kind: Kind, Title: "Uitrollen: " + p.Cluster.Name, Params: p, ClusterID: &c.ID,
			ProxmoxID: pve, Actor: actor,
		})
		if err != nil || o.InTx == nil {
			return err
		}
		return o.InTx(ctx, q, c, rev, job)
	})
	if err != nil {
		var ve inventory.ValidationError
		if errors.As(err, &ve) {
			return store.Job{}, uuid.Nil, invalid("cluster", "%s", ve.Msg)
		}
		return store.Job{}, uuid.Nil, inventory.Translate(err)
	}
	s.jobs.Kick()
	return job, p.ClusterID, nil
}

// OnFinished laat fn weten dat een uitrol klaar is.
func (s *Service) OnFinished(fn jobs.FinishedFunc) { s.jobs.OnFinished(Kind, fn) }

// slugRe laat ruimte voor -NN of -<rol>-NN in een hostname van hoogstens
// 63 tekens.
var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

func (s *Service) checkCluster(ctx context.Context, c templates.ClusterInfo) error {
	switch {
	case c.Name == "" || len(c.Name) > 128:
		return invalid("cluster.name", "geef het cluster een naam van hoogstens 128 tekens")
	case !slugRe.MatchString(c.Slug) || strings.HasSuffix(c.Slug, "-"):
		return invalid("cluster.slug", "de slug mag alleen kleine letters, cijfers en streepjes bevatten (hoogstens 40 tekens); hij is ook het begin van de hostnames")
	}
	switch store.Environment(c.Environment) {
	case store.EnvironmentLab, store.EnvironmentTest, store.EnvironmentProd:
	default:
		return invalid("cluster.environment", "kies een omgeving")
	}
	taken, err := s.q.ClusterSlugTaken(ctx, c.Slug)
	if err != nil {
		return err
	}
	if taken {
		return invalid("cluster.slug", "er bestaat al een cluster met slug %s", c.Slug)
	}
	return nil
}

// AddSecretTx bewaart een nieuw geheim van een cluster, versleuteld met de
// masterkey, met het event secret.created zonder de waarde.
func (s *Service) AddSecretTx(ctx context.Context, q *store.Queries, actor events.Actor, clusterID uuid.UUID, clusterName, name, value string) error {
	if s.box == nil {
		return errors.New("de server heeft geen masterkey (CF_MASTER_KEY); zonder kan hij geen geheim bewaren")
	}
	if err := q.InsertSecret(ctx, store.InsertSecretParams{
		ClusterID: clusterID, Name: name, ValueEnc: s.box.Seal([]byte(value), secretAAD(clusterID, name)), KeyID: s.box.KeyID,
	}); err != nil {
		return err
	}
	// Van een geheim alleen de naam, nooit de waarde.
	return s.ev.Write(ctx, q, events.Event{
		Actor: actor, SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID, Action: "secret.created",
		Payload: map[string]any{"name": clusterName, "secret_name": name},
	})
}

func secretAAD(clusterID uuid.UUID, name string) []byte {
	return []byte("secret:" + clusterID.String() + ":" + name)
}

// NormalizeServerURL controleert het adres waarmee nieuwe nodes
// ClusterForge bereiken en geeft het zonder / aan het eind.
func NormalizeServerURL(raw string) (string, error) { return serverURL(raw) }

func serverURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", invalid("server_url", "het adres van ClusterForge ontbreekt of is ongeldig")
	}
	return u.Scheme + "://" + u.Host + strings.TrimRight(u.Path, "/"), nil
}

func (s *Service) checkTarget(ctx context.Context, t *Target, p *params) error {
	if t.ProxmoxID == uuid.Nil {
		return invalid("target.proxmox_id", "kies een Proxmox-koppeling")
	}
	t.Bridge = strings.TrimSpace(t.Bridge)
	if t.Bridge == "" {
		t.Bridge = "vmbr0"
	}
	if !bridgeRe.MatchString(t.Bridge) {
		return invalid("target.bridge", "ongeldige bridge %q", t.Bridge)
	}
	if t.VLAN != nil && (*t.VLAN < 1 || *t.VLAN > 4094) {
		return invalid("target.vlan", "VLAN moet tussen 1 en 4094 liggen")
	}
	t.Storage = strings.TrimSpace(t.Storage)
	if t.Storage != "" && !storageRe.MatchString(t.Storage) {
		return invalid("target.storage", "ongeldige storage %q", t.Storage)
	}
	if err := checkPlacement(t); err != nil {
		return err
	}
	var keys []string
	for line := range strings.Lines(t.SSHKeys) {
		if l := strings.TrimSpace(line); l != "" {
			if !sshKeyRe.MatchString(l) {
				return invalid("target.ssh_keys", "%q is geen publieke SSH-sleutel", short(l))
			}
			keys = append(keys, l)
		}
	}
	if len(keys) > 10 {
		return invalid("target.ssh_keys", "hoogstens 10 SSH-sleutels")
	}
	t.SSHKeys = strings.Join(keys, "\n")
	if err := checkNetwork(t); err != nil {
		return err
	}
	switch t.Create {
	case "":
	case CreateCT:
		return s.checkNewCT(ctx, t, p)
	default:
		return invalid("target.create", "onbekende keuze %q; leeg (klonen) of ct (nieuwe CT's)", t.Create)
	}

	img, err := s.pve.Image(ctx, t.ProxmoxID, t.ImageVMID)
	switch {
	case errors.Is(err, proxmox.ErrNotFound):
		return invalid("target.image_vmid", "kies een golden image (een VM-template in Proxmox)")
	case err != nil:
		var ve proxmox.ValidationError
		if errors.As(err, &ve) {
			return invalid("target.image_vmid", "%s", ve.Msg)
		}
		return err
	case img.Type == "lxc":
		// Een CT meldt zich zelf aan vanaf het adres dat de uitrol hem
		// geeft; met DHCP weet ClusterForge dat adres niet.
		if t.Network != "static" {
			return invalid("target.network", "een CT uit een CT-template meldt zich aan vanaf zijn vaste adres; kies vaste adressen")
		}
		if t.SSHKeys != "" {
			return invalid("target.ssh_keys", "SSH-sleutels kan Proxmox alleen bij het maken van een CT zetten, niet bij een kloon; zet ze in de CT-template")
		}
	case !img.CloudInit:
		return invalid("target.image_vmid", "%s heeft geen cloud-init-schijf; maak de template met het golden-image-script", img.Name)
	}
	t.ImageType = img.Type
	p.ImageName, p.ImageShared = img.Name, img.Shared
	p.ImageStorage, p.ImageSizeGiB = img.Storage, img.SizeGiB
	if t.Storage != "" {
		storages, err := s.pve.Storages(ctx, t.ProxmoxID)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(storages, func(st proxmox.StorageInfo) bool { return st.Name == t.Storage }) {
			return invalid("target.storage", "storage %s bestaat niet in Proxmox", t.Storage)
		}
	}
	return nil
}

func short(s string) string {
	if len(s) > 30 {
		return s[:30] + "…"
	}
	return s
}

func checkNetwork(t *Target) error {
	switch t.Network {
	case "dhcp":
		t.FirstIP, t.Gateway, t.DNS = "", "", nil
		return nil
	case "static":
	default:
		return invalid("target.network", "kies dhcp of vaste adressen")
	}
	pf, err := netip.ParsePrefix(strings.TrimSpace(t.FirstIP))
	if err != nil || !pf.Addr().Is4() || pf.Bits() < 8 || pf.Bits() > 30 {
		return invalid("target.first_ip", "geef het eerste adres met prefix, zoals 10.0.20.11/24")
	}
	t.FirstIP = pf.String()
	if reserved(pf.Masked(), pf.Addr()) {
		return invalid("target.first_ip", "%s is een van de eerste drie adressen van %s; die zijn voor de gateway (CARP-VIP) en de twee firewalls. Begin bij .%d of hoger",
			pf.Addr(), pf.Masked(), firstFree(pf.Masked()))
	}
	if strings.TrimSpace(t.Gateway) == "" {
		// De gateway staat altijd op het eerste adres van het VLAN.
		t.Gateway = pf.Masked().Addr().Next().String()
	}
	gw, err := netip.ParseAddr(strings.TrimSpace(t.Gateway))
	if err != nil || !gw.Is4() || !pf.Masked().Contains(gw) {
		return invalid("target.gateway", "de gateway moet een adres in %s zijn", pf.Masked())
	}
	t.Gateway = gw.String()
	var dns []string
	for _, d := range t.DNS {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		a, err := netip.ParseAddr(d)
		if err != nil || !a.Is4() {
			return invalid("target.dns", "%q is geen IPv4-adres", d)
		}
		dns = append(dns, a.String())
	}
	if len(dns) > 3 {
		return invalid("target.dns", "hoogstens 3 DNS-servers")
	}
	t.DNS = dns
	return nil
}

func (s *Service) usedAddresses(ctx context.Context) (map[string]bool, error) {
	list, err := s.q.UsedAddresses(ctx)
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	for _, a := range list {
		used[a] = true
	}
	return used, nil
}

// planNodes bepaalt per node de hostname, het adres, de host en de vorm van
// de VM.
func (s *Service) planNodes(ctx context.Context, tpl *templates.Template, p *params, used map[string]bool) error {
	c := templates.Context{Params: p.Params, Cluster: p.Cluster}
	counts, err := tpl.Counts(c)
	if err != nil {
		return invalid("params", "%s", err.Error())
	}
	var next netip.Addr
	var subnet netip.Prefix
	if p.Target.Network == "static" {
		pf := netip.MustParsePrefix(p.Target.FirstIP)
		next, subnet = pf.Addr(), pf.Masked()
	}
	chosen := placementIndex(p.Target.Placement)
	// Gekozen adressen en nummers: de rest slaat ze over.
	taken := map[string]bool{}
	for _, pl := range p.Target.Placement {
		if pl.Address != "" {
			if p.Target.Network != "static" {
				return invalid("target.placement", "een adres per node kan alleen met vaste adressen")
			}
			a, err := netip.ParseAddr(pl.Address)
			switch {
			case err != nil || !a.Is4():
				return invalid("target.placement", "%s/%d: %q is geen IPv4-adres", pl.Role, pl.Index, pl.Address)
			case !subnet.Contains(a) || a == lastAddr(subnet) || a == subnet.Addr():
				return invalid("target.placement", "%s ligt niet in %s", a, subnet)
			case reserved(subnet, a):
				return invalid("target.placement", "%s is een van de eerste drie adressen van %s (gateway en firewalls)", a, subnet)
			case a.String() == p.Target.Gateway:
				return invalid("target.placement", "%s is de gateway", a)
			case used[a.String()]:
				return invalid("target.placement", "%s is al in gebruik bij een node of VIP", a)
			case taken[a.String()]:
				return invalid("target.placement", "%s staat bij twee nodes", a)
			}
			taken[a.String()] = true
		}
	}
	for i, r := range tpl.Roles {
		vm, err := tpl.VM(r.Name, c)
		if err != nil {
			return invalid("params", "%s", err.Error())
		}
		for n := 1; n <= counts[i]; n++ {
			host := fmt.Sprintf("%s-%02d", p.Cluster.Slug, n)
			if len(tpl.Roles) > 1 {
				host = fmt.Sprintf("%s-%s-%02d", p.Cluster.Slug, r.Name, n)
			}
			pl := chosen[placementKey(r.Name, n)]
			node := plannedNode{Hostname: host, Role: r.Name, Index: n, VM: vm}
			if pl.CPU > 0 {
				node.VM.CPU = pl.CPU
			}
			if pl.MemoryMiB > 0 {
				node.VM.MemoryMiB = pl.MemoryMiB
			}
			if pl.DiskGiB > 0 {
				node.VM.DiskGiB = pl.DiskGiB
			}
			if pl.VMID > 0 {
				node.VMID, node.VMIDChosen = pl.VMID, true
			}
			switch {
			case vm.Own != nil:
				// Eigen netwerk van de rol (8/12), los van dat van het cluster.
				if pl.Address != "" {
					return invalid("target.placement", "%s/%d heeft een eigen netwerk in de template (%s); zet het adres daar", r.Name, n, vm.Own.Address)
				}
				a, bits := vm.Own.Addr()
				if used[a] || taken[a] {
					return invalid("params", "%s (rol %s) is al in gebruik bij een node of VIP", a, r.Name)
				}
				taken[a] = true
				node.Address, node.Prefix = a, bits
			case pl.Address != "":
				node.Address, node.Prefix = pl.Address, subnet.Bits()
			case next.IsValid():
				for taken[next.String()] {
					next = next.Next()
				}
				broadcast := lastAddr(subnet)
				if !subnet.Contains(next) || next == broadcast || next == subnet.Addr() {
					return invalid("target.first_ip", "er passen niet genoeg adressen in %s na %s", subnet, p.Target.FirstIP)
				}
				if used[next.String()] || next.String() == p.Target.Gateway {
					return invalid("target.first_ip", "%s is al in gebruik (bij een node, VIP of als gateway); kies een ander eerste adres", next)
				}
				node.Address, node.Prefix = next.String(), subnet.Bits()
				next = next.Next()
			}
			if _, err := s.q.FindNodeByHostname(ctx, host); err == nil {
				return invalid("cluster.slug", "er bestaat al een node %s; kies een andere slug", host)
			}
			p.Nodes = append(p.Nodes, node)
		}
	}
	if err := unknownPlacement(p.Target.Placement, p.Nodes); err != nil {
		return err
	}
	if err := s.planVMIDs(ctx, p); err != nil {
		return err
	}
	return s.placeNodes(ctx, p)
}

func lastAddr(pf netip.Prefix) netip.Addr {
	a := pf.Masked().Addr().As4()
	for i := pf.Bits(); i < 32; i++ {
		a[i/8] |= 1 << (7 - i%8)
	}
	return netip.AddrFrom4(a)
}

func int32p(n int) *int32 {
	v := int32(n)
	return &v
}

// checkVIP controleert de parameter vip: een template met een vip krijgt een
// VIP in de inventory. Zonder vrid kiest ClusterForge een vrij nummer.
func (s *Service) checkVIP(ctx context.Context, tpl *templates.Template, p *params, used map[string]bool) error {
	vip, _ := p.Params["vip"].(string)
	if vip == "" {
		return nil
	}
	a := netip.MustParseAddr(vip)
	if used[vip] {
		return invalid("params.vip", "%s is al in gebruik bij een node of VIP", vip)
	}
	for _, n := range p.Nodes {
		if n.Address == vip {
			return invalid("params.vip", "het VIP valt samen met het adres van %s", n.Hostname)
		}
	}
	if p.Target.Network == "static" {
		subnet := netip.MustParsePrefix(p.Target.FirstIP).Masked()
		if !subnet.Contains(a) || a.String() == p.Target.Gateway {
			return invalid("params.vip", "het VIP moet een vrij adres in %s zijn", subnet)
		}
		if reserved(subnet, a) {
			return invalid("params.vip", "%s is een van de eerste drie adressen van %s; die zijn voor de gateway en de firewalls", a, subnet)
		}
	}
	p.VIP = vip
	if !slices.ContainsFunc(tpl.Params, func(pr templates.Param) bool { return pr.Name == "vrid" }) {
		return nil
	}
	vrids, err := s.q.UsedVRIDs(ctx)
	if err != nil {
		return err
	}
	if v, ok := p.Params["vrid"].(int); ok {
		if slices.Contains(vrids, int32(v)) {
			return invalid("params.vrid", "VRRP-id %d is al in gebruik bij een ander cluster", v)
		}
		return nil
	}
	for v := 51; v <= 255; v++ {
		if !slices.Contains(vrids, int32(v)) {
			p.Params["vrid"] = v
			return nil
		}
	}
	return invalid("params.vrid", "er is geen VRRP-id meer vrij")
}

// DatabaseNodes zegt op welke nodes van een uitrol de database moet die de
// template vanzelf meebrengt (Template.Database): de nodes met die rol, op
// volgorde. ok is false voor een template zonder; de database komt dan,
// als erom gevraagd is, op alle nodes.
func (s *Service) DatabaseNodes(j store.Job) (nodes []uuid.UUID, ok bool, err error) {
	var p params
	if err := json.Unmarshal(j.Params, &p); err != nil {
		return nil, false, err
	}
	tpl, found := s.Templates.Get(p.Template, p.Version)
	if !found || tpl.Database == nil {
		return nil, false, nil
	}
	for _, n := range p.Nodes {
		if n.Role == tpl.Database.Role {
			nodes = append(nodes, n.ID)
		}
	}
	return nodes, true, nil
}

// DatabaseSettings geeft de instellingen van de database die de template
// van een uitrol vanzelf meebrengt, zoals buffer_pool; nil zonder.
func (s *Service) DatabaseSettings(j store.Job) map[string]any {
	var p params
	if err := json.Unmarshal(j.Params, &p); err != nil {
		return nil
	}
	tpl, found := s.Templates.Get(p.Template, p.Version)
	if !found || tpl.Database == nil {
		return nil
	}
	return tpl.Database.Settings
}

// DatabaseVIP geeft het eigen VIP van de database die de template van een
// uitrol vanzelf meebrengt (Template.Database.VIP), met de parameters van
// de uitrol ingevuld; leeg zonder.
func (s *Service) DatabaseVIP(j store.Job) (string, error) {
	var p params
	if err := json.Unmarshal(j.Params, &p); err != nil {
		return "", err
	}
	tpl, found := s.Templates.Get(p.Template, p.Version)
	if !found || tpl.Database == nil {
		return "", nil
	}
	return tpl.DBVIP(templates.Context{Params: p.Params, Cluster: p.Cluster})
}

// planExisting zet bestaande nodes in de rollen van de template: per rol
// precies zoveel als de template vraagt, elk met een verbonden agent, facts
// met een adres en nog in geen enkel cluster. De hostname blijft.
func (s *Service) planExisting(ctx context.Context, tpl *templates.Template, p *params, existing []ExistingNode, used map[string]bool) error {
	counts, err := tpl.Counts(templates.Context{Params: p.Params, Cluster: p.Cluster})
	if err != nil {
		return invalid("params", "%s", err.Error())
	}
	byRole := map[string][]uuid.UUID{}
	seen := map[uuid.UUID]bool{}
	for _, e := range existing {
		if !slices.ContainsFunc(tpl.Roles, func(r templates.Role) bool { return r.Name == e.Role }) {
			return invalid("existing", "de template %s heeft geen rol %q", tpl.Name, e.Role)
		}
		if seen[e.NodeID] {
			return invalid("existing", "een node staat er twee keer in")
		}
		seen[e.NodeID] = true
		byRole[e.Role] = append(byRole[e.Role], e.NodeID)
	}
	for i, r := range tpl.Roles {
		if len(byRole[r.Name]) != counts[i] {
			return invalid("existing", "de rol %s vraagt %d nodes, je koos er %d", r.Name, counts[i], len(byRole[r.Name]))
		}
		for n, id := range byRole[r.Name] {
			row, err := s.q.GetNode(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				return invalid("existing", "onbekende node %s", id)
			}
			if err != nil {
				return err
			}
			node := row.Node
			switch {
			case node.ClusterID != nil:
				return invalid("existing", "%s zit al in een cluster; haal hem eruit of kies een node zonder cluster", node.Hostname)
			case node.Lifecycle != store.NodeLifecycleActive:
				return invalid("existing", "%s is niet actief (%s)", node.Hostname, node.Lifecycle)
			}
			dn, err := s.q.GetDeployNode(ctx, id)
			if err != nil {
				return err
			}
			if dn.AgentProtocol == nil || *dn.AgentProtocol < protocol.ApplySince {
				return invalid("existing", "%s heeft geen agent, of een te oude; installeer of werk hem bij via Nodes", node.Hostname)
			}
			if tpl.UsesRecipeSteps() && *dn.AgentProtocol < protocol.RecipeStepsSince {
				return invalid("existing", "%s heeft een agent met protocol %d en de recepten van deze template vragen %d; werk hem bij via Nodes → Agents bijwerken",
					node.Hostname, *dn.AgentProtocol, protocol.RecipeStepsSince)
			}
			pn := plannedNode{ID: id, Hostname: node.Hostname, Role: r.Name, Index: n + 1}
			info, err := nodeInfo(SpecNode{Hostname: node.Hostname, Role: r.Name, Index: n + 1}, nodeState(dn.PrimaryIp, dn.Facts))
			if err != nil {
				return invalid("existing", "%s", err.Error())
			}
			pn.Address, pn.Prefix = info.Address, info.Prefix
			delete(used, info.Address) // het eigen adres telt niet als bezet
			p.Nodes = append(p.Nodes, pn)
		}
	}
	return nil
}

// noteClonedFrom legt vast waaruit ClusterForge de gast maakte (testlijst 3,
// N18). node_type blijft unknown: een gast die ClusterForge uitrolt is
// productie tot een mens hem als wegwerpkloon aanduidt. Een fout hier stopt
// de uitrol niet.
func (s *Service) noteClonedFrom(ctx context.Context, st *jobs.Step, id uuid.UUID, from string) {
	if _, err := s.pool.Exec(ctx, `INSERT INTO node_pentest (node_id, cloned_from) VALUES ($1, $2)
		ON CONFLICT (node_id) DO UPDATE SET cloned_from = EXCLUDED.cloned_from`, id, from); err != nil {
		st.Logf("herkomst niet vastgelegd: %v", err)
	}
}

// checkSingleDatabase (wens 14/12): een template met een eigen database op
// één node (zonder HA, zoals homepage of cssthema met 1 node) mag alleen in
// lab of test. In productie hoort er een meerderheid bij.
func checkSingleDatabase(tpl *templates.Template, p *params) error {
	if tpl.Database == nil {
		return nil
	}
	labTest := p.Cluster.Environment == string(store.EnvironmentLab) || p.Cluster.Environment == string(store.EnvironmentTest)
	if labTest && tpl.Database.Engine == protocol.DBPostgreSQL {
		return nil
	}
	counts, err := tpl.Counts(templates.Context{Params: p.Params, Cluster: p.Cluster})
	if err != nil {
		return nil //nolint:nilerr // planNodes meldt dezelfde fout met het juiste veld
	}
	for i, r := range tpl.Roles {
		if r.Name == tpl.Database.Role && counts[i] == 1 {
			if tpl.Database.Engine != protocol.DBPostgreSQL {
				return invalid("params.nodes", "%s heeft minstens twee nodes; met één node is er niets om op terug te vallen", tpl.Database.Engine)
			}
			return invalid("params.nodes", "één node heeft geen HA voor de database; dat kan alleen in een cluster van omgeving lab of test")
		}
	}
	return nil
}

// Package templates leest clustertemplates: YAML met parameters, de vorm
// van de VM's per rol en de stappen die de agent op elke node uitvoert. Uit
// een template en ingevulde parameters rendert de server per node de
// stappen en bestanden.
package templates

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Template is een geladen clustertemplate.
type Template struct {
	Name        string  `yaml:"name"`
	Version     string  `yaml:"version"`
	Title       string  `yaml:"title"`
	Description string  `yaml:"description"`
	ClusterType string  `yaml:"cluster_type"`
	Params      []Param `yaml:"params"`
	// English holds the English texts from <name>/en.yaml; see Text.
	English  *English      `yaml:"-"`
	Roles    []Role        `yaml:"roles"`
	Checks   []any         `yaml:"checks"`
	Services []ServiceSpec `yaml:"services"`
	// Failback zegt dat het VIP terugkeert naar de node met de hoogste
	// prioriteit zodra die weer gezond is (keepalived met preempt). Een
	// failovertest verwacht dat dan standaard.
	Failback bool `yaml:"failback"`
	// FailoverProbe is het http-pad dat een nieuwe failovertest op het VIP
	// standaard opvraagt (verwacht 200), als geen http-controle van de
	// template op dat VIP staat. Voor een app die / naar https doorstuurt
	// (test 19/12: VaultX gaf 301 op /).
	FailoverProbe string `yaml:"failover_probe"`
	// Autostart zegt dat elke node die een Proxmox-gast is, met de host
	// meestart (onboot). Een nieuwe CT of VM van ClusterForge heeft dat al;
	// Toepassen en Herstel zetten het ook bij een bestaande gast die het
	// cluster overnam, als het uit staat.
	Autostart bool `yaml:"autostart"`
	// Fuse: een nieuwe CT van een uitrol krijgt de feature fuse=1, voor een
	// FUSE-mount in de CT (SeaweedFS van het mediaplatform, test 19/12).
	Fuse bool `yaml:"fuse"`
	// NoSnapshot: geen Proxmox-snapshot vóór Toepassen (incident 7/12 op
	// media3). Een snapshot bevriest een CT, en een FUSE-mount erin (zoals
	// de weed-mount van het mediaplatform) kan niet bevriezen: de CT bleef
	// met zijn VIP's minuten bevroren.
	NoSnapshot bool `yaml:"no_snapshot"`
	// Kubernetes zegt welke Kubernetes deze versie installeert; alleen bij
	// cluster_type kubernetes, en daar verplicht.
	Kubernetes *KubeInfo `yaml:"kubernetes"`
	// Database zegt dat een uitrol altijd een database krijgt, op de nodes
	// van één rol, zoals Database erbij; nil voor een template zonder.
	Database *DatabaseInfo `yaml:"database"`
	// Syncs zijn bestandssyncs die ClusterForge na de uitrol als beheerde
	// cronjob zet, van de node met het VIP naar de andere nodes.
	Syncs []SyncInfo `yaml:"syncs"`
	// FirstStart start de app van een nieuw cluster en wacht tot ze
	// antwoordt; nil als de stappen van de rollen dat al doen.
	FirstStart *FirstStart `yaml:"first_start"`
	// Runbook is wat het draaiboek van elk cluster uit deze template
	// over de app zegt; nil zonder.
	Runbook *Runbook `yaml:"runbook"`
	// Monitoring names the monitoring templates that check the application
	// of a cluster rolled out from this template, on top of what every node
	// gets for its kind. With the plugin sjabloonmonitoring on, ClusterForge
	// links them to such a cluster by itself. The database of a cluster
	// needs no name here: it gets its template the same way.
	Monitoring []string `yaml:"monitoring"`

	files *template.Template
}

// FirstStart is het eerste starten van de app in een nieuw cluster, na de
// software en de database van de template. Alleen een uitrol doet dit; Toepassen
// en Drift herstellen nooit. De commando's zijn vaste tekst, zonder {{ }}.
type FirstStart struct {
	// Role is de rol waarvan de nodes meedoen.
	Role string `yaml:"role"`
	// Hold draait eerst op elke node. Wat het afdrukt, is een reden om niet
	// vanzelf te starten (een bestaande installatie die nog overgenomen moet
	// worden); dan toont de uitrol die reden en start ze niets.
	Hold string `yaml:"hold"`
	// Run draait daarna op de eerste node van de rol, en mag dat na een
	// hervatte uitrol nog eens doen.
	Run string `yaml:"run"`
	// Ready draait op diezelfde node tot het slaagt, hoogstens
	// WithinMinutes. Daarna mislukt de uitrol, met wat Ready het laatst zei.
	Ready         string `yaml:"ready"`
	WithinMinutes int    `yaml:"within_minutes"`
}

func (t *Template) checkFirstStart() error {
	f := t.FirstStart
	if f == nil {
		return nil
	}
	switch {
	case t.role(f.Role) == nil:
		return fmt.Errorf("first_start: onbekende rol %q", f.Role)
	case f.Run == "" || f.Ready == "":
		return errors.New("first_start: run en ready zijn verplicht")
	case f.WithinMinutes < 1 || f.WithinMinutes > 120:
		return errors.New("first_start: within_minutes is 1 tot 120")
	case strings.Contains(f.Hold+f.Run+f.Ready, "{{"):
		return errors.New("first_start: de commando's zijn vaste tekst, zonder {{ }}")
	}
	return nil
}

// DatabaseInfo is de database die een template na de uitrol vanzelf krijgt.
type DatabaseInfo struct {
	// Engine is mariadb of postgresql. PostgreSQL (Patroni) vraagt een
	// eigen VIP in VIP.
	Engine string `yaml:"engine"`
	// VIP is het eigen VIP van de database, zoals {{ .params.db_vip }}:
	// het staat op de node waar de database schrijft. Verplicht bij
	// postgresql; leeg bij mariadb volgt Galera het VIP van de app.
	VIP string `yaml:"vip,omitempty"`
	// Role is de rol waarvan de nodes de database krijgen.
	Role string `yaml:"role"`
	// Settings zijn de instellingen van het onderdeel, zoals buffer_pool en
	// max_connections; wat ontbreekt, krijgt de standaard.
	Settings map[string]any `yaml:"settings"`
	// Steps zijn de database-instructies van een recept (fase 9): ze lopen
	// één keer, nadat de database er is.
	Steps []DBStep `yaml:"steps"`
	// Host is het adres waarmee de apps de database bereiken, zoals
	// {{ .params.vip }} of localhost; leeg als de template het niet zegt.
	Host string `yaml:"host,omitempty"`
	// RestoreTestMarker is a file on the app nodes that gets the time of
	// the last successful restore test (date -Iseconds), for an app that
	// shows it, such as /var/lib/cssthema/laatste-controle. Empty: no file.
	RestoreTestMarker string `yaml:"restore_test_marker,omitempty"`
}

// DBStep is een database-instructie van een recept: db_database, db_user
// of db_import. Wachtwoord en andere tekst mogen {{ .params.x }} bevatten.
type DBStep struct {
	Kind           string `yaml:"kind" json:"kind"`
	Database       string `yaml:"database,omitempty" json:"database,omitempty"`
	Charset        string `yaml:"charset,omitempty" json:"charset,omitempty"`
	Collation      string `yaml:"collation,omitempty" json:"collation,omitempty"`
	User           string `yaml:"user,omitempty" json:"user,omitempty"`
	Password       string `yaml:"password,omitempty" json:"password,omitempty"`
	GrantOn        string `yaml:"grant_on,omitempty" json:"grant_on,omitempty"`
	Path           string `yaml:"path,omitempty" json:"path,omitempty"`
	TrustFunctions bool   `yaml:"trust_functions,omitempty" json:"trust_functions,omitempty"`
	Unless         string `yaml:"unless,omitempty" json:"unless,omitempty"`
	// RoleSettings zet bij db_user op PostgreSQL instellingen op de rol,
	// zoals idle_session_timeout: 120s (backlog 368).
	RoleSettings map[string]string `yaml:"role_settings,omitempty" json:"role_settings,omitempty"`
}

var dbStepKinds = map[string]bool{"db_database": true, "db_user": true, "db_import": true}

// DBHost geeft het adres van de database voor de apps, met de parameters
// ingevuld; leeg als de template het niet zegt.
func (t *Template) DBHost(c Context) (string, error) {
	if t.Database == nil {
		return "", nil
	}
	return expandString(t.Database.Host, c.data())
}

// DBVIP geeft het eigen VIP van de database, met de parameters ingevuld;
// leeg als de template er geen heeft.
func (t *Template) DBVIP(c Context) (string, error) {
	if t.Database == nil || t.Database.VIP == "" {
		return "", nil
	}
	return expandString(t.Database.VIP, c.data())
}

// RenderDBSteps vult de parameters en geheimen in de database-instructies
// in.
func (t *Template) RenderDBSteps(c Context) ([]DBStep, error) {
	if t.Database == nil {
		return nil, nil
	}
	data := c.data()
	out := make([]DBStep, 0, len(t.Database.Steps))
	for i, st := range t.Database.Steps {
		for _, f := range []*string{&st.Database, &st.Charset, &st.Collation, &st.User, &st.Password, &st.GrantOn, &st.Path, &st.Unless} {
			v, err := expandString(*f, data)
			if err != nil {
				return nil, fmt.Errorf("database-instructie %d: %w", i+1, err)
			}
			*f = v
		}
		out = append(out, st)
	}
	return out, nil
}

// ComponentType is het cluster_type van een onderdeel: stappen die op de
// nodes van een bestaand cluster komen, zoals de database van fase 5, en
// geen VM's. Onderdelen staan in hun eigen register, niet bij de templates
// om een cluster mee uit te rollen.
const ComponentType = "component"

// KubeInfo is de Kubernetes van een templateversie.
type KubeInfo struct {
	// Version is de k3s-release, zoals v1.36.5+k3s1. Een node draait haar
	// als de kubelet die versie meldt.
	Version string `yaml:"version"`
}

// ServiceSpec is een dienst zoals hij in template.yaml staat. De soort komt
// uit de vaste lijst van internal/deps; een test daar controleert de
// ingebouwde templates.
type ServiceSpec struct {
	Name string `yaml:"name"`
	Kind string `yaml:"kind"`
	// Unit is de systemd-unit zonder .service; leeg als de dienst er geen
	// heeft.
	Unit string `yaml:"unit"`
	// Port is de hoofdpoort: een getal, of een int-parameter zoals
	// "{{ .params.port }}".
	Port any `yaml:"port"`
	// DependsOn zijn de diensten uit dezelfde template waarvan deze afhangt,
	// met Strength hard (standaard) of soft.
	DependsOn []string `yaml:"depends_on"`
	Strength  string   `yaml:"strength"`
}

// Service is een dienst die een uitrol in de afhankelijkheidsgraaf zet, met
// de poort ingevuld.
type Service struct {
	Name      string
	Kind      string
	Unit      string
	Port      int
	DependsOn []string
	Strength  string
}

var portParamRe = regexp.MustCompile(`^\{\{\s*\.params\.([a-z0-9_]+)\s*\}\}$`)

// FixedPort is de poort als die vastligt in de template, anders 0.
func (s ServiceSpec) FixedPort() int {
	n, _ := s.Port.(int)
	return n
}

// PortParam is de parameter met de poort, of "" als die vastligt.
func (s ServiceSpec) PortParam() string {
	str, _ := s.Port.(string)
	if m := portParamRe.FindStringSubmatch(str); m != nil {
		return m[1]
	}
	return ""
}

// RenderServices geeft de diensten met de poort uit de ingevulde
// parameters.
func (t *Template) RenderServices(params map[string]any) ([]Service, error) {
	out := make([]Service, 0, len(t.Services))
	for _, s := range t.Services {
		port := s.FixedPort()
		if name := s.PortParam(); name != "" {
			n, ok := params[name].(int)
			if !ok || n < 1 || n > 65535 {
				return nil, fmt.Errorf("dienst %s: parameter %s is geen poort", s.Name, name)
			}
			port = n
		}
		out = append(out, Service{Name: s.Name, Kind: s.Kind, Unit: s.Unit, Port: port, DependsOn: s.DependsOn, Strength: s.Strength})
	}
	return out, nil
}

// Role is een groep gelijke nodes, zoals de webservers.
type Role struct {
	Name  string `yaml:"name"`
	Count string `yaml:"count"`
	// Min is het kleinste aantal nodes; standaard 1. Met 0 mag een rol leeg
	// blijven, zoals de workers van een Kubernetes-cluster.
	Min *int `yaml:"min"`
	VM  struct {
		CPU    string `yaml:"cpu"`
		Memory string `yaml:"memory"`
		Disk   string `yaml:"disk"`
		// Host is de Proxmox-host waar een nieuwe node van deze rol komt
		// als de plaatsing niets kiest (7/12: de camera-node op de
		// Domotica-PI); leeg laat ClusterForge kiezen.
		Host string `yaml:"host"`
		// Net geeft de nodes van deze rol een eigen netwerk in plaats van
		// dat van het cluster (8/12: de camera-node zit in VLAN 30, het
		// cluster in VLAN 10). Met host en net.address wordt de node een
		// eigen CT op die host, los van de Proxmox-koppeling en het image
		// van het cluster; zie OwnCT.
		Net struct {
			Bridge  string `yaml:"bridge"`
			VLAN    string `yaml:"vlan"`
			Address string `yaml:"address"`
			Gateway string `yaml:"gateway"`
			DNS     string `yaml:"dns"`
		} `yaml:"net"`
		// OSTemplate, Storage en Mounts gelden alleen voor een eigen CT.
		OSTemplate string `yaml:"ostemplate"`
		Storage    string `yaml:"storage"`
		Mounts     []struct {
			Host string `yaml:"host"`
			Path string `yaml:"path"`
			UID  string `yaml:"uid"`
			Mode string `yaml:"mode"`
		} `yaml:"mounts"`
	} `yaml:"vm"`
	Steps []any `yaml:"steps"`
	// Network zijn de firewall-vereisten van de rol (network.go).
	Network *Network `yaml:"network"`
	// docker: de rol installeert of gebruikt Docker (dockermirror.go).
	docker bool
}

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	roleRe    = regexp.MustCompile(`^[a-z][a-z0-9-]{0,15}$`)
	versionRe = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	// k3sVersionRe is een release van k3s, zoals v1.36.5+k3s1.
	k3sVersionRe = regexp.MustCompile(`^v1\.(\d+)\.(\d+)\+k3s(\d+)$`)
)

// Parse leest een template uit een map met template.yaml en eventueel
// files/ met de bestandssjablonen.
func Parse(fsys fs.FS) (*Template, error) {
	b, err := fs.ReadFile(fsys, "template.yaml")
	if err != nil {
		return nil, err
	}
	var t Template
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&t); err != nil {
		return nil, fmt.Errorf("template.yaml: %w", err)
	}
	switch {
	case !nameRe.MatchString(t.Name):
		return nil, fmt.Errorf("ongeldige naam %q", t.Name)
	case !versionRe.MatchString(t.Version):
		return nil, fmt.Errorf("versie %q moet de vorm 1.2.3 hebben", t.Version)
	case t.Title == "" || t.ClusterType == "":
		return nil, errors.New("title en cluster_type zijn verplicht")
	case len(t.Roles) == 0:
		return nil, errors.New("een template heeft minstens één rol")
	case t.ClusterType == "kubernetes" && (t.Kubernetes == nil || !k3sVersionRe.MatchString(t.Kubernetes.Version)):
		return nil, errors.New("een template voor Kubernetes zegt welke k3s ze installeert, zoals kubernetes: { version: v1.36.5+k3s1 }")
	case t.ClusterType != "kubernetes" && t.Kubernetes != nil:
		return nil, errors.New("kubernetes: hoort alleen bij cluster_type kubernetes")
	}
	named := map[string]bool{}
	for _, m := range t.Monitoring {
		// The name of a monitoring template as the monitoring keeps it:
		// not empty and without spaces around it.
		if m == "" || strings.TrimSpace(m) != m || named[m] {
			return nil, fmt.Errorf("monitoring: ongeldige of dubbele naam %q", m)
		}
		named[m] = true
	}
	seen := map[string]bool{}
	for i := range t.Params {
		p := &t.Params[i]
		if err := p.check(); err != nil {
			return nil, fmt.Errorf("parameter %s: %w", p.Name, err)
		}
		if seen[p.Name] {
			return nil, fmt.Errorf("parameter %s staat er twee keer in", p.Name)
		}
		seen[p.Name] = true
	}
	roles := map[string]bool{}
	for i, r := range t.Roles {
		// De rol komt in hostnames (<slug>-<rol>-01), dus kort.
		if !roleRe.MatchString(r.Name) || roles[r.Name] {
			return nil, fmt.Errorf("ongeldige of dubbele rol %q (kleine letters, cijfers en streepjes, hoogstens 16 tekens)", r.Name)
		}
		roles[r.Name] = true
		if r.Network != nil {
			if err := r.Network.Check(true); err != nil {
				return nil, fmt.Errorf("rol %s: network: %w", r.Name, err)
			}
		}
		// Een rol met Docker haalt images via de registry-mirror
		// (dockermirror.go): die moet door de firewall (NetworkFor).
		t.Roles[i].docker = roleUsesDocker(r)
		if r.Min != nil && (*r.Min < 0 || *r.Min > 1) {
			return nil, fmt.Errorf("rol %s: min is 0 of 1", r.Name)
		}
		// Eén rol moet altijd nodes hebben, anders kan een cluster leeg zijn.
		if i == 0 && r.minCount() == 0 {
			return nil, fmt.Errorf("rol %s: de eerste rol heeft minstens één node", r.Name)
		}
	}
	if d := t.Database; d != nil {
		switch {
		case d.Engine != protocol.DBMariaDB && d.Engine != protocol.DBPostgreSQL:
			return nil, errors.New("database: engine is mariadb of postgresql")
		case d.Engine == protocol.DBPostgreSQL && d.VIP == "":
			return nil, errors.New("database: postgresql heeft een eigen vip nodig")
		case !roles[d.Role]:
			return nil, fmt.Errorf("database: onbekende rol %q", d.Role)
		case t.ClusterType == "kubernetes":
			return nil, errors.New("database: hoort niet bij cluster_type kubernetes")
		case d.RestoreTestMarker != "" && (!path.IsAbs(d.RestoreTestMarker) || path.Clean(d.RestoreTestMarker) != d.RestoreTestMarker):
			return nil, errors.New("database: restore_test_marker is een absoluut, schoon pad")
		}
		for i, st := range d.Steps {
			if !dbStepKinds[st.Kind] {
				return nil, fmt.Errorf("database: instructie %d: kind is db_database, db_user of db_import", i+1)
			}
		}
	}
	if err := t.checkServices(); err != nil {
		return nil, err
	}
	if err := t.checkSyncs(); err != nil {
		return nil, err
	}
	if err := t.checkRunbook(); err != nil {
		return nil, err
	}
	if err := t.checkFirstStart(); err != nil {
		return nil, err
	}
	if err := t.checkUnsafe(); err != nil {
		return nil, err
	}
	t.files = template.New("files").Funcs(funcs).Option("missingkey=error")
	if sub, err := fs.Sub(fsys, "files"); err == nil {
		err := fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := fs.ReadFile(sub, p)
			if err != nil {
				return err
			}
			_, err = t.files.New(p).Parse(string(b))
			return err
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("files: %w", err)
		}
	}
	// Alles een keer renderen met voorbeeldwaarden vangt fouten in de
	// sjablonen nu al, niet pas bij een uitrol.
	if err := t.selfTest(); err != nil {
		return nil, err
	}
	return &t, nil
}

var unitRe = regexp.MustCompile(`^[A-Za-z0-9@._:-]{1,63}$`)

// checkServices controleert de diensten: unieke namen, en depends_on wijst
// naar een andere dienst uit dezelfde template.
func (t *Template) checkServices() error {
	names := map[string]bool{}
	for _, s := range t.Services {
		if !unitRe.MatchString(s.Name) || names[s.Name] {
			return fmt.Errorf("dienst %q: de naam ontbreekt, is ongeldig of staat er twee keer in", s.Name)
		}
		names[s.Name] = true
	}
	for _, s := range t.Services {
		switch {
		case s.Kind == "":
			return fmt.Errorf("dienst %s: kind is verplicht", s.Name)
		case s.Unit != "" && !unitRe.MatchString(s.Unit):
			return fmt.Errorf("dienst %s: ongeldige unit %q", s.Name, s.Unit)
		case !t.validPort(s):
			return fmt.Errorf("dienst %s: port is een poortnummer of een int-parameter zoals \"{{ .params.port }}\"", s.Name)
		case s.Strength != "" && s.Strength != "hard" && s.Strength != "soft":
			return fmt.Errorf("dienst %s: strength is hard of soft", s.Name)
		case s.Strength != "" && len(s.DependsOn) == 0:
			return fmt.Errorf("dienst %s: strength zonder depends_on", s.Name)
		}
		seen := map[string]bool{}
		for _, d := range s.DependsOn {
			switch {
			case d == s.Name:
				return fmt.Errorf("dienst %s hangt van zichzelf af", s.Name)
			case !names[d]:
				return fmt.Errorf("dienst %s hangt af van %q, maar die dienst staat niet in de template", s.Name, d)
			case seen[d]:
				return fmt.Errorf("dienst %s noemt %s twee keer in depends_on", s.Name, d)
			}
			seen[d] = true
		}
	}
	return nil
}

// validPort is true voor een vaste poort tot 65535 of één int-parameter.
func (t *Template) validPort(s ServiceSpec) bool {
	switch p := s.Port.(type) {
	case nil:
		return true
	case int:
		return p >= 0 && p <= 65535
	case string:
		name := s.PortParam()
		i := slices.IndexFunc(t.Params, func(p Param) bool { return p.Name == name })
		return i >= 0 && t.Params[i].Type == "int"
	}
	return false
}

// --- renderen ---

var funcs = template.FuncMap{
	"add":  func(a, b int) int { return a + b },
	"sub":  func(a, b int) int { return a - b },
	"mul":  func(a, b int) int { return a * b },
	"join": strings.Join,
	// fields splitst tekst op spaties, zoals "nc4 nc5".
	"fields": strings.Fields,
	// pgsize schrijft een grootte zoals 256M als 256MB, de eenheid van
	// PostgreSQL.
	"pgsize": pgSize,
	// sha256 geeft de sha256 van tekst in hex, zoals een PSK die van een
	// geheim afgeleid is.
	"sha256": func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) },
	// names splitst een lijst namen op komma's en spaties; nil of leeg geeft
	// geen.
	"names": Names,
	// urlhost geeft de host van een adres zoals http://10.0.0.5:11434
	// (10.0.0.5); leeg of ongeldig geeft leeg.
	"urlhost": URLHost,
	// urlport geeft de poort van zo'n adres, of 80/443 volgens het schema.
	"urlport": URLPort,
}

// URLHost geeft de host (zonder poort) van een URL; leeg of ongeldig geeft "".
func URLHost(v any) string {
	if v == nil {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(fmt.Sprint(v)))
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// URLPort geeft de poort van een URL, zonder poort 443 voor https en 80
// voor de rest; leeg of ongeldig geeft "".
func URLPort(v any) string {
	if v == nil {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(fmt.Sprint(v)))
	if err != nil || u.Hostname() == "" {
		return ""
	}
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// Names splitst een lijst namen, zoals "media, vaultx homepage", op komma's
// en spaties; dubbele vallen weg.
func Names(v any) []string {
	if v == nil {
		return nil
	}
	var out []string
	for _, f := range strings.FieldsFunc(fmt.Sprint(v), func(r rune) bool { return r == ',' || r == ' ' }) {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func pgSize(v any) string {
	s := strings.TrimSpace(fmt.Sprint(v))
	switch {
	case strings.HasSuffix(s, "K"):
		return strings.TrimSuffix(s, "K") + "kB"
	case strings.HasSuffix(s, "M"), strings.HasSuffix(s, "G"), strings.HasSuffix(s, "T"):
		return s + "B"
	}
	return s
}

// NodeInfo beschrijft een node voor de sjablonen.
type NodeInfo struct {
	Hostname  string `json:"hostname"`
	Role      string `json:"role"`
	Index     int    `json:"index"`
	Address   string `json:"address"`
	Prefix    int    `json:"prefix"`
	Interface string `json:"interface"`
	// OSVersion is VERSION_ID uit os-release, zoals 13; leeg zonder facts.
	OSVersion string `json:"os_version,omitempty"`
}

// Context is wat een sjabloon ziet: .params, .cluster, .node, .nodes en
// .peers (de andere nodes met dezelfde rol).
type Context struct {
	Params  map[string]any
	Cluster ClusterInfo
	Node    *NodeInfo
	Nodes   []NodeInfo
}

type ClusterInfo struct {
	Name        string `json:"name"`
	Slug        string `json:"slug"`
	Environment string `json:"environment"`
}

func (n NodeInfo) data() map[string]any {
	return map[string]any{
		"hostname": n.Hostname, "role": n.Role, "index": n.Index, "address": n.Address,
		"prefix": n.Prefix, "interface": n.Interface, "os_version": n.OSVersion,
	}
}

func (c Context) data() map[string]any {
	nodes := make([]any, 0, len(c.Nodes))
	for _, n := range c.Nodes {
		nodes = append(nodes, n.data())
	}
	d := map[string]any{
		"params":  c.Params,
		"cluster": map[string]any{"name": c.Cluster.Name, "slug": c.Cluster.Slug, "environment": c.Cluster.Environment},
		"nodes":   nodes,
	}
	if c.Node != nil {
		d["node"] = c.Node.data()
		peers := []any{}
		for _, n := range c.Nodes {
			if n.Role == c.Node.Role && n.Hostname != c.Node.Hostname {
				peers = append(peers, n.data())
			}
		}
		d["peers"] = peers
	}
	return d
}

// expandString rendert één tekst met {{ }}; tekst zonder blijft zoals hij is.
func expandString(s string, data map[string]any) (string, error) {
	if !strings.Contains(s, "{{") {
		return s, nil
	}
	tpl, err := template.New("").Funcs(funcs).Option("missingkey=error").Parse(s)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := tpl.Execute(&b, data); err != nil {
		return "", err
	}
	return noEmpty(b.String())
}

// noEmpty weigert uitvoer met een lege parameter; text/template schrijft
// daar "<no value>".
func noEmpty(s string) (string, error) {
	if strings.Contains(s, "<no value>") {
		return "", errors.New("een gebruikte parameter is leeg")
	}
	return s, nil
}

// expand rendert alle teksten in een YAML-boom.
func expand(v any, data map[string]any) (any, error) {
	switch x := v.(type) {
	case string:
		return expandString(x, data)
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			r, err := expand(e, data)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			r, err := expand(e, data)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", k, err)
			}
			out[k] = r
		}
		return out, nil
	}
	return v, nil
}

// decodeStrict zet een gerenderde boom om naar een struct; onbekende velden
// zijn een fout.
func decodeStrict(v any, out any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

// Counts geeft het aantal nodes per rol, in de volgorde van de template.
func (t *Template) Counts(c Context) ([]int, error) {
	data := c.data()
	out := make([]int, len(t.Roles))
	for i, r := range t.Roles {
		s, err := expandString(r.Count, data)
		if err != nil {
			return nil, fmt.Errorf("rol %s: count: %w", r.Name, err)
		}
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < r.minCount() || n > 20 {
			return nil, fmt.Errorf("rol %s: ongeldig aantal %q (%d tot 20)", r.Name, s, r.minCount())
		}
		out[i] = n
	}
	return out, nil
}

func (r Role) minCount() int {
	if r.Min != nil {
		return *r.Min
	}
	return 1
}

// VMShape is de vorm van een nieuwe VM.
type VMShape struct {
	CPU       int `json:"cpu"`
	MemoryMiB int `json:"memory_mib"`
	DiskGiB   int `json:"disk_gib"`
	// Host is de Proxmox-host die de rol vraagt (vm.host); leeg is vrij.
	Host string `json:"host,omitempty"`
	// Own is gezet als de node een eigen CT op Host wordt, met een eigen
	// netwerk (vm.net); nil volgt het netwerk en image van het cluster.
	Own *OwnCT `json:"own,omitempty"`
}

// OwnCT is een node die als eigen CT op een vaste Proxmox-host komt, met
// een eigen netwerk, los van de Proxmox-koppeling, het image en het VLAN
// van het cluster (8/12: de camera-opnemer op de Domotica-PI, arm64, VLAN
// 30 op een bridge zonder VLAN-awareness).
type OwnCT struct {
	Bridge string `json:"bridge"`
	// VLAN is de tag op net0; 0 is geen tag, voor een bridge zonder
	// VLAN-awareness die zelf al in het juiste VLAN zit.
	VLAN int `json:"vlan,omitempty"`
	// Address is het adres met prefix, zoals 192.168.1.204/24.
	Address string   `json:"address"`
	Gateway string   `json:"gateway"`
	DNS     []string `json:"dns,omitempty"`
	// OSTemplate is een volid; leeg is de nieuwste Debian 13 voor de
	// architectuur van de host.
	OSTemplate string `json:"ostemplate,omitempty"`
	// Storage voor de rootfs; leeg kiest de grootste die containers mag.
	Storage string              `json:"storage,omitempty"`
	Mounts  []protocol.PVEMount `json:"mounts,omitempty"`
}

// Addr is het adres zonder prefix.
func (o *OwnCT) Addr() (string, int) {
	pf, err := netip.ParsePrefix(o.Address)
	if err != nil {
		return "", 0
	}
	return pf.Addr().String(), pf.Bits()
}

var vmHostRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]{0,62}$`)

// VM geeft de vorm van de VM's van een rol.
func (t *Template) VM(role string, c Context) (VMShape, error) {
	r := t.role(role)
	if r == nil {
		return VMShape{}, fmt.Errorf("onbekende rol %s", role)
	}
	data := c.data()
	var vm VMShape
	cpu, err := expandString(r.VM.CPU, data)
	if err != nil {
		return vm, err
	}
	if vm.CPU, err = strconv.Atoi(strings.TrimSpace(cpu)); err != nil || vm.CPU < 1 || vm.CPU > 128 {
		return vm, fmt.Errorf("rol %s: ongeldig aantal vCPU %q", role, cpu)
	}
	mem, err := expandString(r.VM.Memory, data)
	if err != nil {
		return vm, err
	}
	mb, err := ParseSize(mem)
	if err != nil || mb < 256<<20 {
		return vm, fmt.Errorf("rol %s: ongeldig geheugen %q", role, mem)
	}
	vm.MemoryMiB = int(mb >> 20)
	disk, err := expandString(r.VM.Disk, data)
	if err != nil {
		return vm, err
	}
	db, err := ParseSize(disk)
	if err != nil || db < 1<<30 || db%(1<<30) != 0 {
		return vm, fmt.Errorf("rol %s: schijf %q moet een geheel aantal GB zijn", role, disk)
	}
	vm.DiskGiB = int(db >> 30)
	if r.VM.Host != "" {
		h, err := expandString(r.VM.Host, data)
		if err != nil && !strings.Contains(err.Error(), "leeg") {
			return vm, err
		}
		if h = strings.TrimSpace(h); err == nil && h != "" {
			if !vmHostRe.MatchString(h) {
				return vm, fmt.Errorf("rol %s: ongeldige Proxmox-host %q", role, h)
			}
			vm.Host = h
		}
	}
	own, err := r.ownCT(data)
	if err != nil {
		return vm, fmt.Errorf("rol %s: %w", role, err)
	}
	if own != nil {
		if vm.Host == "" {
			return vm, fmt.Errorf("rol %s: een eigen netwerk (%s) vraagt ook een Proxmox-host", role, own.Address)
		}
		vm.Own = own
	}
	return vm, nil
}

var (
	vmBridgeRe  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]{0,15}$`)
	vmStorageRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]{0,63}$`)
	vmVolidRe   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]*:vztmpl/[A-Za-z0-9._+-]+$`)
	vmMountRe   = regexp.MustCompile(`^/[A-Za-z0-9._/-]*$`)
	vmModeRe    = regexp.MustCompile(`^[0-7]{3,4}$`)
)

// optString rendert een veld dat leeg mag blijven: een lege parameter
// geeft "" in plaats van een fout.
func optString(s string, data map[string]any) (string, error) {
	if s == "" {
		return "", nil
	}
	v, err := expandString(s, data)
	if err != nil {
		if strings.Contains(err.Error(), "leeg") {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(v), nil
}

// ownCT rendert vm.net en wat erbij hoort; nil als de rol geen eigen
// adres heeft.
func (r *Role) ownCT(data map[string]any) (*OwnCT, error) {
	v := r.VM
	addr, err := optString(v.Net.Address, data)
	if err != nil || addr == "" {
		return nil, err
	}
	pf, err := netip.ParsePrefix(addr)
	if err != nil || !pf.Addr().Is4() || pf.Bits() < 8 || pf.Bits() > 30 {
		return nil, fmt.Errorf("adres %q: geef een IPv4-adres met prefix, zoals 192.168.1.204/24", addr)
	}
	if pf.Addr() == pf.Masked().Addr() {
		return nil, fmt.Errorf("adres %q is het netwerkadres", addr)
	}
	o := &OwnCT{Address: pf.String()}
	if o.Bridge, err = optString(v.Net.Bridge, data); err != nil {
		return nil, err
	}
	if o.Bridge == "" {
		o.Bridge = "vmbr0"
	}
	if !vmBridgeRe.MatchString(o.Bridge) {
		return nil, fmt.Errorf("ongeldige bridge %q", o.Bridge)
	}
	vlan, err := optString(v.Net.VLAN, data)
	if err != nil {
		return nil, err
	}
	if vlan != "" {
		if o.VLAN, err = strconv.Atoi(vlan); err != nil || o.VLAN < 0 || o.VLAN > 4094 {
			return nil, fmt.Errorf("ongeldig VLAN %q (0 is geen tag, anders 1-4094)", vlan)
		}
	}
	gw, err := optString(v.Net.Gateway, data)
	if err != nil {
		return nil, err
	}
	if gw == "" {
		gw = pf.Masked().Addr().Next().String()
	}
	g, err := netip.ParseAddr(gw)
	if err != nil || !g.Is4() || !pf.Masked().Contains(g) || g == pf.Addr() {
		return nil, fmt.Errorf("gateway %q ligt niet in %s of is het adres zelf", gw, pf.Masked())
	}
	o.Gateway = g.String()
	dns, err := optString(v.Net.DNS, data)
	if err != nil {
		return nil, err
	}
	for _, d := range strings.FieldsFunc(dns, func(r rune) bool { return r == ',' || r == ' ' }) {
		a, err := netip.ParseAddr(d)
		if err != nil {
			return nil, fmt.Errorf("ongeldige DNS-server %q", d)
		}
		o.DNS = append(o.DNS, a.String())
	}
	if len(o.DNS) == 0 {
		o.DNS = []string{o.Gateway}
	}
	if o.OSTemplate, err = optString(v.OSTemplate, data); err != nil {
		return nil, err
	}
	if o.OSTemplate == "auto" {
		o.OSTemplate = ""
	}
	if o.OSTemplate != "" && !vmVolidRe.MatchString(o.OSTemplate) {
		return nil, fmt.Errorf("containertemplate %q: geef een volid zoals local:vztmpl/debian-13-standard_13.1-2_arm64.tar.zst, of laat leeg", o.OSTemplate)
	}
	if o.Storage, err = optString(v.Storage, data); err != nil {
		return nil, err
	}
	if o.Storage == "auto" {
		o.Storage = ""
	}
	if o.Storage != "" && !vmStorageRe.MatchString(o.Storage) {
		return nil, fmt.Errorf("ongeldige storage %q", o.Storage)
	}
	for _, m := range v.Mounts {
		host, err := optString(m.Host, data)
		if err != nil {
			return nil, err
		}
		if host == "" || host == "geen" {
			continue
		}
		mp := protocol.PVEMount{Host: path.Clean(host), UID: -1}
		if mp.Path, err = optString(m.Path, data); err != nil {
			return nil, err
		}
		mp.Path = path.Clean(mp.Path)
		if !vmMountRe.MatchString(mp.Host) || mp.Host == "/" || strings.Contains(mp.Host, "..") ||
			!vmMountRe.MatchString(mp.Path) || mp.Path == "/" || strings.Contains(mp.Path, "..") {
			return nil, fmt.Errorf("koppeling %q → %q: geef twee absolute mappen", host, mp.Path)
		}
		uid, err := optString(m.UID, data)
		if err != nil {
			return nil, err
		}
		if uid != "" {
			if mp.UID, err = strconv.Atoi(uid); err != nil || mp.UID < 0 || mp.UID > 65535 {
				return nil, fmt.Errorf("koppeling %s: ongeldige uid %q", mp.Host, uid)
			}
		}
		if mp.Mode, err = optString(m.Mode, data); err != nil {
			return nil, err
		}
		if mp.Mode != "" && !vmModeRe.MatchString(mp.Mode) {
			return nil, fmt.Errorf("koppeling %s: ongeldige rechten %q", mp.Host, mp.Mode)
		}
		if len(o.Mounts) == 9 {
			return nil, errors.New("hoogstens 9 koppelingen")
		}
		o.Mounts = append(o.Mounts, mp)
	}
	return o, nil
}

func (t *Template) role(name string) *Role {
	for i := range t.Roles {
		if t.Roles[i].Name == name {
			return &t.Roles[i]
		}
	}
	return nil
}

// Step is een gerenderde stap met wat de server erbij moet weten.
type Step struct {
	protocol.Step
	// Title is een korte omschrijving voor het logboek.
	Title string
	// Notify zijn services die herladen of herstart moeten worden als deze
	// stap iets veranderde.
	Notify []protocol.ServiceStep
	// AfterAll zegt dat een nieuwe uitrol deze stap pas zet als de software
	// op alle nodes staat (after_all), zoals wachten op een quorum.
	// Toepassen en Drift herstellen zetten hem op het einde op elke node.
	AfterAll bool
	// Verifies zijn de services waarvan deze stap nakijkt of ze met de huidige
	// configuratie draaien, en die hij zo nodig zelf herstart (verifies).
	Verifies []string
}

type stepSpec struct {
	Package   *protocol.PackageStep   `json:"package"`
	File      *fileSpec               `json:"file"`
	Service   *protocol.ServiceStep   `json:"service"`
	User      *protocol.UserStep      `json:"user"`
	Directory *protocol.DirectoryStep `json:"directory"`
	Command   *commandSpec            `json:"command"`
	// RepoDeb, Repo en IniSet komen uit recepten (fase 9) en vragen een
	// agent met protocol.RecipeStepsSince.
	RepoDeb *protocol.RepoDebStep `json:"repo_deb"`
	Repo    *protocol.RepoStep    `json:"repo"`
	IniSet  *iniSetSpec           `json:"ini_set"`
	// Once zet de stap alleen op de eerste node van de rol (ONCE in een
	// recept), zoals een schema dat één keer in de gedeelde database komt.
	Once bool `json:"once"`
	// AfterAll (bug 19/12): een nieuwe uitrol zet de software node na node.
	// Een stap die op de andere nodes wacht (de SeaweedFS-masters kiezen pas
	// een leider als een meerderheid draait), kan op node 1 dus nooit slagen.
	// Met after_all zet de uitrol zo'n stap pas als alle nodes hun software
	// hebben. Toepassen en Drift herstellen zetten hem na de laatste node, op
	// elke node van het cluster: nodes die elkaar pas weer vertrouwen als ze
	// allemaal de nieuwe sleutel hebben, kunnen er onderweg niet op slagen.
	AfterAll bool `json:"after_all"`
	// Verifies (storing 22/12) maakt van een commando een controle: ze loopt
	// bij elk toepassen, na alle andere stappen, en faalt als een van deze
	// services niet met de huidige configuratie draait. Ze herstart ze zelf;
	// een notify voor deze services vervalt dan.
	Verifies []string `json:"verifies"`
}

// iniSetSpec is een ini_set met, zoals bij een bestand, de services die
// herstarten als de waarde veranderde.
type iniSetSpec struct {
	protocol.IniSetStep
	Notify []string `json:"notify"`
}

// commandSpec is een commando met, zoals bij een bestand, de services die
// herstarten als het draaide; zo herstart k3s na een nieuwe binary.
type commandSpec struct {
	protocol.CommandStep
	Notify []string `json:"notify"`
	// Title zegt in plan en logboek wat het commando doet.
	Title string `json:"title"`
}

type fileSpec struct {
	Path     string   `json:"path"`
	Content  *string  `json:"content"`
	Template string   `json:"template"`
	Mode     string   `json:"mode"`
	Owner    string   `json:"owner"`
	Group    string   `json:"group"`
	Notify   []string `json:"notify"`
}

var notifyActions = map[string]string{"reload": "reloaded", "restart": "restarted"}

// Steps rendert de stappen van een rol voor één node.
func (t *Template) Steps(role string, c Context) ([]Step, error) {
	r := t.role(role)
	if r == nil {
		return nil, fmt.Errorf("onbekende rol %s", role)
	}
	if c.Node == nil {
		return nil, errors.New("geen node om voor te renderen")
	}
	data := c.data()
	out := make([]Step, 0, len(r.Steps))
	for i, raw := range r.Steps {
		v, err := expand(raw, data)
		if err != nil {
			return nil, fmt.Errorf("stap %d: %w", i+1, err)
		}
		var spec stepSpec
		if err := decodeStrict(v, &spec); err != nil {
			return nil, fmt.Errorf("stap %d: %w", i+1, err)
		}
		if spec.Once && c.Node.Index != 1 {
			continue
		}
		s := Step{Step: protocol.Step{Package: spec.Package, Service: spec.Service, User: spec.User, Directory: spec.Directory,
			RepoDeb: spec.RepoDeb, Repo: spec.Repo}}
		var notify []string
		if is := spec.IniSet; is != nil {
			s.IniSet, notify = &is.IniSetStep, is.Notify
		}
		if c := spec.Command; c != nil {
			s.Command, notify = &c.CommandStep, c.Notify
		}
		if f := spec.File; f != nil {
			content, err := t.fileContent(f, data)
			if err != nil {
				return nil, fmt.Errorf("stap %d: %w", i+1, err)
			}
			s.File = &protocol.FileStep{Path: f.Path, Content: content, Mode: f.Mode, Owner: f.Owner, Group: f.Group}
			notify = f.Notify
		}
		for _, n := range notify {
			// service:keepalived:reload
			parts := strings.Split(n, ":")
			if len(parts) != 3 || parts[0] != "service" || notifyActions[parts[2]] == "" {
				return nil, fmt.Errorf("stap %d: notify %q moet de vorm service:naam:reload of service:naam:restart hebben", i+1, n)
			}
			s.Notify = append(s.Notify, protocol.ServiceStep{Name: parts[1], State: notifyActions[parts[2]]})
		}
		if s.Kind() == "" {
			return nil, fmt.Errorf("stap %d heeft precies één soort nodig (package, file, service, user, directory, command, repo_deb, repo of ini_set)", i+1)
		}
		s.Title = title(s.Step)
		s.AfterAll = spec.AfterAll
		if len(spec.Verifies) > 0 && spec.Command == nil {
			return nil, fmt.Errorf("stap %d: verifies kan alleen bij een command", i+1)
		}
		s.Verifies = spec.Verifies
		if c := spec.Command; c != nil && c.Title != "" {
			s.Title = c.Title
		}
		out = append(out, s)
	}
	peers, db := t.isolationTarget(c, data)
	out = withDockerMirror(withIsolationCheck(withGARP(withKeepalivedInclude(out)), peers, db))
	if t.ClusterType == ComponentType {
		// Een onderdeel draait op een node die de verharding al via haar
		// eigen template krijgt.
		return out, nil
	}
	return withHardening(t.Name, out), nil
}

// KeepalivedConf is het configbestand van keepalived, en KeepalivedConfDir
// de map waarin ClusterForge eigen VIP's zet, zoals dat van de database.
const (
	KeepalivedConf     = "/etc/keepalived/keepalived.conf"
	KeepalivedConfDir  = "/etc/keepalived/conf.d"
	KeepalivedInclude  = "include " + KeepalivedConfDir + "/*.conf"
	keepalivedIncluded = "\n# Eigen VIP's van ClusterForge, zoals dat van de database (Database toevoegen),\n" +
		"# staan in conf.d. Zonder deze regel valt zo'n VIP weg bij de volgende reload.\n" + KeepalivedInclude + "\n"
)

// withKeepalivedInclude zorgt dat elke keepalived.conf van een template conf.d
// opneemt (incident 6/12: Drift herstellen schreef de
// keepalived.conf van de template clusterforge zonder include, en bij de
// reload viel het DB-VIP weg, waarna ClusterForge zelf zijn database niet
// meer bereikte).
func withKeepalivedInclude(steps []Step) []Step {
	i := slices.IndexFunc(steps, func(s Step) bool { return s.File != nil && s.File.Path == KeepalivedConf })
	if i < 0 {
		return steps
	}
	if !HasKeepalivedInclude(steps[i].File.Content) {
		f := *steps[i].File
		f.Content = strings.TrimRight(f.Content, "\n") + "\n" + keepalivedIncluded
		steps[i].File = &f
	}
	// Geen map erbij: een include die niets vindt, laat keepalived gewoon
	// starten, en wie iets in conf.d zet (Database toevoegen) maakt de map.
	return steps
}

// HasKeepalivedInclude zegt of een keepalived.conf conf.d opneemt (een
// regel include met een pad in conf.d, buiten commentaar).
func HasKeepalivedInclude(content string) bool {
	for line := range strings.SplitSeq(content, "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "include" && strings.HasPrefix(f[1], KeepalivedConfDir+"/") {
			return true
		}
	}
	return false
}

// KeepalivedVIPs geeft de adressen in de virtual_ipaddress-blokken van een
// keepalived.conf, zonder prefix.
func KeepalivedVIPs(content string) []string {
	var out []string
	depth, in := 0, -1
	for line := range strings.SplitSeq(content, "\n") {
		line, _, _ = strings.Cut(line, "#")
		line, _, _ = strings.Cut(line, "!")
		f := strings.Fields(line)
		if len(f) > 0 && (f[0] == "virtual_ipaddress" || f[0] == "virtual_ipaddress_excluded") && strings.Contains(line, "{") {
			in = depth
		} else if in >= 0 && depth == in+1 && len(f) > 0 && f[0] != "}" {
			addr, _, _ := strings.Cut(f[0], "/")
			if !slices.Contains(out, addr) {
				out = append(out, addr)
			}
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if in >= 0 && depth <= in {
			in = -1
		}
	}
	return out
}

// KeepalivedVIPLoss zegt welke van vips na het schrijven van content (een
// keepalived.conf) en een reload niet meer in keepalived staan: niet in een
// virtual_ipaddress, en conf.d is niet opgenomen. inConfD zijn de VIP's die
// ClusterForge in conf.d zet.
func KeepalivedVIPLoss(content string, vips, inConfD []string) []string {
	listed := KeepalivedVIPs(content)
	include := HasKeepalivedInclude(content)
	var out []string
	for _, v := range vips {
		if slices.Contains(listed, v) || (include && slices.Contains(inConfD, v)) {
			continue
		}
		out = append(out, v)
	}
	return out
}

func (t *Template) fileContent(f *fileSpec, data map[string]any) (string, error) {
	switch {
	case f.Content != nil && f.Template != "":
		return "", errors.New("een bestand heeft content of template, niet allebei")
	case f.Content != nil:
		return *f.Content, nil
	case f.Template == "":
		return "", fmt.Errorf("bestand %s heeft content of template nodig", f.Path)
	}
	tpl := t.files.Lookup(f.Template)
	if tpl == nil {
		return "", fmt.Errorf("sjabloon %s bestaat niet in files/", f.Template)
	}
	var b strings.Builder
	if err := tpl.Execute(&b, data); err != nil {
		return "", err
	}
	out, err := noEmpty(b.String())
	if err != nil {
		return "", fmt.Errorf("%s: %w", f.Template, err)
	}
	return out, nil
}

// title is een korte omschrijving van een stap voor het logboek.
func title(s protocol.Step) string {
	switch s.Kind() {
	case "package":
		if s.Package.State == "absent" {
			return "pakketten verwijderen: " + strings.Join(s.Package.Names, ", ")
		}
		return "pakketten: " + strings.Join(s.Package.Names, ", ")
	case "file":
		return "bestand " + s.File.Path
	case "service":
		return "service " + s.Service.Name
	case "user":
		return "gebruiker " + s.User.Name
	case "directory":
		return "map " + s.Directory.Path
	case "command":
		return "commando"
	case "repo_deb":
		return "pakketbron uit " + path.Base(s.RepoDeb.URL)
	case "repo":
		return "pakketbron " + s.Repo.Name
	case "ini_set":
		return s.IniSet.Key + " in " + s.IniSet.Path
	}
	return "stap"
}

// Check is een controle na de uitrol.
type Check struct {
	// VIPOwned wacht tot een node de VIP heeft.
	VIPOwned *struct {
		VIP    string `json:"vip"`
		Within string `json:"within"`
	} `json:"vip_owned,omitempty"`
	// HTTP vraagt een URL op en verwacht een statuscode.
	HTTP *struct {
		URL    string `json:"url"`
		Expect int    `json:"expect"`
		Within string `json:"within"`
	} `json:"http,omitempty"`
	// KubeReady wacht tot elke node van het cluster Ready is in
	// Kubernetes, gevraagd via de kube-brug van een agent.
	KubeReady *struct {
		Within string `json:"within"`
	} `json:"kube_ready,omitempty"`
	// UDP stuurt een vraag over UDP naar addr (host:poort) en wacht op een
	// antwoord van precies dat adres. Probe zegt welke vraag: rustdesk is
	// een registratie bij hbbs (testlijst 2, 1.3).
	UDP *struct {
		Addr   string `json:"addr"`
		Probe  string `json:"probe"`
		Within string `json:"within"`
	} `json:"udp,omitempty"`
}

// UDPProbes zijn de vragen voor een udp-controle. rustdesk is een
// RendezvousMessage{register_peer: RegisterPeer{id: "cf-check"}} van hbbs
// (protobuf, veld 6), waarop hbbs altijd antwoordt.
var UDPProbes = map[string][]byte{
	"rustdesk": append([]byte{0x32, 0x0a, 0x0a, 0x08}, "cf-check"...),
}

// Within geeft hoe lang de controle mag duren.
func (c Check) Within() time.Duration {
	s := ""
	switch {
	case c.VIPOwned != nil:
		s = c.VIPOwned.Within
	case c.HTTP != nil:
		s = c.HTTP.Within
	case c.KubeReady != nil:
		s = c.KubeReady.Within
	case c.UDP != nil:
		s = c.UDP.Within
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return time.Minute
	}
	return min(d, 10*time.Minute)
}

// RenderChecks rendert de controles voor het hele cluster.
func (t *Template) RenderChecks(c Context) ([]Check, error) {
	data := c.data()
	out := make([]Check, 0, len(t.Checks))
	for i, raw := range t.Checks {
		v, err := expand(raw, data)
		if err != nil {
			return nil, fmt.Errorf("controle %d: %w", i+1, err)
		}
		var ch Check
		if err := decodeStrict(v, &ch); err != nil {
			return nil, fmt.Errorf("controle %d: %w", i+1, err)
		}
		kinds := 0
		for _, set := range []bool{ch.VIPOwned != nil, ch.HTTP != nil, ch.KubeReady != nil, ch.UDP != nil} {
			if set {
				kinds++
			}
		}
		if kinds != 1 {
			return nil, fmt.Errorf("controle %d heeft precies één soort nodig (vip_owned, http, kube_ready of udp)", i+1)
		}
		if ch.UDP != nil {
			if _, _, err := net.SplitHostPort(ch.UDP.Addr); err != nil {
				return nil, fmt.Errorf("controle %d: udp-adres %q: %w", i+1, ch.UDP.Addr, err)
			}
			if _, ok := UDPProbes[ch.UDP.Probe]; !ok {
				return nil, fmt.Errorf("controle %d: onbekende udp-vraag %q", i+1, ch.UDP.Probe)
			}
		}
		out = append(out, ch)
	}
	return out, nil
}

// selfTest rendert alles met voorbeeldwaarden.
func (t *Template) selfTest() error {
	params := map[string]any{}
	for _, p := range t.Params {
		params[p.Name] = p.sample()
	}
	c := Context{Params: params, Cluster: ClusterInfo{Name: "Voorbeeld", Slug: "voorbeeld", Environment: "lab"}}
	counts, err := t.Counts(c)
	if err != nil {
		return err
	}
	for i, r := range t.Roles {
		// Een rol die standaard leeg is, krijgt toch een node, zodat haar
		// stappen ook getest worden.
		for n := 1; n <= max(counts[i], 1); n++ {
			c.Nodes = append(c.Nodes, NodeInfo{
				Hostname: fmt.Sprintf("voorbeeld-%s-%02d", r.Name, n), Role: r.Name, Index: n,
				Address: fmt.Sprintf("192.0.2.%d", len(c.Nodes)+10), Prefix: 24, Interface: "eth0",
			})
		}
	}
	// Een onderdeel komt op nodes die er al zijn en heeft geen VM's.
	for _, r := range t.Roles {
		if t.ClusterType == ComponentType {
			if r.VM.CPU != "" || r.VM.Memory != "" || r.VM.Disk != "" {
				return fmt.Errorf("rol %s: een onderdeel heeft geen vm", r.Name)
			}
			continue
		}
		if _, err := t.VM(r.Name, c); err != nil {
			return err
		}
	}
	// Elke node, want een sjabloon kan per index iets anders doen, zoals de
	// eerste server die het cluster begint.
	for i := range c.Nodes {
		c.Node = &c.Nodes[i]
		if _, err := t.Steps(c.Node.Role, c); err != nil {
			return fmt.Errorf("rol %s, node %d: %w", c.Node.Role, c.Node.Index, err)
		}
	}
	c.Node = nil
	if _, err := t.RenderChecks(c); err != nil {
		return err
	}
	if _, err := t.RenderSyncs(c); err != nil {
		return err
	}
	_, err = t.RenderServices(params)
	return err
}

// NtfyToken is het ntfy-token (tk_ en 29 tekens) dat ClusterForge van het
// geheim cf_token van een ntfy-cluster afleidt; de template ntfy rekent in
// ntfy.conf hetzelfde uit.
func NtfyToken(secret string) string {
	h := sha256.Sum256([]byte("cf-ntfy:" + secret))
	return "tk_" + hex.EncodeToString(h[:])[:29]
}

// NtfyAppToken is het token van gebruiker app-<app> op die server; de
// template rekent in ntfy.conf (APPS) hetzelfde uit.
func NtfyAppToken(secret, app string) string {
	h := sha256.Sum256([]byte("cf-ntfy:" + secret + ":" + app))
	return "tk_" + hex.EncodeToString(h[:])[:29]
}

// NtfyReadToken is het token van lezer read-<naam> (ntfy_readers): mag alle
// app-topics lezen. Het template rekent hetzelfde uit in ntfy.conf.
func NtfyReadToken(secret, name string) string {
	h := sha256.Sum256([]byte("cf-ntfy:" + secret + ":read:" + name))
	return "tk_" + hex.EncodeToString(h[:])[:29]
}

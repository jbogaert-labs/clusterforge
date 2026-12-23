// Package zabbixpacks rolt Zabbix-templates per app automatisch uit (plugin
// zabbixtemplates, 7/12). Een pakket is een Zabbix-template met wat de
// nodes erbij nodig hebben: UserParameters, eigen scripts en een collector
// die elke zoveel seconden draait. ClusterForge
//
//   - importeert de template via de Zabbix-API (configuration.import);
//   - zet de scripts, de UserParameters en de collector via de agent op de
//     nodes die bij het pakket horen (per cluster-template, per cluster of
//     alle nodes met een Zabbix-agent) en herstart zabbix-agent2;
//   - koppelt de template aan de host van die nodes in Zabbix;
//   - maakt voor een clustertemplate een hulphost <cluster>-cluster zonder
//     agent, met de VIP's als macro's;
//   - zet scripts voor de Zabbix-server (externalscripts, alertscripts) op
//     de nodes van het Zabbix-cluster;
//   - haalt alles weer weg als een node niet meer bij het pakket hoort of
//     het pakket uit gaat.
//
// Het API-adres, het token en "ook productie" komen van Zabbix-agents.
package zabbixpacks

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v3"
)

//go:embed builtin
var builtinFS embed.FS

// Doelen van een bestand.
const (
	// TargetScripts: /etc/zabbix/scripts/<pakket>/ op de nodes van het pakket.
	TargetScripts = "scripts"
	// TargetExternal: /usr/lib/zabbix/externalscripts/ op de Zabbix-server.
	TargetExternal = "externalscripts"
	// TargetAlert: /usr/lib/zabbix/alertscripts/ op de Zabbix-server.
	TargetAlert = "alertscripts"
)

// ScriptsDir is de map van de scripts van een pakket op een node.
func ScriptsDir(key string) string { return "/etc/zabbix/scripts/" + key }

// ServerDir is de map op de Zabbix-server voor een doel.
func ServerDir(target string) string { return "/usr/lib/zabbix/" + target }

// ZabbixServerTemplate is het cluster-template waarvan de nodes de
// Zabbix-server (of proxy) draaien.
const ZabbixServerTemplate = "zabbix"

// File is één bestand van een pakket.
type File struct {
	Name    string `json:"name"`
	Target  string `json:"target"`
	Content string `json:"content"`
}

// Pack is een pakket.
type Pack struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Builtin     bool   `json:"builtin"`
	Enabled     bool   `json:"enabled"`
	// TemplateYAML is de export van Zabbix (yaml, 6.0 of nieuwer).
	TemplateYAML string `json:"template_yaml"`
	// ClusterTemplates zijn templates uit de yaml die op een hulphost per
	// cluster komen in plaats van op de nodes.
	ClusterTemplates []string `json:"cluster_templates"`
	// UserParams zijn regels UserParameter=... voor zabbix-agent2.
	UserParams string `json:"userparams"`
	Files      []File `json:"files"`
	// Collector is een bestand (doel scripts) dat elke CollectEvery
	// seconden als root draait, bv. om een statusbestand te schrijven dat
	// een UserParameter leest.
	Collector    string `json:"collector"`
	CollectEvery int    `json:"collect_every"`
	// Conf zijn extra regels SLEUTEL=waarde voor /etc/zabbix/cf-zbx/<pakket>.conf.
	Conf           string      `json:"conf"`
	MatchAll       bool        `json:"match_all"`
	MatchTemplates []string    `json:"match_templates"`
	MatchClusters  []uuid.UUID `json:"match_clusters"`
	// HostGroup: de hosts van de nodes komen er ook in (bv. voor tellingen
	// over het cluster in de clustertemplate).
	HostGroup string `json:"host_group"`

	// Afgeleid uit de yaml.
	Templates []string `json:"templates"`

	// legacyUnits zijn systemd-units van een handmatige installatie die het
	// pakket vervangt (alleen ingebouwd).
	legacyUnits []string
	// matchOverride: bij een ingebouwd pakket wijken de gekozen nodes af
	// van de standaard (alleen dan worden ze bewaard).
	matchOverride bool
	// macros: extra macro's op de hulphost; {param} wordt de waarde van een
	// parameter van het cluster, {nodes} het aantal nodes. Een macro met een
	// ontbrekende parameter wordt overgeslagen.
	macros map[string]string
	// confAlias: extra regels in de conf uit parameters, bv. APP_VIP = vip.
	confAlias map[string]string
}

// NodeTemplates zijn de templates die op de host van de nodes komen.
func (p Pack) NodeTemplates() []string {
	var out []string
	for _, t := range p.Templates {
		if !slices.Contains(p.ClusterTemplates, t) {
			out = append(out, t)
		}
	}
	return out
}

// TemplateHash verandert als de template opnieuw geïmporteerd moet worden.
func (p Pack) TemplateHash() string {
	if strings.TrimSpace(p.TemplateYAML) == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(p.TemplateYAML))
	return hex.EncodeToString(sum[:])[:16]
}

// AgentFiles zijn de bestanden voor de nodes van het pakket.
func (p Pack) AgentFiles() []File {
	var out []File
	for _, f := range p.Files {
		if f.Target == TargetScripts {
			out = append(out, f)
		}
	}
	return out
}

// ServerFiles zijn de bestanden voor de Zabbix-server.
func (p Pack) ServerFiles() []File {
	var out []File
	for _, f := range p.Files {
		if f.Target == TargetExternal || f.Target == TargetAlert {
			out = append(out, f)
		}
	}
	return out
}

// FieldError: ongeldige invoer.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

var (
	keyRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,39}$`)
	fileRe  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,79}$`)
	confRe  = regexp.MustCompile(`^[A-Z_][A-Z0-9_]{0,63}=[^\n\r'` + "`" + `$\\]*$`)
	upRe    = regexp.MustCompile(`^UserParameter=[A-Za-z0-9_.\-\[\]*,]+,.+$`)
	upKeyRe = regexp.MustCompile(`^UserParameter=([^,\[]+)`)
	nameRe  = regexp.MustCompile(`^[^\n\r]{1,255}$`)
)

// Grenzen.
const (
	MaxYAML  = 4 << 20
	MaxFile  = 1 << 20
	MaxFiles = 30
)

var uuidLineRe = regexp.MustCompile(`(?m)^(\s*-?\s*uuid:\s*['"]?)([0-9A-Fa-f]{32})(['"]?\s*)$`)

// ValidUUIDv4 zegt of s een uuid is zoals Zabbix (7.0+) ze bij import
// eist: 32 hex-tekens, versie 4 en variant 8/9/a/b.
func ValidUUIDv4(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return s[12] == '4' && strings.ContainsRune("89ab", rune(s[16]))
}

// FixUUIDs maakt van elke uuid in een export een geldige UUIDv4 (kleine
// letters, versie-nibble 4, variant 8-b). Een geldige blijft ongewijzigd en
// de omzetting is vast, zodat een volgende import dezelfde uuid geeft en
// Zabbix de template bijwerkt in plaats van een tweede aan te maken.
func FixUUIDs(src string) string {
	return uuidLineRe.ReplaceAllStringFunc(src, func(line string) string {
		m := uuidLineRe.FindStringSubmatch(line)
		u := strings.ToLower(m[2])
		if ValidUUIDv4(u) {
			return m[1] + u + m[3]
		}
		v := "89ab"[strings.IndexByte("0123456789abcdef", u[16])%4]
		return m[1] + u[:12] + "4" + u[13:16] + string(v) + u[17:] + m[3]
	})
}

// ParseTemplates leest de namen van de templates uit een export van Zabbix.
func ParseTemplates(src string) ([]string, error) {
	var doc struct {
		Export struct {
			Templates []struct {
				Template string `yaml:"template"`
			} `yaml:"templates"`
		} `yaml:"zabbix_export"`
	}
	if err := yaml.NewDecoder(bytes.NewReader([]byte(src))).Decode(&doc); err != nil {
		return nil, fmt.Errorf("de template is geen geldige yaml: %v", err)
	}
	var out []string
	for _, t := range doc.Export.Templates {
		if t.Template != "" {
			out = append(out, t.Template)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("geen templates gevonden (verwacht een export van Zabbix met zabbix_export.templates)")
	}
	return out, nil
}

// UserParamKeys geeft de sleutels uit de UserParameter-regels.
func UserParamKeys(up string) []string {
	var out []string
	for _, l := range strings.Split(up, "\n") {
		if m := upKeyRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			out = append(out, m[1])
		}
	}
	return out
}

// Normalize maakt de invoer netjes en controleert ze; Templates wordt
// opnieuw afgeleid.
func (p *Pack) Normalize() error {
	p.Key = strings.TrimSpace(p.Key)
	p.Name = strings.TrimSpace(p.Name)
	p.HostGroup = strings.TrimSpace(p.HostGroup)
	if !keyRe.MatchString(p.Key) {
		return &FieldError{"sleutel: 2 tot 40 kleine letters, cijfers of -"}
	}
	if p.Name == "" {
		p.Name = p.Key
	}
	if !nameRe.MatchString(p.Name) || (p.HostGroup != "" && !nameRe.MatchString(p.HostGroup)) {
		return &FieldError{"naam en hostgroep: hoogstens 255 tekens op één regel"}
	}
	if len(p.TemplateYAML) > MaxYAML {
		return &FieldError{"de template is te groot (hoogstens 4 MB)"}
	}
	p.Templates = nil
	if strings.TrimSpace(p.TemplateYAML) != "" {
		ts, err := ParseTemplates(p.TemplateYAML)
		if err != nil {
			return &FieldError{err.Error()}
		}
		p.Templates = ts
	}
	var cts []string
	for _, c := range p.ClusterTemplates {
		if c = strings.TrimSpace(c); c == "" || slices.Contains(cts, c) {
			continue
		}
		if !slices.Contains(p.Templates, c) {
			return &FieldError{fmt.Sprintf("clustertemplate %q staat niet in de yaml", c)}
		}
		cts = append(cts, c)
	}
	p.ClusterTemplates = cts
	var ups []string
	for _, l := range strings.Split(strings.ReplaceAll(p.UserParams, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "" || strings.HasPrefix(l, "#"):
		case upRe.MatchString(l):
		default:
			return &FieldError{fmt.Sprintf("UserParameters: alleen regels UserParameter=sleutel,commando of # commentaar (niet: %.60s)", l)}
		}
		ups = append(ups, l)
	}
	p.UserParams = strings.TrimSpace(strings.Join(ups, "\n"))
	var conf []string
	for _, l := range strings.Split(strings.ReplaceAll(p.Conf, "\r", ""), "\n") {
		l = strings.TrimSpace(l)
		switch {
		case l == "" || strings.HasPrefix(l, "#"):
			continue
		case !confRe.MatchString(l):
			return &FieldError{fmt.Sprintf("variabelen: regels SLEUTEL=waarde in hoofdletters, zonder ' ` $ of \\ (niet: %.60s)", l)}
		}
		conf = append(conf, l)
	}
	p.Conf = strings.Join(conf, "\n")
	if len(p.Files) > MaxFiles {
		return &FieldError{fmt.Sprintf("hoogstens %d bestanden", MaxFiles)}
	}
	seen := map[string]bool{}
	for i := range p.Files {
		f := &p.Files[i]
		f.Name = strings.TrimSpace(f.Name)
		if f.Target == "" {
			f.Target = TargetScripts
		}
		switch {
		case !fileRe.MatchString(f.Name):
			return &FieldError{fmt.Sprintf("bestandsnaam %q: letters, cijfers, . _ - (geen map)", f.Name)}
		case f.Target != TargetScripts && f.Target != TargetExternal && f.Target != TargetAlert:
			return &FieldError{"doel van een bestand: scripts, externalscripts of alertscripts"}
		case len(f.Content) > MaxFile:
			return &FieldError{f.Name + ": hoogstens 1 MB"}
		case seen[f.Target+"/"+f.Name]:
			return &FieldError{f.Name + " staat er twee keer in"}
		}
		f.Content = strings.ReplaceAll(f.Content, "\r\n", "\n")
		seen[f.Target+"/"+f.Name] = true
	}
	p.Collector = strings.TrimSpace(p.Collector)
	if p.Collector != "" && !seen[TargetScripts+"/"+p.Collector] {
		return &FieldError{"de collector moet een van de bestanden met doel scripts zijn"}
	}
	if p.CollectEvery == 0 {
		p.CollectEvery = 30
	}
	if p.CollectEvery < 10 || p.CollectEvery > 3600 {
		return &FieldError{"collector: elke 10 tot 3600 seconden"}
	}
	var mts []string
	for _, t := range p.MatchTemplates {
		if t = strings.TrimSpace(t); t != "" && !slices.Contains(mts, t) {
			mts = append(mts, t)
		}
	}
	sort.Strings(mts)
	p.MatchTemplates = mts
	if p.MatchClusters == nil {
		p.MatchClusters = []uuid.UUID{}
	}
	if p.Files == nil {
		p.Files = []File{}
	}
	if p.ClusterTemplates == nil {
		p.ClusterTemplates = []string{}
	}
	if p.MatchTemplates == nil {
		p.MatchTemplates = []string{}
	}
	return nil
}

func mustRead(name string) string {
	b, err := builtinFS.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// Builtin zijn de ingebouwde pakketten.
func Builtin() []Pack {
	cf := Pack{
		Key: "clusterforge", Name: "ClusterForge zelf (HA)", Builtin: true, Enabled: true,
		Description: "Bewaking van het eigen ClusterForge-cluster: server, VIP's, keepalived, Patroni/PostgreSQL, etcd, " +
			"standby, schijf, certificaat en een hulphost met de clusterblik. Collector in Python (elke 30 s).",
		TemplateYAML:     mustRead("builtin/clusterforge/template.yaml"),
		ClusterTemplates: []string{"ClusterForge cluster"},
		UserParams:       mustRead("builtin/clusterforge/userparameter_clusterforge.conf"),
		Files: []File{{Name: "clusterforge-zbx-collect.py", Target: TargetScripts,
			Content: mustRead("builtin/clusterforge/clusterforge-zbx-collect.py")}},
		Collector: "clusterforge-zbx-collect.py", CollectEvery: 30,
		MatchTemplates: []string{"clusterforge"},
		HostGroup:      "ClusterForge",
		legacyUnits:    []string{"clusterforge-zbx.timer", "clusterforge-zbx.service"},
		macros: map[string]string{"{$CF.APP.VIP}": "{vip}", "{$CF.DB.VIP}": "{db_vip}",
			"{$CF.URL}": "http://{vip}:8080"},
		confAlias: map[string]string{"APP_VIP": "vip", "DB_VIP": "db_vip"},
	}
	hp := appPack("homepage", "Homepage", "HP", "Homepage",
		"Bewaking van het Homepage-cluster: API, worker, health, VIP's, keepalived, Patroni/PostgreSQL, "+
			"geheugen en een hulphost met de clusterblik. Collector in Python (elke 30 s).")
	vx := appPack("vaultx", "Vault-X", "VX", "Vault-X",
		"Bewaking van het Vault-X-cluster: API, health (DB, migraties), back-up, VIP's, keepalived, "+
			"Patroni/PostgreSQL en een hulphost met de clusterblik. Collector in Python (elke 30 s).")
	ct := appPack("cssthema", "cssthema", "CT", "cssthema",
		"Bewaking van het cssthema-cluster: API, /readyz (DB, Redis), worker, back-up, VIP's, keepalived, "+
			"Patroni/PostgreSQL en een hulphost met de clusterblik. Collector in Python (elke 30 s).")
	av := Pack{
		Key: "aiverslag", Name: "aiverslag", Builtin: true, Enabled: true,
		Description: "Bewaking van aiverslag (CT 151): web, meldwachter, Ollama, periodieke taken, GPU, schijf en geheugen. " +
			"Geen cluster: kies onder Instellen de cluster van die node.",
		TemplateYAML: mustRead("builtin/aiverslag/template.yaml"),
		UserParams:   mustRead("builtin/aiverslag/userparameter_aiverslag.conf"),
		Files: []File{{Name: "aiverslag-zbx-collect.py", Target: TargetScripts,
			Content: mustRead("builtin/aiverslag/aiverslag-zbx-collect.py")}},
		Collector: "aiverslag-zbx-collect.py", CollectEvery: 30,
		legacyUnits: []string{"aiverslag-zbx.timer", "aiverslag-zbx.service"},
	}
	md := appPack("media", "Media platform", "MD", "Media",
		"Bewaking van het mediaplatform: SeaweedFS, platform-stack, weed mount, etcd, ClamAV, qBittorrent, GPU-containers, "+
			"back-up, VIP's, keepalived, Patroni/PostgreSQL en een hulphost met de clusterblik. Collector in Python (elke 30 s).")
	md.MatchTemplates = []string{"media-platform"}
	// Het platform dumpt de database alleen voor een herstart of een nieuwe
	// versie (platform-ctl.sh db-backup), niet elke nacht: 26 u zou altijd
	// alarm geven. 8 dagen tot er een nachtelijke dump is.
	md.macros["{$MD.BACKUP.MAXAGE}"] = "691200"
	return []Pack{cf, hp, vx, ct, av, md}
}

// appPack bouwt een ingebouwd pakket voor een app-cluster met de vaste
// indeling van de eigen templates: builtin/<key>/{template.yaml,
// userparameter_<key>.conf,<key>-zbx-collect.py}, templates "<Naam> node by
// Zabbix agent" en "<Naam> cluster", macro's {$<PRE>.*} en hostgroep <groep>
// (die gebruiken de berekende items van de clustertemplate).
func appPack(key, name, prefix, group, desc string) Pack {
	collector := key + "-zbx-collect.py"
	return Pack{
		Key: key, Name: name, Builtin: true, Enabled: true, Description: desc,
		TemplateYAML:     mustRead("builtin/" + key + "/template.yaml"),
		ClusterTemplates: []string{name + " cluster"},
		UserParams:       mustRead("builtin/" + key + "/userparameter_" + key + ".conf"),
		Files: []File{{Name: collector, Target: TargetScripts,
			Content: mustRead("builtin/" + key + "/" + collector)}},
		Collector: collector, CollectEvery: 30,
		MatchTemplates: []string{key},
		HostGroup:      group,
		legacyUnits:    []string{key + "-zbx.timer", key + "-zbx.service"},
		macros: map[string]string{
			"{$" + prefix + ".APP.VIP}": "{vip}", "{$" + prefix + ".DB.VIP}": "{db_vip}",
			"{$" + prefix + ".URL}": "http://{vip}", "{$" + prefix + ".NODES.MIN}": "{nodes}",
		},
		confAlias: map[string]string{"APP_VIP": "vip", "DB_VIP": "db_vip"},
	}
}

// hasMatch: er is gekozen op welke nodes het pakket komt.
func (p Pack) hasMatch() bool {
	return p.MatchAll || len(p.MatchTemplates) > 0 || len(p.MatchClusters) > 0
}

// builtinPack geeft het ingebouwde pakket met key.
func builtinPack(key string) (Pack, bool) {
	for _, p := range Builtin() {
		if p.Key == key {
			return p, true
		}
	}
	return Pack{}, false
}

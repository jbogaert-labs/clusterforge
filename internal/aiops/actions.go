package aiops

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/assistant"
)

// Acties: wat de AI mag voorstellen. Elke actie is een vaste aanroep van de
// gewone API van ClusterForge (dezelfde als de knop in de webinterface).
// De AI voert niets uit: een voorstel komt in ai_actions en gebeurt pas als
// een beheerder het bevestigt, met zijn eigen sessie en rechten en met de
// controles van die knop (op prod de slug overtikken, tweestapsverificatie).
// Wat hier niet staat, kan de AI niet voorstellen.

// Risico's van een actie.
const (
	RiskLow    = "laag"
	RiskMedium = "middel"
	RiskHigh   = "hoog"
)

// Param is een parameter van een actie of tool.
type Param struct {
	Name        string
	Type        string // string, boolean, integer
	Description string
	Enum        []string
	Required    bool
}

// ActionSpec is een actie die de AI mag voorstellen.
type ActionSpec struct {
	Name        string
	Label       string
	Description string
	Risk        string
	Params      []Param
	// Route is het pad van de API (sjabloon) waarmee de actie gebeurt; een
	// plugin die uit staat, haalt de actie weg (zie Service.Available).
	Route string
	// ConfirmFields zijn de velden van de body voor een bevestiging die de
	// knop vraagt (confirm: de slug van een prodcluster; password en
	// totp_code). De webinterface vult ze bij het bevestigen.
	ConfirmFields []string
	// Commands: alleen als de instelling "AI mag commando's voorstellen"
	// aan staat.
	Commands bool
	// Vangrails (Jonas 13/12, zie guard.go). Disruptive: de actie kan een
	// dienst op een clusterlid even stilleggen; dan nooit als een ander lid
	// van het cluster niet gezond is of er al een fix van de AI loopt, en
	// eerst een snapshot. Rolling: de knop zelf werkt het cluster lid per
	// lid af (en neemt zelf een snapshot), dus een heel cluster mag.
	// Lockout: firewall of SSH; de AI stelt dat nooit voor.
	Disruptive bool
	Rolling    bool
	Lockout    bool
	// OwnBackup: de knop neemt zelf een snapshot vooraf (updates).
	OwnBackup bool
	// Repairs: de actie herstelt juist leden die niet gezond zijn (het
	// herstelplan van Zelfherstel); dan geldt "andere leden gezond" niet.
	Repairs bool
	Build   func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error)
}

// Call is de aanroep van een actie.
type Call struct {
	Method string
	Path   string
	// Body is nil voor een aanroep zonder body.
	Body  map[string]any
	Title string
}

// Target is een cluster of node zoals de AI het noemde.
type Target struct {
	ID          uuid.UUID
	Name        string
	Slug        string
	Prod        bool
	ClusterName string
	// ProxmoxID en VMID: de VM of container achter een node.
	ProxmoxID *uuid.UUID
	VMID      int
}

// Resolver zoekt de namen van de AI op, met de rechten van de aanroeper.
// De HTTP-server levert hem.
type Resolver interface {
	Cluster(ctx context.Context, c assistant.Caller, name string) (Target, error)
	Node(ctx context.Context, c assistant.Caller, name string) (Target, error)
	// Heal geeft de sleutel en de hash van het herstelplan van de database
	// van een cluster.
	Heal(ctx context.Context, c assistant.Caller, cluster string) (key, hash string, err error)
}

// ArgError is een foute parameter van de AI; hij krijgt de zin te zien.
type ArgError struct{ Msg string }

func (e ArgError) Error() string { return e.Msg }

// Args zijn de parameters van een voorstel.
type Args map[string]any

func (a Args) Str(name string) string {
	switch v := a[name].(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	}
	return ""
}

func (a Args) Bool(name string) bool {
	switch v := a[name].(type) {
	case bool:
		return v
	case string:
		return v == "true" || v == "ja" || v == "aan"
	}
	return false
}

func (a Args) Int(name string) (int, bool) {
	switch v := a[name].(type) {
	case float64:
		return int(v), v == float64(int(v))
	case int:
		return v, true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(v))
		return n, err == nil
	}
	return 0, false
}

// need geeft een verplichte tekst, hoogstens max tekens.
func (a Args) need(name string, max int) (string, error) {
	v := a.Str(name)
	if v == "" {
		return "", ArgError{"parameter " + name + " ontbreekt"}
	}
	if utf8.RuneCountInString(v) > max {
		return "", ArgError{fmt.Sprintf("parameter %s is langer dan %d tekens", name, max)}
	}
	return v, nil
}

func (a Args) id(name string) (uuid.UUID, error) {
	v := a.Str(name)
	id, err := uuid.Parse(v)
	if err != nil {
		return uuid.Nil, ArgError{"parameter " + name + " is een id (uuid) uit de gegevens, niet " + strconv.Quote(v)}
	}
	return id, nil
}

func seg(s string) string { return url.PathEscape(s) }

func reasonOf(a Args) string {
	r := a.Str("reden")
	if utf8.RuneCountInString(r) > 200 {
		r = string([]rune(r)[:200])
	}
	return r
}

var (
	pNode    = Param{Name: "node", Type: "string", Description: "hostname of id van de node", Required: true}
	pCluster = Param{Name: "cluster", Type: "string", Description: "naam, slug of id van het cluster", Required: true}
	pReden   = Param{Name: "reden", Type: "string", Description: "korte reden, komt in het logboek"}
)

func optional(p Param) Param { p.Required = false; return p }

// nodeOrCluster leest node of cluster (een van beide).
func nodeOrCluster(ctx context.Context, r Resolver, c assistant.Caller, in Args) (*Target, *Target, error) {
	switch {
	case in.Str("node") != "":
		t, err := r.Node(ctx, c, in.Str("node"))
		if err != nil {
			return nil, nil, err
		}
		return &t, nil, nil
	case in.Str("cluster") != "":
		t, err := r.Cluster(ctx, c, in.Str("cluster"))
		if err != nil {
			return nil, nil, err
		}
		return nil, &t, nil
	}
	return nil, nil, ArgError{"geef node of cluster"}
}

func nodeAction(action, verb string) func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
	return func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
		n, err := r.Node(ctx, c, in.Str("node"))
		if err != nil {
			return Call{}, err
		}
		body := map[string]any{"action": action}
		if why := reasonOf(in); why != "" {
			body["reason"] = "AI: " + why
		}
		if action == "reboot" {
			body["drain"] = true
		}
		return Call{Method: "POST", Path: "/nodes/" + n.ID.String() + "/actions", Body: body, Title: "Node " + n.Name + " " + verb}, nil
	}
}

// Catalog is elke actie die de AI kan voorstellen.
var Catalog = []ActionSpec{
	{
		Name: "node_feiten_verversen", Label: "Facts van een node verversen", Risk: RiskLow, Route: "/nodes/{nodeId}/actions",
		Description: "De agent verzamelt de facts (OS, pakketten, schijven, diensten) van de node opnieuw.",
		Params:      []Param{pNode}, Build: nodeAction("refresh_facts", "facts verversen"),
	},
	{
		Name: "node_herstarten", Disruptive: true, Label: "Node herstarten", Risk: RiskHigh, Route: "/nodes/{nodeId}/actions",
		Description: "De node herstarten; de VIP's gaan eerst naar een andere node.",
		Params:      []Param{pNode, pReden}, Build: nodeAction("reboot", "herstarten"),
	},
	{
		Name: "node_onderhoud", Disruptive: true, Label: "Node in of uit onderhoud", Risk: RiskMedium, Route: "/nodes/{nodeId}/actions",
		Description: "Met aan=true gaat de node in onderhoud (geen alarmen, geen VIP); met aan=false komt hij terug.",
		Params:      []Param{pNode, {Name: "aan", Type: "boolean", Description: "true: in onderhoud, false: uit onderhoud", Required: true}, pReden},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			if in.Bool("aan") {
				return nodeAction("maintenance", "in onderhoud zetten")(ctx, r, c, in)
			}
			return nodeAction("activate", "uit onderhoud halen")(ctx, r, c, in)
		},
	},
	{
		Name: "vm_starten", Label: "VM of container van een node starten", Risk: RiskMedium, Route: "/proxmox/{proxmoxId}/vms/{vmid}/actions",
		Description: "De Proxmox-VM of -container achter een node die uit staat, starten.",
		Params:      []Param{pNode},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, err := r.Node(ctx, c, in.Str("node"))
			if err != nil {
				return Call{}, err
			}
			if n.ProxmoxID == nil || n.VMID == 0 {
				return Call{}, ArgError{"node " + n.Name + " heeft geen gekoppelde Proxmox-VM"}
			}
			return Call{Method: "POST", Path: fmt.Sprintf("/proxmox/%s/vms/%d/actions", n.ProxmoxID, n.VMID),
				Body: map[string]any{"action": "start"}, Title: fmt.Sprintf("VM %d van %s starten", n.VMID, n.Name)}, nil
		},
	},
	{
		Name: "agents_bijwerken", Label: "Agents bijwerken", Risk: RiskMedium, Route: "/agent-upgrades",
		Description: "De agent van een node, of alle verouderde agents van een cluster, bijwerken naar de versie van de server.",
		Params:      []Param{optional(pNode), optional(pCluster)},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, cl, err := nodeOrCluster(ctx, r, c, in)
			if err != nil {
				return Call{}, err
			}
			if n != nil {
				return Call{Method: "POST", Path: "/agent-upgrades", Body: map[string]any{"node_ids": []string{n.ID.String()}},
					Title: "Agent van " + n.Name + " bijwerken"}, nil
			}
			return Call{Method: "POST", Path: "/agent-upgrades", Body: map[string]any{"cluster_id": cl.ID.String()},
				Title: "Agents van " + cl.Name + " bijwerken"}, nil
		},
	},
	{
		Name: "taak_opnieuw", Disruptive: true, Rolling: true, Label: "Mislukte taak opnieuw", Risk: RiskMedium, Route: "/jobs/{jobId}/retry",
		Description: "Een mislukte uitrol opnieuw proberen vanaf de mislukte stap.",
		Params:      []Param{{Name: "taak", Type: "string", Description: "id van de taak", Required: true}},
		Build: func(_ context.Context, _ Resolver, _ assistant.Caller, in Args) (Call, error) {
			id, err := in.id("taak")
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/jobs/" + id.String() + "/retry", Title: "Taak " + id.String()[:8] + " opnieuw proberen"}, nil
		},
	},
	{
		Name: "taak_annuleren", Label: "Taak annuleren", Risk: RiskMedium, Route: "/jobs/{jobId}/cancel",
		Description: "Een wachtende of lopende taak annuleren.",
		Params:      []Param{{Name: "taak", Type: "string", Description: "id van de taak", Required: true}},
		Build: func(_ context.Context, _ Resolver, _ assistant.Caller, in Args) (Call, error) {
			id, err := in.id("taak")
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/jobs/" + id.String() + "/cancel", Title: "Taak " + id.String()[:8] + " annuleren"}, nil
		},
	},
	{
		Name: "drift_controleren", Label: "Drift nu controleren", Risk: RiskLow, Route: "/clusters/{clusterId}/drift/check",
		Description: "Nu nakijken of de nodes van een cluster (of één node) nog overeenkomen met de template.",
		Params:      []Param{optional(pNode), optional(pCluster)},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, cl, err := nodeOrCluster(ctx, r, c, in)
			if err != nil {
				return Call{}, err
			}
			if n != nil {
				return Call{Method: "POST", Path: "/nodes/" + n.ID.String() + "/drift/check", Title: "Drift van " + n.Name + " controleren"}, nil
			}
			return Call{Method: "POST", Path: "/clusters/" + cl.ID.String() + "/drift/check", Title: "Drift van " + cl.Name + " controleren"}, nil
		},
	},
	{
		Name: "database_herstellen", Disruptive: true, Rolling: true, Repairs: true, Label: "Database herstellen (Zelfherstel)", Risk: RiskHigh, Route: "/heal/run",
		Description: "Het herstelplan van Zelfherstel voor de database van een cluster uitvoeren (gestopte servers starten, Galera opnieuw beginnen).",
		Params:      []Param{pCluster}, ConfirmFields: []string{"confirm"},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			key, hash, err := r.Heal(ctx, c, in.Str("cluster"))
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/heal/run", Body: map[string]any{"key": key, "hash": hash},
				Title: "Database van " + in.Str("cluster") + " herstellen"}, nil
		},
	},
	{
		Name: "back_up_controleren", Label: "Back-up controleren", Risk: RiskLow, Route: "/nodes/{nodeId}/backups/verify",
		Description: "De nieuwste back-up van de VM van een node in een sandbox terugzetten en controleren.",
		Params:      []Param{pNode},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, err := r.Node(ctx, c, in.Str("node"))
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/nodes/" + n.ID.String() + "/backups/verify", Body: map[string]any{},
				Title: "Back-up van " + n.Name + " controleren"}, nil
		},
	},
	{
		Name: "schijf_meten", Label: "Schijfgebruik meten", Risk: RiskLow, Route: "/nodes/{nodeId}/disk/scan",
		Description: "Meten wat er ruimte inneemt op de schijf van een node.",
		Params:      []Param{pNode},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, err := r.Node(ctx, c, in.Str("node"))
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/nodes/" + n.ID.String() + "/disk/scan", Title: "Schijf van " + n.Name + " meten"}, nil
		},
	},
	{
		Name: "updates_installeren", Disruptive: true, Rolling: true, OwnBackup: true, Label: "Pakketupdates installeren", Risk: RiskHigh, Route: "/updates",
		Description: "apt-updates op een node of een heel cluster (eerst failover van het VIP, met snapshot vooraf); herstarten alleen met herstarten=true.",
		Params: []Param{optional(pNode), optional(pCluster),
			{Name: "herstarten", Type: "boolean", Description: "herstarten als de node erom vraagt"}},
		ConfirmFields: []string{"confirm"},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, cl, err := nodeOrCluster(ctx, r, c, in)
			if err != nil {
				return Call{}, err
			}
			body := map[string]any{"apt": map[string]any{}, "failover": true, "snapshot": true, "reboot": in.Bool("herstarten")}
			title := "Updates op "
			if n != nil {
				body["node_ids"] = []string{n.ID.String()}
				title += n.Name
			} else {
				body["cluster_id"] = cl.ID.String()
				title += cl.Name
			}
			if in.Bool("herstarten") {
				title += " (met herstart)"
			}
			return Call{Method: "POST", Path: "/updates", Body: body, Title: title}, nil
		},
	},
	{
		Name: "container_herstarten", Disruptive: true, Label: "Docker-container herstarten", Risk: RiskMedium, Route: "/docker/nodes/{nodeId}/calls",
		Description:   "Een Docker-container op een node herstarten.",
		Params:        []Param{pNode, {Name: "container", Type: "string", Description: "naam of id van de container", Required: true}},
		ConfirmFields: []string{"confirm"},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, err := r.Node(ctx, c, in.Str("node"))
			if err != nil {
				return Call{}, err
			}
			name, err := in.need("container", 128)
			if err != nil {
				return Call{}, err
			}
			if strings.ContainsAny(name, "/?#% ") {
				return Call{}, ArgError{"ongeldige naam van een container"}
			}
			title := "Container " + name + " op " + n.Name + " herstarten"
			return Call{Method: "POST", Path: "/docker/nodes/" + n.ID.String() + "/calls", Title: title, Body: map[string]any{
				"title": title, "calls": []map[string]any{{"method": "POST", "path": "/containers/" + seg(name) + "/restart", "title": title}},
			}}, nil
		},
	},
	{
		Name: "crowdsec_toepassen", Lockout: true, Label: "CrowdSec toepassen", Risk: RiskMedium, Route: "/crowdsec/nodes/{nodeId}/apply",
		Description: "Het plan van CrowdSec (collecties, bouncer) op een node nu toepassen.",
		Params:      []Param{pNode},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, err := r.Node(ctx, c, in.Str("node"))
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/crowdsec/nodes/" + n.ID.String() + "/apply", Body: map[string]any{},
				Title: "CrowdSec op " + n.Name + " toepassen"}, nil
		},
	},
	{
		Name: "firewall_toepassen", Lockout: true, Label: "Firewall toepassen", Risk: RiskMedium, Route: "/firewall/nodes/{nodeId}/apply",
		Description: "Het firewallplan (ufw) van een node toepassen, met terugdraaitimer.",
		Params:      []Param{pNode},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, err := r.Node(ctx, c, in.Str("node"))
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/firewall/nodes/" + n.ID.String() + "/apply", Title: "Firewall van " + n.Name + " toepassen"}, nil
		},
	},
	{
		Name: "firewall_verversen", Label: "Firewallstand ophalen", Risk: RiskLow, Route: "/firewall/nodes/{nodeId}/refresh",
		Description: "De stand van ufw op een node ophalen en het plan opnieuw uitrekenen.",
		Params:      []Param{pNode},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, err := r.Node(ctx, c, in.Str("node"))
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/firewall/nodes/" + n.ID.String() + "/refresh", Title: "Firewallstand van " + n.Name + " ophalen"}, nil
		},
	},
	{
		Name: "cronjob_starten", Label: "Cronjob nu uitvoeren", Risk: RiskMedium, Route: "/cron-jobs/{jobId}/run",
		Description:   "Een beheerde cronjob of bestandssync nu een keer uitvoeren.",
		Params:        []Param{{Name: "cronjob", Type: "string", Description: "id van de beheerde cronjob", Required: true}},
		ConfirmFields: []string{"confirm"},
		Build: func(_ context.Context, _ Resolver, _ assistant.Caller, in Args) (Call, error) {
			id, err := in.id("cronjob")
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/cron-jobs/" + id.String() + "/run", Body: map[string]any{}, Title: "Cronjob " + id.String()[:8] + " nu uitvoeren"}, nil
		},
	},
	{
		Name: "aandacht_wegzetten", Label: "Regel van Wat moet ik doen wegzetten", Risk: RiskLow, Route: "/attention/snoozes",
		Description: "Een regel van Wat moet ik doen 1 of 7 dagen wegzetten, met een reden (bijvoorbeeld als het bewust zo is).",
		Params: []Param{{Name: "regel", Type: "string", Description: "id van de regel uit Wat moet ik doen", Required: true},
			{Name: "dagen", Type: "integer", Description: "1 of 7", Enum: []string{"1", "7"}, Required: true}, {Name: "reden", Type: "string", Description: "waarom", Required: true}},
		Build: func(_ context.Context, _ Resolver, _ assistant.Caller, in Args) (Call, error) {
			id, err := in.need("regel", 200)
			if err != nil {
				return Call{}, err
			}
			days, _ := in.Int("dagen")
			if days != 1 && days != 7 {
				return Call{}, ArgError{"dagen is 1 of 7"}
			}
			why, err := in.need("reden", 190)
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/attention/snoozes", Body: map[string]any{"id": id, "days": days, "reason": "AI: " + why},
				Title: fmt.Sprintf("Regel %s %d dag(en) wegzetten", id, days)}, nil
		},
	},
	{
		Name: "incident_notitie", Label: "Notitie bij een incident", Risk: RiskLow, Route: "/incidents/{incidentId}/note",
		Description: "De notitie bij een incident zetten, bijvoorbeeld de analyse en wat er gedaan is.",
		Params: []Param{{Name: "incident", Type: "string", Description: "id van het incident", Required: true},
			{Name: "notitie", Type: "string", Description: "de tekst", Required: true}},
		Build: func(_ context.Context, _ Resolver, _ assistant.Caller, in Args) (Call, error) {
			id, err := in.id("incident")
			if err != nil {
				return Call{}, err
			}
			note, err := in.need("notitie", 4000)
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "PUT", Path: "/incidents/" + id.String() + "/note", Body: map[string]any{"note": note},
				Title: "Notitie bij incident " + id.String()[:8]}, nil
		},
	},
	{
		Name: "commando_uitvoeren", Disruptive: true, Label: "Shellcommando uitvoeren", Risk: RiskHigh, Route: "/commands/once", Commands: true,
		Description: "Een eenmalig shellcommando (bash, als root) op een node of alle nodes van een cluster; alleen voor diagnose of een kleine fix die niet met een andere actie kan.",
		Params: []Param{optional(pNode), optional(pCluster), {Name: "script", Type: "string", Description: "het commando", Required: true},
			{Name: "titel", Type: "string", Description: "korte titel"}},
		ConfirmFields: []string{"confirm"},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			n, cl, err := nodeOrCluster(ctx, r, c, in)
			if err != nil {
				return Call{}, err
			}
			script, err := in.need("script", 4000)
			if err != nil {
				return Call{}, err
			}
			title := in.Str("titel")
			if title == "" {
				title = "Commando van de AI"
			}
			if utf8.RuneCountInString(title) > 80 {
				title = string([]rune(title)[:80])
			}
			body := map[string]any{"name": "AI: " + title, "script": script, "timeout_seconds": 300}
			if n != nil {
				body["node_ids"] = []string{n.ID.String()}
				title += " op " + n.Name
			} else {
				body["cluster_id"] = cl.ID.String()
				title += " op " + cl.Name
			}
			return Call{Method: "POST", Path: "/commands/once", Body: body, Title: title}, nil
		},
	},
	{
		Name: "beveiliging_verversen", Label: "Kwetsbaarheden verversen", Risk: RiskLow, Route: "/security/refresh",
		Description: "De pakketlijsten (en de feeds) opnieuw ophalen voor de kwetsbaarheden, voor één node of alle nodes.",
		Params:      []Param{optional(pNode)},
		Build: func(ctx context.Context, r Resolver, c assistant.Caller, in Args) (Call, error) {
			body := map[string]any{"nodes": true}
			title := "Kwetsbaarheden van alle nodes verversen"
			if in.Str("node") != "" {
				n, err := r.Node(ctx, c, in.Str("node"))
				if err != nil {
					return Call{}, err
				}
				body["node_id"] = n.ID.String()
				title = "Kwetsbaarheden van " + n.Name + " verversen"
			} else {
				body["feeds"] = true
			}
			return Call{Method: "POST", Path: "/security/refresh", Body: body, Title: title}, nil
		},
	},
	{
		Name: "zabbix_bevestigen", Label: "Zabbix-probleem bevestigen", Risk: RiskLow, Route: "/zabbix/problems/{eventid}/acknowledge",
		Description: "Een probleem in Zabbix bevestigen (acknowledge) met een bericht; sluit het niet.",
		Params: []Param{{Name: "eventid", Type: "string", Description: "eventid van het probleem", Required: true},
			{Name: "bericht", Type: "string", Description: "het bericht", Required: true}},
		ConfirmFields: []string{"password", "totp_code"},
		Build: func(_ context.Context, _ Resolver, _ assistant.Caller, in Args) (Call, error) {
			ev := in.Str("eventid")
			if _, err := strconv.ParseUint(ev, 10, 64); err != nil {
				return Call{}, ArgError{"eventid is een getal uit Zabbix"}
			}
			msg, err := in.need("bericht", 500)
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/zabbix/problems/" + ev + "/acknowledge", Body: map[string]any{"message": "AI: " + msg, "close": false},
				Title: "Zabbix-probleem " + ev + " bevestigen"}, nil
		},
	},
	{
		Name: "failovertest_starten", Disruptive: true, Label: "Failovertest starten", Risk: RiskHigh, Route: "/failover-tests/{testId}/runs",
		Description:   "Een bestaande failovertest nu uitvoeren (legt bewust een dienst stil om de overname te meten).",
		Params:        []Param{{Name: "test", Type: "string", Description: "id van de failovertest", Required: true}},
		ConfirmFields: []string{"confirm"},
		Build: func(_ context.Context, _ Resolver, _ assistant.Caller, in Args) (Call, error) {
			id, err := in.id("test")
			if err != nil {
				return Call{}, err
			}
			return Call{Method: "POST", Path: "/failover-tests/" + id.String() + "/runs", Body: map[string]any{}, Title: "Failovertest " + id.String()[:8] + " starten"}, nil
		},
	},
	{
		Name: "cronjobs_verversen", Label: "Cronjobs opnieuw lezen", Risk: RiskLow, Route: "/cronjobs/refresh",
		Description: "De cronjobs van alle nodes meteen opnieuw lezen.",
		Build: func(context.Context, Resolver, assistant.Caller, Args) (Call, error) {
			return Call{Method: "POST", Path: "/cronjobs/refresh", Title: "Cronjobs opnieuw lezen"}, nil
		},
	},
	{
		Name: "zabbix_verversen", Label: "Zabbix nu lezen", Risk: RiskLow, Route: "/zabbix/refresh",
		Description: "Meteen een verzamelronde van Zabbix draaien.",
		Build: func(context.Context, Resolver, assistant.Caller, Args) (Call, error) {
			return Call{Method: "POST", Path: "/zabbix/refresh", Title: "Zabbix nu lezen"}, nil
		},
	},
	{
		Name: "publicatie_scannen", Label: "Publicatie scannen", Risk: RiskLow, Route: "/publish/scan",
		Description: "NPM, Authentik en de doelen nu lezen en een plan maken (verandert niets).",
		Build: func(context.Context, Resolver, assistant.Caller, Args) (Call, error) {
			return Call{Method: "POST", Path: "/publish/scan", Title: "Publicatie scannen"}, nil
		},
	},
}

// FindAction geeft de actie met die naam.
func FindAction(name string) (ActionSpec, bool) {
	i := slices.IndexFunc(Catalog, func(a ActionSpec) bool { return a.Name == name })
	if i < 0 {
		return ActionSpec{}, false
	}
	return Catalog[i], true
}

// checkArgs weigert onbekende of ontbrekende parameters.
func (a ActionSpec) checkArgs(in Args) error {
	for k := range in {
		if !slices.ContainsFunc(a.Params, func(p Param) bool { return p.Name == k }) {
			return ArgError{"onbekende parameter " + k + " voor " + a.Name}
		}
	}
	for _, p := range a.Params {
		if p.Required && in.Str(p.Name) == "" {
			if _, ok := in[p.Name].(bool); !ok {
				return ArgError{"parameter " + p.Name + " ontbreekt voor " + a.Name}
			}
		}
	}
	return nil
}

// errNotFound wordt door een Resolver gegeven voor een onbekende naam.
var errNotFound = errors.New("niet gevonden")

// ErrNotFound: een cluster, node, gesprek, scan of actie bestaat niet.
var ErrNotFound = errNotFound

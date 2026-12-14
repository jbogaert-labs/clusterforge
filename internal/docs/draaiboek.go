package docs

import (
	"slices"
	"strconv"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// Het draaiboek (fixlijst 29-11, punt 4) is één blad per cluster voor wie
// bij een storing moet ingrijpen: wat het is, herstarten, failover, waar de
// back-up staat en wat je doet bij de bekendste alarmen. Het komt uit wat
// ClusterForge al weet (specificatie, inventory, diensten, back-ups,
// failovertests, revisies) en uit het draaiboek van de template (Runbook in
// template.yaml), dus het houdt zichzelf bij. De uitgebreide stappen staan
// in de andere hoofdstukken; het draaiboek linkt ernaar.

// draaiboekRevisions is hoeveel revisies het draaiboek toont.
const draaiboekRevisions = 5

func draaiboek(c *Cluster, o Opts) string {
	d := &doc{}
	header(d, c, KindDraaiboek)
	d.p("Eén blad voor als er iets misgaat. ClusterForge schrijft het zelf uit de template, de specificatie, de back-ups en de revisies, en werkt het bij zodra daar iets verandert.")
	rb := c.runbook()

	// --- Wat het is ---
	d.h2("Wat het is")
	if c.Description != "" {
		d.p(esc(c.Description))
	}
	switch {
	case rb != nil && rb.About != "":
		d.p(esc(rb.About))
	case c.Template != nil && c.Template.Description != "":
		d.p(esc(c.Template.Description))
	}
	tpl := "geen: dit cluster komt niet uit een template"
	if t := c.Template; t != nil {
		tpl = esc(or(t.Title, t.Name)) + " (" + code(t.Name) + " " + esc(t.Version) + ")"
		if t.Latest != "" && t.Latest != t.Version {
			tpl += "; versie " + esc(t.Latest) + " is er ook"
		}
	}
	var vips []string
	for _, v := range c.VIPs {
		vips = append(vips, code(v.Address))
	}
	rev := ""
	if c.Revision > 0 {
		rev = revisionText(c)
	}
	d.facts([][2]string{
		{"Omgeving", envOf(c.Env)},
		{"Template", tpl},
		{"VIP", strings.Join(vips, ", ")},
		{"Revisie", rev},
	})
	if len(c.Nodes) > 0 {
		rows := make([][]string, 0, len(c.Nodes))
		for _, n := range c.Nodes {
			addr := ""
			if n.Address != "" {
				addr = code(n.Address)
			}
			where := "niet gekoppeld"
			if n.Guest != nil {
				where = guestText(n.Guest) + " (" + esc(n.Guest.Proxmox) + ")"
			}
			rows = append(rows, []string{"**" + esc(n.Hostname) + "**", esc(n.Role), addr, where})
		}
		d.table([]string{"Node", "Rol", "Adres", "Waar"}, rows)
	} else {
		d.p("Er staan nog geen nodes in dit cluster.")
	}
	var up, down []string
	for _, dp := range c.Deps {
		switch {
		case inCluster(c, dp.From) && !inCluster(c, dp.To):
			up = appendNew(up, endText(c, dp.To))
		case inCluster(c, dp.To) && !inCluster(c, dp.From):
			down = appendNew(down, endText(c, dp.From))
		}
	}
	if len(up) > 0 {
		d.p("**Heeft nodig:** " + strings.Join(up, ", ") + ". Ligt dat plat, dan helpt herstarten hier niet: begin daar.")
	}
	if len(down) > 0 {
		d.p("**Wie hiervan afhangt:** " + strings.Join(down, ", ") + ". Die merken een storing hier.")
	}

	// --- Herstarten ---
	d.h2("Herstarten")
	if rb != nil && rb.Restart != "" {
		d.p(esc(rb.Restart))
	}
	var rows [][]string
	for _, s := range c.Services {
		if s.Unit == "" {
			continue
		}
		on := "elke node waar hij draait"
		if s.On != "" {
			on = esc(s.On)
		}
		rows = append(rows, []string{"**" + esc(s.Name) + "**", on, code("systemctl restart " + s.Unit), code("journalctl -u " + s.Unit + " -n 200 --no-pager")})
	}
	if len(rows) > 0 {
		d.table([]string{"Dienst", "Waar", "Herstarten", "Logboek"}, rows)
	} else {
		d.p("ClusterForge kent geen diensten met een systemd-unit in dit cluster. Zet ze bij Afhankelijkheden, dan komen ze hier.")
	}
	d.p("Een hele node herstart je met **Herstarten** bij Beheer van de node: ClusterForge zet hem eerst in onderhoud" +
		map[bool]string{true: " en haalt de VIP's weg", false: ""}[len(c.VIPs) > 0] + ", wacht tot hij terug is en maakt hem weer actief (" +
		link("Runbooks", KindRunbooks+".md#een-node-herstarten") + ").")
	if len(c.Nodes) > 1 {
		steps := []string{"Herstart de nodes één voor één, nooit samen."}
		if len(c.VIPs) > 0 {
			steps = append(steps, "Begin bij de nodes zonder VIP; wie het VIP nu heeft, zie je bij het cluster. Die node komt als laatste.")
		}
		steps = append(steps, "Wacht na elke node tot het cluster weer gezond is voor je de volgende neemt.")
		d.p("Moet het hele cluster opnieuw starten:")
		d.steps(steps)
	}

	// --- Failover ---
	d.h2("Failover")
	if len(c.VIPs) == 0 {
		d.p("Dit cluster heeft geen VIP, dus niets neemt het werk vanzelf over. Valt een node uit, breng hem dan terug of zet hem terug uit de back-up.")
	}
	for _, v := range c.VIPs {
		d.p(vipText(c, v))
	}
	if rb != nil && rb.Failover != "" {
		d.p(esc(rb.Failover))
	}
	if len(c.VIPs) > 0 {
		d.p("Het VIP met de hand verplaatsen: zet de node die het heeft in **Onderhoud**; ClusterForge wacht tot een andere node het heeft (" +
			link("Runbooks", KindRunbooks+".md#het-vip-met-de-hand-verplaatsen") + ").")
	}
	if c.DB != nil && len(c.DB.Components) > 0 {
		d.p("De database op deze nodes schakelt zelf over; hoe je dat nakijkt of met de hand doet, staat in " + link("Database", KindDatabase+".md") + ".")
	}
	if len(c.Failover) == 0 {
		if len(c.VIPs) > 0 {
			d.p("Er is nog geen failovertest: maak er een bij het cluster met **Failover testen**, dan weet je dat het overnemen echt werkt.")
		}
	} else {
		var tests []string
		for _, t := range c.Failover {
			s := "**" + esc(t.Name) + "**: "
			if r := t.Last; r != nil {
				s += or(resultText[r.Result], r.Result) + " op " + o.dateText(r.At)
				if m := measuredText(r); m != "" {
					s += " (" + m + ")"
				}
			} else {
				s += "nog niet gedraaid"
			}
			tests = append(tests, s)
		}
		d.p("Laatste failovertests:")
		d.bullets(tests)
	}

	// --- Back-up ---
	d.h2("Back-up")
	pol := "Een back-up van een VM mag hoogstens " + plural(c.Backup.MaxAgeHours, "uur", "uur") + " oud zijn."
	if c.Backup.MaxAgeHours <= 0 {
		pol = ""
	}
	d.p(pol)
	rows = nil
	for _, n := range c.Nodes {
		host := "**" + esc(n.Hostname) + "**"
		switch {
		case n.Guest == nil:
			rows = append(rows, []string{host, "niet gekoppeld aan Proxmox, dus geen back-up bekend", "", ""})
		case n.Backup == nil || n.Backup.Volid == "":
			rows = append(rows, []string{host, "geen back-up van " + guestText(n.Guest), "", "ontbreekt"})
		default:
			b := n.Backup
			rows = append(rows, []string{host, code(b.Volid), o.timeText(b.Time), or(freshnessText[b.Freshness], b.Freshness)})
		}
	}
	if len(rows) > 0 {
		d.table([]string{"Node", "Nieuwste back-up", "Van", "Stand"}, rows)
	}
	var extra []string
	if c.DB != nil {
		for _, cp := range c.DB.Components {
			if cp.BackupOn {
				extra = append(extra, "Dumps van "+esc(or(cp.Title, cp.Engine))+": elke nacht om "+esc(cp.BackupAt)+", "+plural(cp.KeepDays, "dag", "dagen")+" bewaard, in "+code(dumpDir)+" ("+link("Database", KindDatabase+".md")+").")
			} else {
				extra = append(extra, "Dumps van "+esc(or(cp.Title, cp.Engine))+" staan uit.")
			}
		}
	}
	for _, m := range c.Cron.Managed {
		if m.Sync == nil {
			continue
		}
		to := "de andere nodes"
		if m.Sync.ToCluster != "" {
			to = "cluster " + esc(m.Sync.ToCluster)
		}
		s := "Sync **" + esc(m.Name) + "**: " + code(m.Sync.Source) + " naar " + to
		if m.Sync.Target != "" && m.Sync.Target != m.Sync.Source {
			s += " (" + code(m.Sync.Target) + ")"
		}
		s += ", " + esc(or(m.Describe, m.Schedule))
		if !m.Enabled {
			s += ", staat uit"
		}
		extra = append(extra, s+".")
	}
	d.bullets(extra)
	if rb != nil && rb.Backup != "" {
		d.p(esc(rb.Backup))
	}
	d.p("Terugzetten, met de commando's per node: " + link("Runbooks", KindRunbooks+".md#terugzetten-uit-back-up") + ".")

	// --- Terugdraaien na een update (backlog 305) ---
	if rb != nil && rb.PreUpdate != "" {
		d.h2("Terugdraaien na een update")
		d.p("Vóór een nieuwe versie: " + esc(rb.PreUpdate))
		steps := []string{
			"Kijk bij Taken naar de mislukte Toepassen: de uitrol stopt op de eerste node die niet gezond terugkomt, de nodes daarna draaien nog de vorige versie.",
			"Zet **Versie** terug op de vorige waarde (Specificatie wijzigen) en kies Toepassen.",
		}
		var back []string
		for _, cmd := range rb.Commands {
			t := strings.ToLower(cmd.Title)
			if strings.Contains(t, "terugzetten") || strings.Contains(t, "vóór een update") || strings.Contains(t, "stoppen (alle") || strings.Contains(t, "starten (alle") {
				back = append(back, "**"+esc(cmd.Title)+"**")
			}
		}
		if len(back) > 0 {
			steps = append(steps, "Migreerde de database al naar de nieuwe versie, gebruik dan de commando's hieronder: "+strings.Join(back, ", ")+".")
		}
		steps = append(steps, "Helpt dat niet: de snapshot van vóór Toepassen terugzetten bij Updates → Snapshots (alleen die node, alles sindsdien op die node is weg).")
		d.bullets(steps)
	}

	// --- Commando's ---
	if rb != nil && len(rb.Commands) > 0 {
		d.h2("Handige commando's")
		for _, cmd := range rb.Commands {
			d.p("**" + esc(cmd.Title) + "** " + onText(c, cmd.On))
			d.code("sh", cmd.Run)
		}
	}

	// --- Alarmen ---
	d.h2("Alarmen")
	d.p("De bekendste meldingen voor dit cluster, met wat je doet. Kijk ook bij " + link("Wat recent veranderde", KindDraaiboek+".md#wat-recent-veranderde") + ": een storing volgt vaak op een wijziging.")
	for _, a := range alarms(c, rb) {
		d.h3(a.title)
		d.p(a.do)
		if a.run != "" {
			d.code("sh", a.run)
		}
	}

	// --- Revisies ---
	d.h2("Wat recent veranderde")
	for _, n := range c.Notes {
		d.p(esc(n))
	}
	if len(c.Revisions) == 0 {
		d.p("Er zijn nog geen revisies.")
		return d.String()
	}
	rows = nil
	for i, r := range c.Revisions {
		if i >= draaiboekRevisions {
			break
		}
		var changes []string
		for _, ch := range r.Changes {
			changes = append(changes, esc(ch.Label)+": "+changeText(ch))
		}
		what := strings.Join(changes, "; ")
		if what == "" && r.Template != "" {
			what = esc(r.Template)
		}
		src := or(revisionSources[r.Source], r.Source)
		if r.Commit != "" {
			src += ", commit " + code(shortSha(r.Commit))
		}
		rows = append(rows, []string{strconv.Itoa(r.Revision), o.timeText(r.At), src, what})
	}
	d.table([]string{"Revisie", "Wanneer", "Bron", "Wat veranderde"}, rows)
	if more := len(c.Revisions) - draaiboekRevisions + c.OlderRevisions; more > 0 {
		d.p("Oudere revisies staan in " + link("Configuratie", KindConfiguration+".md#revisies") + ".")
	}
	return d.String()
}

// runbook is het draaiboek van de template van het cluster; nil zonder.
func (c *Cluster) runbook() *templates.Runbook {
	if c.Template == nil {
		return nil
	}
	return c.Template.Runbook
}

func onText(c *Cluster, on string) string {
	switch on {
	case "vip":
		if len(c.VIPs) > 0 {
			return "(op de node met het VIP " + code(c.VIPs[0].Address) + ")"
		}
		return "(op de node met het VIP)"
	case "all":
		return "(op elke node)"
	}
	return "(op een node)"
}

type alarm struct{ title, do, run string }

// alarms zijn de alarmen van de template, dan die van ClusterForge die bij
// dit cluster kunnen.
func alarms(c *Cluster, rb *templates.Runbook) []alarm {
	var out []alarm
	if rb != nil {
		for _, a := range rb.Alarms {
			out = append(out, alarm{esc(a.Alarm), esc(a.Do), a.Run})
		}
		// Backlog 322: een app-recept met een back-up vóór een nieuwe
		// versie controleert na de herstart of die versie gezond draait.
		if rb.PreUpdate != "" {
			run := ""
			for _, cmd := range rb.Commands {
				if strings.Contains(strings.ToLower(cmd.Title), "stand van deze node") {
					run = cmd.Run
					break
				}
			}
			out = append(out, alarm{"Toepassen mislukt: de nieuwe versie start niet gezond",
				"De uitrol stopt op de eerste node die na de herstart niet gezond terugkomt; de stap in de taak toont de laatste logregels. " +
					"De nodes daarna draaien nog de vorige versie, dus de app blijft meestal bereikbaar via het VIP. " +
					"Lees de logregels, kijk met Stand van deze node of de node de juiste commit of het juiste image draait, en volg Terugdraaien na een update hierboven als de nieuwe versie niet wil. " +
					"Wat elke regel betekent, staat in de handleiding van ClusterForge: docs/recepten-bijwerken.md, Na de herstart.",
				run})
		}
	}
	firstUnit := ""
	var units []string
	for _, s := range c.Services {
		if s.Unit != "" && !slices.Contains(units, s.Unit) {
			units = append(units, s.Unit)
		}
	}
	if len(units) > 0 {
		firstUnit = units[0]
	}
	vip := len(c.VIPs) > 0

	down := "Open het cluster: bovenaan staat welke node of dienst faalt. Begin bij de node die offline is of rood staat, en kijk in het logboek van de dienst."
	if vip {
		down += " Werkt het VIP nog maar de app niet, herstart dan de dienst op de node met het VIP; neemt geen node het VIP, kijk dan of keepalived draait."
	}
	out = append(out, alarm{"Cluster ligt plat of werkt met minder reserve", down, ""})

	if vip {
		run := ""
		if v := c.VIPs[0]; v.Interface != "" {
			run = "ip -brief address show dev " + v.Interface + " | grep -F " + v.Address
		}
		out = append(out, alarm{"Split-brain: het VIP staat op meer dan één node",
			"Twee nodes denken allebei dat zij het VIP hebben, meestal omdat ze elkaar niet zien (netwerk, VLAN, firewall op VRRP). Kijk op elke node of hij het adres heeft. Herstart keepalived op de node die het niet hoort te hebben, en zoek daarna waarom de VRRP-berichten niet aankomen.",
			run})
	}

	if len(units) > 0 {
		var list []string
		for _, u := range units {
			list = append(list, code(u))
		}
		out = append(out, alarm{"Een dienst is gefaald, crasht of draait niet",
			"Het gaat om " + strings.Join(list, ", ") + ". Lees eerst het logboek: de laatste regels zeggen meestal waarom. Herstart daarna de dienst (zie Herstarten). " +
				"Draait de app alleen op de node met het VIP, dan is een gestopte dienst op een andere node normaal.",
			"journalctl -u " + firstUnit + " -n 200 --no-pager\nsystemctl restart " + firstUnit})
	}

	agents := false
	for _, n := range c.Nodes {
		agents = agents || n.HasAgent
	}
	if agents {
		out = append(out, alarm{"Agent antwoordt niet",
			"ClusterForge hoort de node niet meer. Staat hij aan (Proxmox)? Werkt het netwerk? Op de node zelf zie je met het commando hieronder of de agent draait. Zet je een node bewust uit, zet hem dan eerst in onderhoud.",
			"systemctl status cf-agent --no-pager\njournalctl -u cf-agent -n 100 --no-pager"})
	}

	if c.Template != nil {
		out = append(out, alarm{"Afwijking (drift) van de gewenste staat",
			"Iets op de node verschilt van wat de template zegt. Open de node bij Afwijkingen: zet de gewenste staat terug met **Herstellen**, of aanvaard de nieuwe. " +
				"Pas je zelf een parameter aan, gebruik dan **Toepassen** bij het cluster, zodat de nodes de nieuwe revisie krijgen.", ""})
	}

	if len(c.Nodes) > 0 {
		age := "te oud"
		if c.Backup.MaxAgeHours > 0 {
			age = "ouder dan " + plural(c.Backup.MaxAgeHours, "uur", "uur")
		}
		out = append(out, alarm{"Back-up ontbreekt of is " + age,
			"Kijk in Proxmox of de back-upjob van de VM liep en of de storage van de back-ups vol of offline is. Start eventueel met de hand een back-up van de VM. Bij Back-ups zie je per node de nieuwste.", ""})
		out = append(out, alarm{"Schijf (bijna) vol",
			"Open de node bij Schijfruimte en laat meten wat ruimte inneemt; daarna maak je met één knop veilig ruimte vrij. Lukt dat niet genoeg, maak de schijf groter in Proxmox. Een volle schijf laat databases en diensten vastlopen.",
			"df -h /\njournalctl --disk-usage"})
	}

	if len(c.Failover) > 0 {
		out = append(out, alarm{"Failovertest mislukt",
			"Open de test bij het cluster: de tijdlijn zegt welke stap faalde (geen overname, te traag, geen failback). Kijk dan of keepalived op elke node draait en of de check van keepalived op de standby slaagt.", ""})
	}

	if c.DB != nil && (len(c.DB.Components) > 0 || len(c.DB.Servers) > 0) {
		out = append(out, alarm{"Database niet gezond",
			"Wat je doet bij een Galera- of Patroni-cluster dat niet gezond is (geen primary, een node uit sync, na een volledige uitval), staat in " + link("Database", KindDatabase+".md") + ".", ""})
	}

	if c.Kube != nil {
		out = append(out, alarm{"Kubernetes-node NotReady",
			"Kijk of k3s draait op die node en lees zijn logboek. Een worker vervangen of een etcd-snapshot terugzetten staat in " + link("Kubernetes", KindKubernetes+".md") + ".",
			"journalctl -u k3s -u k3s-agent -n 200 --no-pager"})
	}
	return out
}

// Step is een herstelstap uit het draaiboek die je met een knop uitvoert
// (backlog 1): een commando van de template of een standaardstap van
// ClusterForge. De knop toont het script en vraagt altijd bevestiging; het
// draait als eenmalig commando met live uitvoer in de taak.
type Step struct {
	// Key is stabiel zolang titel en script gelijk blijven.
	Key     string
	Section string
	Title   string
	Script  string
	// On is vip (de node met het VIP), all (elke node) of leeg (een node
	// naar keuze).
	On string
}

// Steps geeft de herstelstappen van een cluster, in de volgorde van het
// draaiboek: eerst die van de template, dan de standaardstappen.
func Steps(c *Cluster) []Step {
	var out []Step
	seen := map[string]bool{}
	add := func(section, title, script, on string) {
		script = strings.TrimSpace(script)
		if script == "" {
			return
		}
		k := Hash(section + "\x00" + title + "\x00" + script)[:16]
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, Step{Key: k, Section: section, Title: title, Script: script, On: on})
	}
	if rb := c.runbook(); rb != nil {
		for _, cmd := range rb.Commands {
			add("Handige commando's", cmd.Title, cmd.Run, cmd.On)
		}
		for _, a := range rb.Alarms {
			add("Alarmen", a.Alarm, a.Run, "")
		}
	}
	var units []string
	for _, s := range c.Services {
		if s.Unit != "" && !slices.Contains(units, s.Unit) {
			units = append(units, s.Unit)
		}
	}
	for _, u := range units {
		add("Diensten", "Logboek van "+u+" lezen", "journalctl -u "+u+" -n 200 --no-pager", "")
		add("Diensten", u+" herstarten", "systemctl restart "+u+"\nsystemctl --no-pager --lines=20 status "+u, "")
	}
	if len(c.VIPs) > 0 {
		v := c.VIPs[0]
		if v.Interface != "" {
			add("VIP", "Kijken welke node het VIP "+v.Address+" heeft", "ip -brief address show dev "+v.Interface+" | grep -F "+v.Address+" || echo 'VIP niet op deze node'", "all")
		}
		add("VIP", "keepalived herstarten", "systemctl restart keepalived\nsystemctl --no-pager --lines=20 status keepalived", "")
	}
	agents := false
	for _, n := range c.Nodes {
		agents = agents || n.HasAgent
	}
	if agents {
		add("Nodes", "Agent nakijken", "systemctl status cf-agent --no-pager\njournalctl -u cf-agent -n 100 --no-pager", "")
		add("Nodes", "Schijfruimte bekijken", "df -h /\njournalctl --disk-usage", "all")
	}
	if c.Kube != nil {
		add("Kubernetes", "Logboek van k3s lezen", "journalctl -u k3s -u k3s-agent -n 200 --no-pager", "")
	}
	return out
}

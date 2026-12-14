package docs

import "strings"

// Backlog 39: hoofdstukken voor de bewaking uit ronde 2 en 3: een
// HAProxy-backend die DOWN staat, een Authentik-outpost zonder teken van
// leven en het doorsturen naar syslog dat achterloopt. Elk hoofdstuk
// verschijnt alleen in het draaiboek van een cluster dat die dienst draait.

// runs zegt of het cluster een dienst draait waarvan de naam, unit,
// template of een pakket name bevat.
func runs(c *Cluster, name string) bool {
	has := func(s string) bool { return strings.Contains(strings.ToLower(s), name) }
	if c.Template != nil && (has(c.Template.Name) || has(c.Template.Title)) {
		return true
	}
	for _, s := range c.Services {
		if has(s.Name) || has(s.Unit) {
			return true
		}
	}
	for _, f := range c.Files {
		for _, p := range f.Packages {
			if has(p) {
				return true
			}
		}
	}
	return false
}

func monitorRunbooks(d *doc, c *Cluster) {
	var hosts []string
	for _, n := range c.Nodes {
		hosts = append(hosts, n.Hostname)
	}

	if runs(c, "haproxy") {
		d.h2("Een HAProxy-server staat DOWN")
		d.p("ClusterForge leest elke twee minuten de statistieken van HAProxy op elke node (via de stats-socket, of via de statspagina op 127.0.0.1). " +
			"Staat een server in een backend DOWN, dan verschijnt hij in Wat moet ik doen; rood als de hele backend geen server meer heeft die UP is. " +
			"Servers die met opzet DOWN staan (bij Patroni de replica's, die geen primary zijn) en servers in onderhoud (MAINT) tellen niet.")
		d.steps([]string{
			"Lees in de regel welke backend en server het is, en de reden: L4CON (verbinding geweigerd), L4TOUT of L7TOUT (geen antwoord op tijd), L7STS (fout antwoord).",
			"Kijk op die server of de dienst draait en antwoordt. Bij Patroni: `curl -s http://<server>:8008/health`; bij Galera: `mysql -e \"SHOW STATUS LIKE 'wsrep_local_state_comment'\"`.",
			"Herstel de dienst of zet de server in onderhoud. HAProxy neemt hem vanzelf terug zodra de controle weer lukt; ClusterForge verandert niets aan de configuratie.",
		})
		d.p("Zelf kijken op een node van dit cluster (" + list(escAll(hosts)) + "):")
		d.code("sh", "echo 'show stat' | socat stdio /run/haproxy/admin.sock | cut -d, -f1,2,18,37 | column -s, -t\nsystemctl status haproxy")
	}

	if runs(c, "authentik") {
		d.h2("Een Authentik-outpost reageert niet")
		d.p("ClusterForge leest de outposts van Authentik via de API. Heeft een outpost met providers al een tijd geen enkele instantie gemeld, " +
			"dan staat dat op de Authentik-pagina bij Gezondheid, in Wat moet ik doen, en komt er een pushmelding zoals bij Dienst plat. " +
			"Zolang de outpost plat ligt, kan niemand inloggen op de toepassingen erachter.")
		d.steps([]string{
			"Open in Authentik **Applications → Outposts** en kijk welke instantie laatst gemeld heeft en vanaf welke host.",
			"Kijk op die host of de outpost draait (`docker ps` of `systemctl status authentik-outpost`) en lees de logs.",
			"Herstart de outpost. Verlopen het token of het certificaat (staat ook bij Gezondheid), vernieuw het dan in Authentik en geef de outpost het nieuwe token.",
		})
		d.p("De melding verdwijnt zodra de outpost zich weer meldt; er komt dan een melding dat hij terug is.")
	}

	if runs(c, "clusterforge") {
		d.h2("Het doorsturen naar syslog loopt achter")
		d.p("Staat bij Instellingen → Syslog het doorsturen van het logboek aan, dan stuurt ClusterForge elke vijf seconden de nieuwe regels. " +
			"Lukt dat tien minuten niet, of staan er meer dan duizend regels in de wachtrij, dan verschijnt dat in Wat moet ik doen; na een uur rood. " +
			"Er gaat niets verloren: ClusterForge onthoudt tot waar hij kwam en stuurt de rest zodra de syslogserver weer bereikbaar is.")
		d.steps([]string{
			"Open Instellingen → Syslog en kies **Testen**. De fout zegt of het aan de verbinding, TLS of het certificaat ligt.",
			"Kijk of de syslogserver draait en of de firewall de poort (6514 voor TLS, 514 voor TCP) van deze server toelaat.",
			"Zodra de test lukt, loopt de wachtrij vanzelf leeg; de regel in Wat moet ik doen verdwijnt.",
		})
	}
}

func escAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = esc(s)
	}
	return out
}

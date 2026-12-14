package docs

import (
	"strconv"
	"strings"
)

// Backlog 12: hoofdstukken voor wat de testronde van 30/11 toevoegde: Dienst
// plat, een hangend slot, vastzittende processen, back-ups spreiden,
// SSD-slijtage en spelmodus. Zoals de rest van het draaiboek volgt de tekst
// wat ClusterForge echt doet, met de namen van dit cluster.

// guestNodes zijn de nodes van het cluster die als VM of container op
// Proxmox draaien.
func guestNodes(c *Cluster) []Node {
	var out []Node
	for _, n := range c.Nodes {
		if n.Guest != nil {
			out = append(out, n)
		}
	}
	return out
}

func pveCmd(g *Guest) string {
	if g.Type == "lxc" {
		return "pct"
	}
	return "qm"
}

func incidentRunbooks(d *doc, c *Cluster) {
	guests := guestNodes(c)

	d.h2("Dienst plat")
	d.p("Bovenaan het overzicht staat een rode balk **Dienst plat** zodra iets echt niet werkt. Dat zijn drie soorten:")
	d.bullets([]string{
		"Een cluster dat in storing staat of split-brain heeft (meer dan één houder van een VIP).",
		"Een VM of container met **starten bij opstarten** (onboot=1) die al een kwartier uit staat. Een herstart of een back-up in stopmodus duurt korter en telt niet.",
		"Een FUSE-mount (zoals SeaweedFS of rclone) die niet meer antwoordt.",
	})
	d.p("Elke regel heeft een knop die het oplost (de gast starten of de unit achter de mount herstarten), altijd met bevestiging. " +
		"De meldingen sturen Dienst plat als push. Gasten die bewust uit staan voor de spelmodus tellen niet mee.")
	var onboot []string
	for _, n := range guests {
		if n.Guest.OnBoot {
			onboot = append(onboot, esc(n.Hostname)+" ("+guestText(n.Guest)+")")
		}
	}
	if len(onboot) > 0 {
		d.p("In dit cluster starten bij het opstarten: " + list(onboot) + ". Staat een ervan een kwartier uit, dan verschijnt hij in de rode balk.")
	} else if len(guests) > 0 {
		d.p("Geen enkele node van dit cluster heeft starten bij opstarten aan; een uitgevallen gast komt dan niet in de rode balk, alleen de status van het cluster.")
	}

	if len(guests) > 0 {
		d.h2("Een VM of container met een hangend slot")
		d.p("Proxmox zet een slot zolang een back-up, verhuizing of snapshot loopt. Breekt die taak af, dan blijft het slot staan en weigert Proxmox starten, back-ups en verhuizen. " +
			"Wat moet ik doen toont het na een uur (na een back-up) of een kwartier (bij de rest).")
		d.steps([]string{
			"Kijk bij Taken en in Proxmox of er nog een taak voor de gast loopt. Zo ja: wacht.",
			"Open de gast bij Proxmox → Gasten en kies **Slot vrijgeven**. ClusterForge weigert zolang Proxmox nog een taak voor de gast heeft.",
			"Start de gast of herhaal de back-up.",
		})
		d.p("Zonder ClusterForge geef je het slot vrij op de host, nadat je zeker bent dat er niets meer loopt:")
		var cmds []string
		for _, n := range guests {
			cmds = append(cmds, "# "+n.Hostname+" op "+n.Guest.Host+"\n"+pveCmd(n.Guest)+" unlock "+strconv.Itoa(n.Guest.VMID))
		}
		d.code("sh", strings.Join(cmds, "\n"))
	}

	d.h2("Vastzittende processen")
	d.p("Een proces in D-state wacht in de kernel op iets dat niet antwoordt: meestal een iSCSI-sessie, een NFS-share of een FUSE-mount. " +
		"Wat moet ik doen toont per node hoeveel processen vastzitten, met de vermoedelijke oorzaak. Zo'n proces laat zich niet stoppen; je lost de oorzaak op.")
	d.steps([]string{
		"Open de regel en lees de oorzaak (iSCSI, NFS, FUSE of onbekend).",
		"Herstel de verbinding met de storage of haal de storage weg. Bij een FUSE-mount: herstart de unit erachter (staat ook in Dienst plat).",
		"Is het een Proxmox-host die grijs wordt, dan staat er de knop **pvestatd herstarten** bij (met bevestiging). Helpt niets, dan rest alleen een herstart van de host.",
	})
	d.p("Zelf kijken op de node:")
	d.code("sh", "ps -eo pid,stat,wchan:32,args | awk 'NR==1 || $2 ~ /^D/'")

	if len(guests) > 1 {
		d.h2("Back-ups spreiden")
		d.p("Krijgen twee nodes van dit cluster tegelijk een back-up, dan staan ze tegelijk onder druk (snapshot) of tegelijk stil (stop- en pauzemodus). " +
			"Wat moet ik doen meldt dat als het de voorbije week gebeurde.")
		d.steps([]string{
			"Open Proxmox → Back-ups.",
			"Kies **Clusterleden gespreid plannen**. ClusterForge stelt per node een eigen job op een ander uur voor en haalt de nodes uit de gezamenlijke job.",
			"Kijk het voorstel na en bevestig. Er wordt niets verwijderd zonder je bevestiging.",
		})
	}

	d.h2("SSD-slijtage")
	d.p("ClusterForge leest om de zes uur SMART van de Proxmox-hosts (via de Proxmox-API) en van gewone nodes waar smartmontools op staat. " +
		"Vanaf 70 % verbruikte levensduur, en opnieuw bij 80 en 90 %, komt er één melding per schijf; bij een SMART-fout meteen. Proxmox → SSD-slijtage toont de trend en wanneer een schijf op 100 % zit.")
	steps := []string{"Plan de vervanging zodra de schijf boven 80 % zit of SMART een fout meldt."}
	if len(guests) > 0 {
		steps = append(steps, "Draait een node van dit cluster op die host, zet hem dan eerst in onderhoud (zie hierboven) of verhuis hem naar een andere host.")
	} else {
		steps = append(steps, "Zet de node eerst in onderhoud (zie hierboven).")
	}
	steps = append(steps, "Vervang de schijf, zet terug uit de back-up waar nodig, en beëindig het onderhoud. De oude schijf verdwijnt bij de volgende ronde uit de lijst.")
	d.steps(steps)

	if len(guests) > 0 {
		hosts := map[string][]string{}
		var order []string
		for _, n := range guests {
			h := n.Guest.Host
			if _, ok := hosts[h]; !ok {
				order = append(order, h)
			}
			hosts[h] = append(hosts[h], esc(n.Hostname))
		}
		d.h2("Spelmodus")
		d.p("Met de spelmodus zet je gasten op een Proxmox-host tijdelijk uit, bijvoorbeeld om de host als werkplek te gebruiken. Na de gekozen tijd krijg je een herinnering; " +
			"**Spelmodus stoppen** start ze weer. Beide vragen een bevestiging. Zolang de spelmodus loopt, tellen die gasten niet als Dienst plat.")
		var rows [][]string
		for _, h := range order {
			rows = append(rows, []string{"**" + esc(h) + "**", list(hosts[h])})
		}
		d.table([]string{"Host", "Nodes van dit cluster"}, rows)
		d.p("Kies je nodes van dit cluster, dan waarschuwt ClusterForge als het cluster daardoor onder zijn volle bezetting zakt. " +
			"Zet nooit alle nodes van één cluster tegelijk uit; laat er minstens één draaien die het VIP kan dragen.")
	}
}

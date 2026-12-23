package monitor

// TemplateEtcd checks etcd, the store in which Patroni keeps who the
// primary is. It comes with the database template; on a node without etcd
// its items do not apply.
const TemplateEtcd = "ClusterForge etcd"

func etcdTemplate() shippedTemplate {
	key := func(what string) string { return "cf.etcd[" + what + "]" }
	k := func(what string) string { return "/" + TemplateEtcd + "/" + key(what) }
	item := func(what, name, valueType, units, delay string) ItemInput {
		return ItemInput{Key: key(what), Name: name, Type: "agent", ValueType: valueType, Units: units, Delay: delay}
	}
	// The counter of etcd starts again at every restart, so the item keeps
	// the changes since the previous measurement.
	changes := item("leader.changes", "etcd: leiderwissels", "unsigned", "", "1m")
	changes.Preprocessing = []Step{{Type: "SIMPLE_CHANGE", Parameters: []string{}}}
	return shippedTemplate{
		input: TemplateInput{Name: TemplateEtcd,
			Description: "etcd op een node met de ClusterForge-agent: de opslag waarin Patroni bijhoudt welke database de primary is. Verliest etcd zijn meerderheid, dan wordt PostgreSQL alleen-lezen. De template controleert of elk lid gezond antwoordt, of de leden elkaar bereiken, hoe vol de database van etcd is en of de leider vaak wisselt, met clustertriggers over alle leden. Komt mee met ClusterForge database; op een node zonder etcd gelden de items niet.",
			Macros: []Macro{
				m("{$ETCD.DB.PUSED.MAX}", "80", "Grootte van de etcd-database in procent van de limiet (quota), 15 minuten lang"),
				m("{$ETCD.LEADER.CHANGES.MAX}", "3", "Leiderwissels in een uur"),
			}},
		items: []ItemInput{
			item("health", "etcd: lid gezond", "unsigned", "", "1m"),
			item("reason", "etcd: waarom niet gezond", "text", "", "1m"),
			item("members", "etcd: leden in het cluster", "unsigned", "", "5m"),
			item("peers.down", "etcd: leden die dit lid niet bereikt", "unsigned", "", "1m"),
			changes,
			item("db.size", "etcd: grootte van de database", "float", "B", "5m"),
			item("db.pused", "etcd: database tegenover de limiet", "float", "%", "5m"),
		},
		triggers: []TriggerInput{
			trig("etcd-lid is niet gezond", "max("+k("health")+",3m)=0", 3,
				"Dit lid van etcd antwoordt al 3 minuten niet gezond: de dienst staat stil, het lid heeft geen leider of het bereikt de meerderheid niet. Het item \"etcd: waarom niet gezond\" geeft de reden. De database werkt door zolang de meerderheid van de leden gezond is."),
			trig("De database van etcd raakt vol", "min("+k("db.pused")+",15m)>{$ETCD.DB.PUSED.MAX}", 3,
				"Boven de limiet (quota) neemt etcd geen wijzigingen meer aan. Patroni kan de primary dan niet meer bevestigen en PostgreSQL wordt alleen-lezen. Ruim op met een compactie en een defragmentatie (etcdctl compact, etcdctl defrag) of verhoog quota-backend-bytes."),
			trig("etcd wisselt vaak van leider", "sum("+k("leader.changes")+",1h)>={$ETCD.LEADER.CHANGES.MAX}", 2,
				"De leden kozen in het laatste uur meermaals een nieuwe leider: meestal een trage schijf of een haperend netwerk tussen de nodes. Bij elke wissel kan Patroni de database laten omschakelen."),
			// Two members at least: one member that reports alone, such as
			// the first node with a new agent, does not speak for the rest.
			{Name: "etcd werkt niet: geen enkel lid is gezond", Expression: "max(max_foreach(" + k("health") + ",3m))=0 and count(max_foreach(" + k("health") + ",3m))>=2",
				Severity: sev(5), Scope: "cluster", Description: "Geen lid van etcd antwoordt gezond: de meerderheid is weg, er is geen leider of de database van etcd is vol. Patroni kan de primary niet meer bevestigen en zet PostgreSQL op alleen-lezen. De reden staat per node in het item \"etcd: waarom niet gezond\"."},
			{Name: "etcd mist een lid", Expression: "max(min_foreach(" + k("peers.down") + ",5m))>0",
				Severity: sev(3), Scope: "cluster", Description: "Minstens één lid van etcd is al 5 minuten onbereikbaar voor de andere: het staat stil, het is van het netwerk af, of het staat nog in de ledenlijst terwijl de node weg is. etcd werkt door met de meerderheid, maar met minder of geen reserve: valt er nog een lid weg, dan staat de database stil. Haal een lid dat niet terugkomt uit de ledenlijst."},
		},
	}
}

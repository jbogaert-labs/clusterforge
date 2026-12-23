package monitor

// postgresChecks are the checks of the database template that ask Patroni
// and PostgreSQL through the agent: what is stuck, which the measurements
// for the graphs do not say. On a node without Patroni or without
// PostgreSQL the items do not apply.
func postgresChecks(db string) ([]Macro, []ItemInput, []TriggerInput) {
	pat := func(what string) string { return "/" + db + "/cf.patroni[" + what + "]" }
	pg := func(what string) string { return "/" + db + "/cf.postgresql[" + what + "]" }
	key := func(ref string) string { return ref[len("/"+db+"/"):] }
	// A value of PostgreSQL that is left from before it stopped answering
	// says nothing: the rule about the database itself speaks then.
	const down = "Database antwoordt niet"
	macros := []Macro{
		m("{$DB.TRANSACTION.AGE.MAX}", "3600", "Seconden dat een transactie in PostgreSQL open mag staan"),
		m("{$DB.DEADLOCKS.MAX}", "0", "Deadlocks in PostgreSQL in een uur die nog geen melding geven"),
		m("{$DB.XID.PUSED.MAX}", "50", "Transactie-ID's van PostgreSQL in gebruik, in procent van wat het kan uitdelen voor het schrijven weigert"),
	}
	items := []ItemInput{
		bi("cf.db.down", "Databases die niet antwoorden", "text", "", "1m"),
		ag(key(pat("api")), "Patroni: REST-API antwoordt", "unsigned", "", "1m"),
		ag(key(pat("state")), "Patroni: toestand van PostgreSQL", "char", "", "1m"),
		ag(key(pat("state.problem")), "Patroni: waarom PostgreSQL niet draait", "char", "", "1m"),
		ag(key(pat("paused")), "Patroni: cluster op pauze", "unsigned", "", "5m"),
		ag(key(pat("pending_restart")), "Patroni: PostgreSQL wacht op een herstart", "unsigned", "", "5m"),
		ag(key(pat("pending_restart.reason")), "Patroni: instellingen die op een herstart wachten", "text", "", "5m"),
		ag(key(pat("replication")), "Patroni: wat de replica van de leider ontvangt", "char", "", "1m"),
		ag(key(pg("transaction.age")), "PostgreSQL: oudste open transactie", "unsigned", "s", "1m"),
		ag(key(pg("transaction.detail")), "PostgreSQL: van wie de oudste open transactie is", "text", "", "1m"),
		ag(key(pg("deadlocks")), "PostgreSQL: deadlocks sinds de statistieken begonnen", "unsigned", "", "1m"),
		ag(key(pg("xid.pused")), "PostgreSQL: transactie-ID's in gebruik", "float", "%", "15m"),
	}
	lastHour := "(last(" + pg("deadlocks") + ")-min(" + pg("deadlocks") + ",1h))"
	triggers := []TriggerInput{
		trig("Patroni antwoordt niet", "max("+pat("api")+",3m)=0", 3,
			"De dienst van Patroni draait, maar zijn REST-API antwoordt al 3 minuten niet: Patroni hangt, of luistert op een ander adres dan de agent vraagt. HAProxy en het VIP vragen die API wie de primary is, en een Patroni die hangt schakelt niet om. Kijk in het logboek (journalctl -u patroni). Een herstart van de dienst herstart ook PostgreSQL: schakel eerst om als dit de primary is."),
		trig("PostgreSQL wacht op een herstart", "min("+pat("pending_restart")+",1h)=1 and info("+pat("pending_restart.reason")+")", 1,
			"Een gewijzigde instelling geldt pas na een herstart van PostgreSQL, en die wacht op deze node al een uur. De melding noemt de instellingen met de oude en de nieuwe waarde, als Patroni die geeft. Herstart de nodes een voor een via ClusterForge, de replica's eerst, op een rustig moment."),
		trig("Replica ontvangt geen wijzigingen", "count("+pat("replication")+",10m,\"regexp\",\"^(streaming|in archive recovery)$\")=0 and count("+pat("replication")+",10m)>0", 4,
			"PostgreSQL draait op deze replica, maar ze krijgt al 10 minuten niets van de leider. De gemeten achterstand blijft dan nul, terwijl ze elke wijziging mist: als reserve voor een failover telt ze niet meer mee. Meestal ruimde de leider de WAL al op die de replica nog nodig had; bouw ze dan opnieuw op met een Patroni-reinit. ClusterForge doet dat zelf als het replicaherstel aan staat.", down),
		trig("Transactie staat lang open", "last("+pg("transaction.age")+")>{$DB.TRANSACTION.AGE.MAX} and info("+pg("transaction.age")+") and info("+pg("transaction.detail")+")", 2,
			"Een transactie staat langer open dan {$DB.TRANSACTION.AGE.MAX} seconden. Zolang ze openstaat, ruimt PostgreSQL geen oude rijen op (de tabellen groeien) en houdt ze vergrendelingen vast waar andere query's op wachten. De melding zegt hoe lang, en van welke gebruiker, database en programma. Een sessie die idle in transaction blijft, is bijna altijd een fout in de app; een voorbereide transactie (prepared) blijft staan tot iemand ze afrondt. Stopt ze niet vanzelf, beëindig ze dan met pg_terminate_backend(pid). Een dump (pg_dump) telt niet mee.", down),
		trig("Deadlocks in PostgreSQL", lastHour+">{$DB.DEADLOCKS.MAX} and info("+lastHour+")", 2,
			"PostgreSQL brak in het laatste uur transacties af omdat ze op elkaar wachtten; het getal in de melding is hoeveel. De app krijgt dan een fout en moet de transactie opnieuw doen. Het logboek van PostgreSQL noemt de query's. Gebeurt het vaak, dan nemen twee delen van de app dezelfde rijen in een andere volgorde.", down),
		trig("Transactie-ID's van PostgreSQL raken op", "last("+pg("xid.pused")+")>{$DB.XID.PUSED.MAX} and info("+pg("xid.pused")+")", 3,
			"PostgreSQL nummert elke transactie en moet oude nummers vrijgeven met VACUUM voor de teller rond is. Dat lukt hier al lang niet meer: meestal door een transactie of een replicatieslot dat heel lang openstaat, of doordat autovacuum uit staat. Bij 100 procent weigert PostgreSQL elke schrijfopdracht tot een VACUUM van de oudste database klaar is. Zoek de oudste met: SELECT datname, age(datfrozenxid) FROM pg_database ORDER BY 2 DESC.", down),
		{Name: "Patroni staat op pauze", Expression: "max(min_foreach(" + pat("paused") + ",1h))=1",
			Severity: sev(2), Scope: "cluster", Description: "Het cluster staat al een uur in onderhoudsmodus (patronictl pause): Patroni schakelt niet om als de primary uitvalt en start PostgreSQL niet opnieuw. Is het onderhoud klaar, zet het dan weer aan met patronictl resume."},
	}
	return macros, items, triggers
}

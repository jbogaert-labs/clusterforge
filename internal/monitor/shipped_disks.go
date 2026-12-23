package monitor

// Rules for space that runs out, shared by the file systems of a node, the
// storage of Proxmox and the storage pools. Each of them gets the same
// steps, so one problem follows the other instead of standing next to it:
//
//	bijna vol        the level passed the high mark (hoog)
//	loopt vol        at the pace of the last six hours full within a day (hoog)
//	loopt snel vol   at the pace of the last half hour full within hours (ramp)
//	is vol           the level passed the mark where nothing fits any more (ramp)
//
// The two pace rules use the fit "steady" of timeleft(): only a level that
// rose during the whole period counts, so one large file is not a pace.
// They show the time left and the level in the alert, with info().

// fill describes one thing that can run full.
type fill struct {
	// highName, slowName, fastName and fullName are the names of the four
	// rules, written out so each one has its translation.
	highName, slowName, fastName, fullName string
	// item is the reference of the level in percent.
	item string
	// highMark and fullMark are the macros with the two levels, fastTerm
	// and slowTerm those with the two terms, each with its context.
	highMark, fullMark, fastTerm, slowTerm string
	// holdHigh and holdFull are how long a level has to hold.
	holdHigh, holdFull string
	// unless is a condition under which the rules stay silent because
	// another rule reports the same space, written as " and ..."; "" for
	// none.
	unless string
	// highUnless is such a condition for "bijna vol" alone.
	highUnless string
	// detail are references of items the alert shows after the level.
	detail []string
	// depends are the triggers every rule depends on.
	depends []string
	// highSeverity is the severity of "bijna vol".
	highSeverity int
	// highText describes "bijna vol".
	highText string
}

const (
	fillFullText = "Er kan niets meer bij. Diensten vallen stil, een database kan beschadigd raken en een VM op deze opslag pauzeert met een io-error. Maak ruimte vrij of maak de opslag groter. De drempel kan per schijf met een macro-context."
	fillFastText = "De bezetting bleef het laatste half uur stijgen en bereikt in dit tempo binnen enkele uren 100 %. De melding toont de tijd die rest en de bezetting. Zoek wat er schrijft (een back-up, een log, een download, snapshots) voor de opslag vol is. De termijn is een macro; 0 zet de regel uit."
	fillSlowText = "De bezetting bleef de laatste zes uur stijgen en bereikt in dit tempo binnen een dag 100 %. De melding toont de tijd die rest en de bezetting. De termijn is een macro; 0 zet de regel uit."
)

// triggers gives the four rules. A rule depends on the worse ones and
// the level on the pace, so a disk that fills up tells one story: a level
// that is passed while a pace problem is open raises nothing new, and is
// reported when the pace problem closes with the level still too high.
func (f fill) triggers() []TriggerInput {
	shown := " and info(" + f.item + ")"
	for _, d := range f.detail {
		shown += " and info(" + d + ")"
	}
	// The pace: steady over the period to open. It is over when a plain
	// line over a longer period no longer heads for full, so a pause in
	// the writing does not close it, or as soon as the level dropped a
	// full percent below its peak: somebody made room.
	pace := func(name, period, recoverPeriod, term, text string, severity int, depends ...string) TriggerInput {
		left := `timeleft(` + f.item + `,` + period + `,100,"steady")`
		line := `timeleft(` + f.item + `,` + recoverPeriod + `,100)`
		t := trig(name, left+">=0 and "+left+"<"+term+f.unless+` and info(`+left+`,"s")`+shown, severity, text, append(append([]string{}, f.depends...), depends...)...)
		// It stays while the level is at the full mark: the disk did not
		// stop filling, it has nowhere left to go.
		t.RecoveryExpression = "(" + line + "<0 or " + line + ">2*" + term + " or last(" + f.item + ")<max(" + f.item + "," + recoverPeriod + ")-1) and last(" + f.item + ")<" + f.fullMark
		return t
	}
	return []TriggerInput{
		trig(f.fullName, "min("+f.item+","+f.holdFull+")>="+f.fullMark+f.unless+shown, 5, fillFullText, f.depends...),
		pace(f.fastName, "30m", "1h", f.fastTerm, fillFastText, 5, f.fullName),
		pace(f.slowName, "6h", "6h", f.slowTerm, fillSlowText, 4, f.fastName, f.fullName),
		trig(f.highName, "min("+f.item+","+f.holdHigh+")>"+f.highMark+f.unless+f.highUnless+shown, f.highSeverity, f.highText, append(append([]string{}, f.depends...), f.slowName, f.fastName, f.fullName)...),
	}
}

// ownSpaceOnly gives the operations of an override that leaves out the
// rules that only count for space the thing itself owns: the pace and the
// full mark of a dataset in a storage pool are those of the pool, and one
// rule there reports them once.
func (f fill) ownSpaceOnly() []LLDOperation {
	no := false
	var ops []LLDOperation
	for _, name := range []string{f.fullName, f.fastName, f.slowName} {
		ops = append(ops, LLDOperation{Object: "trigger_prototype", Operator: "EQUAL", Value: name, Discover: &no})
	}
	return ops
}

// poolSpace says whether the space of a file system is that of a storage
// pool the node holds: a ZFS dataset shares the free space of its pool,
// and the rule of the pool reports it once. A ZFS dataset inside a
// container is the disk of that container, with its own quota.
func poolSpace(fsType string, container bool) bool {
	return fsType == "zfs" && !container
}

// Macros of the storage pools, for the template that discovers them.
func poolMacros() []Macro {
	return []Macro{
		m("{$POOL.PUSED.MAX}", "90", "Bezetting van een opslagpool in procent: hoog; per pool met een context, zoals {$POOL.PUSED.MAX:\"rpool\"}"),
		m("{$POOL.PUSED.MAX.FULL}", "98", "Bezetting van een opslagpool in procent waarbij ze als vol telt: ramp"),
		m("{$POOL.FULL.TIME.CRIT}", "6h", "Loopt snel vol: in het tempo van het laatste half uur is de opslagpool binnen deze tijd vol (ramp); 0 zet de regel uit"),
		m("{$POOL.FULL.TIME.WARN}", "1d", "Loopt vol: in het tempo van de laatste zes uur is de opslagpool binnen deze tijd vol (hoog); 0 zet de regel uit"),
		m("{$POOL.META.PUSED.MAX}", "80", "Metadata van een thin pool in gebruik, in procent: hoog"),
		m("{$POOL.META.PUSED.MAX.FULL}", "95", "Metadata van een thin pool in gebruik, in procent: ramp"),
		m("{$POOL.SNAPSHOTS.PUSED.MAX}", "30", "Deel van een ZFS-pool dat alleen nog door snapshots vastgehouden wordt, in procent: waarschuwing"),
	}
}

// leaveOut gives the operations of an override that skips the prototypes
// with these names: object is item_prototype or trigger_prototype.
func leaveOut(object string, names ...string) []LLDOperation {
	no := false
	var ops []LLDOperation
	for _, name := range names {
		ops = append(ops, LLDOperation{Object: object, Operator: "EQUAL", Value: name, Discover: &no})
	}
	return ops
}

// poolRule is the discovery of the storage pools of a node, as its agent
// reports them: ZFS pools and the thin pools of LVM. A pool gets the same
// four steps as a file system, and its alert names the largest volumes
// and what the snapshots hold. tpl is the template the rule is part of.
func poolRule(tpl string) DiscoveryRuleInput {
	key := func(what string) string { return "cf.pool[{#POOL}," + what + "]" }
	k := func(what string) string { return "/" + tpl + "/" + key(what) }
	item := func(what, name, valueType, units, delay string) ItemInput {
		return ItemInput{Key: key(what), Name: name, Type: "agent", ValueType: valueType, Units: units, Delay: delay}
	}
	pool := fill{
		highName: "Opslagpool {#POOL} bijna vol", slowName: "Opslagpool {#POOL} loopt vol",
		fastName: "Opslagpool {#POOL} loopt snel vol", fullName: "Opslagpool {#POOL} is vol",
		item:     k("pused"),
		highMark: "{$POOL.PUSED.MAX:\"{#POOL}\"}", fullMark: "{$POOL.PUSED.MAX.FULL:\"{#POOL}\"}",
		fastTerm: "{$POOL.FULL.TIME.CRIT:\"{#POOL}\"}", slowTerm: "{$POOL.FULL.TIME.WARN:\"{#POOL}\"}",
		holdHigh: "5m", holdFull: "3m", highSeverity: 4,
		detail:   []string{k("detail")},
		highText: "De opslagpool is bijna vol. De melding noemt de grootste volumes en wat de snapshots vasthouden: een oude snapshot weghalen maakt meestal het snelst ruimte. ZFS wordt ook trager naarmate een pool voller raakt.",
	}
	const (
		metaHigh = "Opslagpool {#POOL}: metadata bijna vol"
		metaFull = "Opslagpool {#POOL}: metadata is vol"
		degraded = "Opslagpool {#POOL} is gedegradeerd"
		failed   = "Opslagpool {#POOL} is uitgevallen"
		snapshot = "Opslagpool {#POOL}: snapshots houden veel ruimte vast"
	)
	meta := item("meta", "Opslagpool {#POOL}: metadata in gebruik", "float", "%", "5m")
	health := item("health", "Opslagpool {#POOL}: toestand", "char", "", "5m")
	snapshots := item("snapshots", "Opslagpool {#POOL}: ruimte die alleen snapshots vasthouden", "unsigned", "B", "10m")
	return DiscoveryRuleInput{Key: "cf.pool.discovery", Name: "Opslagpools", Type: "agent", Delay: "1h", Lifetime: "7d",
		Description: "De ZFS-pools en de thin pools van LVM op de node, zoals de agent ze meldt. Een pool loopt vol op manieren die df niet toont: snapshots, thin volumes die groeien, metadata. In een container zijn er geen pools: die zijn van de host.",
		ItemPrototypes: []ItemInput{
			item("pused", "Opslagpool {#POOL}: bezetting", "float", "%", "1m"),
			item("size", "Opslagpool {#POOL}: grootte", "unsigned", "B", "1h"),
			item("free", "Opslagpool {#POOL}: vrij", "unsigned", "B", "5m"),
			meta, health, snapshots,
			item("detail", "Opslagpool {#POOL}: grootste volumes en snapshots", "text", "", "10m"),
		},
		Overrides: []LLDOverride{
			{Name: "Een ZFS-pool heeft geen aparte metadata", Step: 1,
				Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#POOLTYPE}", Value: "^zfs$"}}},
				Operations: append(leaveOut("item_prototype", meta.Name),
					leaveOut("trigger_prototype", metaHigh, metaFull)...)},
			{Name: "Een thin pool heeft geen toestand en telt snapshots niet apart", Step: 2,
				Filter: LLDFilter{Conditions: []LLDCondition{{Macro: "{#POOLTYPE}", Value: "^lvmthin$"}}},
				Operations: append(leaveOut("item_prototype", health.Name, snapshots.Name),
					leaveOut("trigger_prototype", degraded, failed, snapshot)...)},
		},
		TriggerPrototypes: append(pool.triggers(),
			trig(metaFull, "min("+k("meta")+",3m)>={$POOL.META.PUSED.MAX.FULL:\"{#POOL}\"} and info("+k("meta")+")", 5,
				"De metadata van de thin pool is zo goed als vol. Is ze vol, dan weigert de pool elke schrijfactie en kunnen de volumes erop beschadigd raken, ook al is er nog ruimte voor data. Vergroot ze meteen: lvextend --poolmetadatasize +1G <vg>/<pool>."),
			trig(metaHigh, "min("+k("meta")+",5m)>{$POOL.META.PUSED.MAX:\"{#POOL}\"} and info("+k("meta")+")", 4,
				"De metadata van een thin pool groeit met elk volume en elke snapshot, los van de ruimte voor data. Vergroot ze voor ze vol is: lvextend --poolmetadatasize +1G <vg>/<pool>.", metaFull),
			trig(failed, "find("+k("health")+",,\"regexp\",\"^(FAULTED|UNAVAIL|SUSPENDED|REMOVED|OFFLINE)$\")=1 and info("+k("health")+")", 5,
				"De ZFS-pool is niet meer bruikbaar: te veel schijven vielen uit, of de pool is stilgezet na schrijffouten. Wat erop staat is onbereikbaar tot de schijven terug zijn (zpool status, zpool clear)."),
			trig(degraded, "find("+k("health")+",,\"regexp\",\"^DEGRADED$\")=1 and info("+k("health")+")", 4,
				"Een schijf van de ZFS-pool is uitgevallen of geeft fouten. De pool werkt door op de schijven die overblijven, zonder reserve: nog een uitval kan de gegevens kosten. Vervang de schijf (zpool status toont welke).", failed),
			trig(snapshot, "100*last("+k("snapshots")+")/last("+k("size")+")>{$POOL.SNAPSHOTS.PUSED.MAX:\"{#POOL}\"} and info("+k("snapshots")+") and info("+k("detail")+")", 2,
				"Een groot deel van de pool wordt alleen nog door snapshots vastgehouden: gegevens die intussen gewijzigd of gewist zijn. De melding noemt de volumes waar het om gaat, met het aantal snapshots en de leeftijd van de oudste. ClusterForge wist zelf niets.",
				pool.highName, pool.slowName, pool.fastName, pool.fullName),
		)}
}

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
		trig(f.highName, "min("+f.item+","+f.holdHigh+")>"+f.highMark+f.unless+shown, f.highSeverity, f.highText, append(append([]string{}, f.depends...), f.slowName, f.fastName, f.fullName)...),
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

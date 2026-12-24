package databases

// Een vastgelopen MariaDB zelf herstellen. Op 1/12
// bleef mariadb-upgrade op zabbix-server-01 vijf uur hangen op een metadata
// lock die de applier van Galera vasthield: de node bleef Joined, de
// wachtrij liep op, flow control legde het hele cluster stil. ClusterForge
// zag "niet Synced" maar deed niets. Nu wel, voor elke MariaDB op een node
// met een agent, standalone en Galera:
//
//  1. Vaststellen. Een node is vastgelopen als hij StuckAfter niet Synced
//     is terwijl zijn wachtrij niet daalt, als flow control StuckAfter meer
//     dan de helft van de tijd stilstaat, als er een query StuckQueryAfter
//     op een metadata lock wacht of een DDL van root zo lang loopt, of als
//     op een andere node van het cluster query's zo lang op certification
//     wachten (dan is de node met flow control de oorzaak).
//  2. Eén query afbreken: de oudste die op een metadata lock wacht, anders
//     de oudste DDL, anders de langst lopende query. Nooit een thread van
//     MariaDB of Galera zelf. Daarna StuckKillWait wachten.
//  3. Nog altijd vast: MariaDB op die node herstarten, alleen als de rest
//     van het cluster zonder hem een meerderheid van Synced nodes heeft,
//     nooit twee nodes tegelijk, nooit de laatste Synced node, nooit een
//     losse MariaDB.
//  4. Nog altijd vast (of herstarten mag niet): alarm. Een incident en een
//     melding; daarna niets meer vanzelf tot de node weer gezond is.
//
// Per cluster aan (standaard), alleen melden, of uit. Na een ingreep
// wacht ClusterForge StuckCooldown voor een volgende, zodat er geen lus
// ontstaat. Elke stap komt in het logboek.
//
// Dit bestand rekent alleen (stuckStep); stuckrun.go vraagt de agents en
// voert uit.

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	// StuckAfter: zo lang moet een node niet Synced zijn met een wachtrij
	// die niet daalt, of flow control boven stuckFlowLimit hebben.
	StuckAfter = 10 * time.Minute
	// StuckQueryAfter: zo lang wacht een query op een metadata lock of op
	// certification voor hij telt.
	StuckQueryAfter = 15 * time.Minute
	// StuckKillWait is hoe lang ClusterForge na het afbreken kijkt of het
	// hielp.
	StuckKillWait = time.Minute
	// StuckRestartWait is hoe lang ClusterForge na een herstart wacht voor
	// het alarm geeft.
	StuckRestartWait = 10 * time.Minute
	// StuckCooldown: na een ingreep zo lang geen nieuwe.
	StuckCooldown = time.Hour
	// stuckFlowLimit: het deel van de tijd dat flow control stilstaat.
	stuckFlowLimit = 0.5
	// stuckObsGap: een oudere vorige waarneming telt niet voor flow control.
	stuckObsGap = 3 * time.Minute
	// stuckMDLKill: een query die zo lang op een metadata lock wacht, mag
	// weg als de node om een andere reden vastzit.
	stuckMDLKill = time.Minute
)

// De standen per cluster.
const (
	SelfHealAuto   = "auto"
	SelfHealNotify = "notify"
	SelfHealOff    = "off"
)

// stuckObs is wat de agent van één node zei.
type stuckObs struct {
	NodeID    uuid.UUID
	Hostname  string
	ClusterID *uuid.UUID
	Cluster   string
	Mode      string
	// Busy: er loopt een taak in het cluster; dan geen ingreep.
	Busy bool
	// Proto is de protocolversie van de agent; Maint: de node staat in
	// onderhoud (of draint), dan start ClusterForge MariaDB niet vanzelf.
	Proto int
	Maint bool
	// Res is nil als de agent niet antwoordde.
	Res *protocol.DBStuckResult
}

func (o stuckObs) running() bool { return o.Res != nil && o.Res.Running }

func (o stuckObs) synced() bool {
	r := o.Res
	return r != nil && r.Running && (!r.Galera || r.StateCode == 4 && r.Ready && r.ClusterStatus == "Primary")
}

// stuckTrack onthoudt per node wat de vorige rondes zagen en deden.
type stuckTrack struct {
	prevAt     time.Time
	prevFlow   int64
	prevUptime int64
	prevQueue  int64
	// queueSince: sinds wanneer de node niet Synced is met een wachtrij
	// die niet daalt; flowSince: sinds wanneer flow control boven de grens
	// zit.
	queueSince time.Time
	flowSince  time.Time
	// since: begin van de episode; reason waarom.
	since  time.Time
	reason string
	// Wat ClusterForge in deze episode deed.
	killedAt    time.Time
	killed      protocol.DBThread
	restartedAt time.Time
	alarmedAt   time.Time
	// lastIntervention: de laatste ingreep, ook uit een vorige episode.
	lastIntervention time.Time
	// upgradedStart: de start van MariaDB waarvoor mariadb-upgrade al
	// liep; dropInTried: de drop-in is geprobeerd.
	upgradedStart time.Time
	dropInTried   bool
	// rootTried: de drop-in met systemctl als root is geprobeerd.
	rootTried bool
	// Een MariaDB die gefaald is bij het starten (startstep.go):
	// startSince begin van de episode, startTriedAt het herstel,
	// startAlarmedAt het alarm, lastStartFix het laatste herstel, ook uit
	// een vorige episode.
	startSince     time.Time
	startReason    string
	startTriedAt   time.Time
	startAlarmedAt time.Time
	lastStartFix   time.Time
}

// Wat stuckStep vraagt.
const (
	stuckDetected = "detected"
	stuckKill     = "kill"
	stuckRestart  = "restart"
	stuckAlarm    = "alarm"
	stuckResolved = "resolved"
	// Een gefaalde start (startstep.go).
	startDetected = "start_detected"
	startFix      = "start_fix"
	startAlarm    = "start_alarm"
	startResolved = "start_resolved"
)

type stuckAction struct {
	Kind   string
	Node   stuckObs
	Thread protocol.DBThread
	Reason string
	// Did is bij stuckResolved wat ClusterForge in de episode deed.
	Did []string
	// Cause is bij een gefaalde start de bekende oorzaak.
	Cause string
}

// observe werkt de tellers van een node bij en geeft de verhouding van
// flow control sinds de vorige ronde (-1 als die niet te rekenen is).
func (t *stuckTrack) observe(r *protocol.DBStuckResult, now time.Time) float64 {
	ratio := -1.0
	if !t.prevAt.IsZero() && now.Sub(t.prevAt) <= stuckObsGap && r.FlowPausedNs >= t.prevFlow && r.UptimeSeconds >= t.prevUptime {
		if d := now.Sub(t.prevAt); d > 0 {
			ratio = float64(r.FlowPausedNs-t.prevFlow) / float64(d.Nanoseconds())
		}
	}
	if r.Galera && r.StateCode != 4 && r.RecvQueue > 0 && (t.prevAt.IsZero() || r.RecvQueue >= t.prevQueue) {
		if t.queueSince.IsZero() {
			t.queueSince = now
		}
	} else {
		t.queueSince = time.Time{}
	}
	switch {
	case ratio > stuckFlowLimit:
		if t.flowSince.IsZero() {
			t.flowSince = now
		}
	case ratio >= 0:
		t.flowSince = time.Time{}
	}
	t.prevAt, t.prevFlow, t.prevUptime, t.prevQueue = now, r.FlowPausedNs, r.UptimeSeconds, r.RecvQueue
	return ratio
}

var ddlRe = regexp.MustCompile(`(?i)^\s*(alter|create|drop|rename|truncate|optimize|repair)\s`)

func mdlWait(t protocol.DBThread) bool {
	return strings.Contains(strings.ToLower(t.State), "metadata lock")
}

func certWait(t protocol.DBThread) bool {
	s := strings.ToLower(t.State)
	return strings.Contains(s, "certification commit") || strings.Contains(s, "execute in isolation")
}

func ddlByRoot(t protocol.DBThread) bool {
	return t.User == "root" && t.Command == "Query" && ddlRe.MatchString(t.Info)
}

func secs(d time.Duration) int64 { return int64(d / time.Second) }

// longQuery geeft de oudste thread (geen systeemthread) die aan want voldoet
// en minstens min loopt.
func longQuery(r *protocol.DBStuckResult, min time.Duration, want func(protocol.DBThread) bool) (protocol.DBThread, bool) {
	var best protocol.DBThread
	found := false
	for _, t := range r.Threads {
		if t.System() || t.Time < secs(min) || !want(t) {
			continue
		}
		if !found || t.Time > best.Time {
			best, found = t, true
		}
	}
	return best, found
}

// killTarget kiest de query die ClusterForge afbreekt: de oudste die op een
// metadata lock wacht, anders de oudste DDL van root, anders de langst
// lopende query die zelf niet op certification wacht (die houdt
// waarschijnlijk de lock vast).
func killTarget(r *protocol.DBStuckResult) (protocol.DBThread, bool) {
	if t, ok := longQuery(r, stuckMDLKill, mdlWait); ok {
		return t, true
	}
	if t, ok := longQuery(r, StuckQueryAfter, ddlByRoot); ok {
		return t, true
	}
	return longQuery(r, StuckQueryAfter, func(t protocol.DBThread) bool { return t.Command == "Query" && !certWait(t) })
}

// nodeReason zegt waarom een node vastzit op grond van zijn eigen
// waarneming; leeg als hij niet vastzit.
func nodeReason(t *stuckTrack, r *protocol.DBStuckResult, now time.Time) string {
	if q, ok := longQuery(r, StuckQueryAfter, mdlWait); ok {
		return fmt.Sprintf("query %d van %s wacht al %s op een metadata lock (%s)", q.ID, q.User, duration(q.Time), queryText(q.Info, 80))
	}
	if q, ok := longQuery(r, StuckQueryAfter, ddlByRoot); ok {
		return fmt.Sprintf("DDL %d van root loopt al %s (%s)", q.ID, duration(q.Time), queryText(q.Info, 80))
	}
	if !t.queueSince.IsZero() && now.Sub(t.queueSince) >= StuckAfter {
		return fmt.Sprintf("al %s %s met een wachtrij van %d die niet daalt", duration(secs(now.Sub(t.queueSince))), r.State, r.RecvQueue)
	}
	if !t.flowSince.IsZero() && now.Sub(t.flowSince) >= StuckAfter {
		return fmt.Sprintf("flow control legt het cluster al %s meer dan de helft van de tijd stil", duration(secs(now.Sub(t.flowSince))))
	}
	return ""
}

// restartSafe zegt of MariaDB op node herstarten mag: alleen Galera, de
// rest van het cluster heeft zonder hem een meerderheid van Synced nodes,
// en geen andere node is niet Synced of net herstart.
func restartSafe(group []stuckObs, tracks map[uuid.UUID]*stuckTrack, node uuid.UUID, now time.Time) (bool, string) {
	i := slices.IndexFunc(group, func(o stuckObs) bool { return o.NodeID == node })
	if i < 0 || group[i].Res == nil {
		return false, "de node antwoordt niet"
	}
	r := group[i].Res
	if !r.Galera {
		return false, "een losse MariaDB herstart ClusterForge niet vanzelf"
	}
	size := r.ClusterSize
	synced := 0
	for _, o := range group {
		if o.NodeID == node {
			continue
		}
		if o.Res != nil && o.Res.ClusterSize > size {
			size = o.Res.ClusterSize
		}
		if !o.synced() {
			return false, o.Hostname + " is ook niet Synced; nooit twee nodes tegelijk"
		}
		if t := tracks[o.NodeID]; t != nil && !t.restartedAt.IsZero() && now.Sub(t.restartedAt) < StuckRestartWait {
			return false, o.Hostname + " is net herstart; nooit twee nodes tegelijk"
		}
		synced++
	}
	switch {
	case size < 3:
		return false, fmt.Sprintf("het cluster heeft %d nodes; herstarten kan pas vanaf 3", size)
	case synced < 2 || synced*2 <= size:
		return false, fmt.Sprintf("zonder deze node zijn er %d Synced nodes van de %d; geen meerderheid", synced, size)
	}
	return true, ""
}

// culprit kiest in een cluster waar query's op certification wachten de
// node die het ophoudt: de meeste flow control, dan niet Synced, dan de
// langste wachtrij.
func culprit(group []stuckObs, ratios map[uuid.UUID]float64) (uuid.UUID, bool) {
	var best uuid.UUID
	found := false
	score := func(o stuckObs) (float64, int, int64) {
		ns := 0
		if !o.synced() {
			ns = 1
		}
		return ratios[o.NodeID], ns, o.Res.RecvQueue
	}
	var bf float64
	var bn int
	var bq int64
	for _, o := range group {
		if !o.running() {
			continue
		}
		f, n, q := score(o)
		if f <= 0 && n == 0 && q == 0 {
			continue
		}
		if !found || f > bf || f == bf && (n > bn || n == bn && q > bq) {
			best, bf, bn, bq, found = o.NodeID, f, n, q, true
		}
	}
	return best, found
}

// stuckStep bekijkt één groep (de nodes van één Galera-cluster, of één
// losse MariaDB) en zegt wat er moet gebeuren. tracks wordt bijgewerkt.
func stuckStep(tracks map[uuid.UUID]*stuckTrack, group []stuckObs, now time.Time) []stuckAction {
	ratios := map[uuid.UUID]float64{}
	reasons := map[uuid.UUID]string{}
	for _, o := range group {
		if !o.running() {
			continue
		}
		t := tracks[o.NodeID]
		if t == nil {
			t = &stuckTrack{}
			tracks[o.NodeID] = t
		}
		ratios[o.NodeID] = t.observe(o.Res, now)
		reasons[o.NodeID] = nodeReason(t, o.Res, now)
	}
	// Query's die op een andere node op certification wachten: de oorzaak
	// is de node die het ophoudt.
	for _, o := range group {
		if !o.running() {
			continue
		}
		q, ok := longQuery(o.Res, StuckQueryAfter, certWait)
		if !ok {
			continue
		}
		if id, ok := culprit(group, ratios); ok && reasons[id] == "" {
			reasons[id] = fmt.Sprintf("op %s wacht query %d al %s op certification (%s)", o.Hostname, q.ID, duration(q.Time), q.State)
		}
		break
	}
	var out []stuckAction
	for _, o := range group {
		if !o.running() || o.Mode == SelfHealOff {
			continue
		}
		t := tracks[o.NodeID]
		reason := reasons[o.NodeID]
		if reason == "" {
			if !t.since.IsZero() && o.synced() {
				out = append(out, stuckAction{Kind: stuckResolved, Node: o, Reason: t.reason, Did: t.did()})
				t.endEpisode()
			}
			continue
		}
		if t.since.IsZero() {
			t.since, t.reason = now, reason
			out = append(out, stuckAction{Kind: stuckDetected, Node: o, Reason: reason})
		}
		out = append(out, t.escalate(group, tracks, o, reason, now)...)
	}
	return out
}

func (t *stuckTrack) did() []string {
	var d []string
	if !t.killedAt.IsZero() {
		d = append(d, fmt.Sprintf("query %d afgebroken", t.killed.ID))
	}
	if !t.restartedAt.IsZero() {
		d = append(d, "MariaDB herstart")
	}
	if !t.alarmedAt.IsZero() {
		d = append(d, "alarm gegeven")
	}
	return d
}

func (t *stuckTrack) endEpisode() {
	for _, at := range []time.Time{t.killedAt, t.restartedAt} {
		if at.After(t.lastIntervention) {
			t.lastIntervention = at
		}
	}
	t.since, t.reason, t.killedAt, t.killed, t.restartedAt, t.alarmedAt = time.Time{}, "", time.Time{}, protocol.DBThread{}, time.Time{}, time.Time{}
}

// escalate is de volgende stap voor een node die vastzit.
func (t *stuckTrack) escalate(group []stuckObs, tracks map[uuid.UUID]*stuckTrack, o stuckObs, reason string, now time.Time) []stuckAction {
	alarm := func(why string) []stuckAction {
		t.alarmedAt = now
		return []stuckAction{{Kind: stuckAlarm, Node: o, Reason: reason + "; " + why, Did: t.did()}}
	}
	switch {
	case !t.alarmedAt.IsZero():
		// Na het alarm niets meer vanzelf tot de node gezond is.
		return nil
	case o.Mode == SelfHealNotify:
		return alarm("ClusterForge grijpt niet in: dit cluster staat op alleen melden")
	case o.Busy:
		// Er loopt een taak in het cluster; de volgende ronde opnieuw.
		return nil
	}
	tryRestart := func() []stuckAction {
		if ok, why := restartSafe(group, tracks, o.NodeID, now); !ok {
			return alarm("herstarten mag niet: " + why)
		}
		t.restartedAt = now
		return []stuckAction{{Kind: stuckRestart, Node: o, Reason: reason}}
	}
	switch {
	case t.killedAt.IsZero() && t.restartedAt.IsZero():
		if !t.lastIntervention.IsZero() && now.Sub(t.lastIntervention) < StuckCooldown {
			return alarm(fmt.Sprintf("ClusterForge greep %s geleden al in; niet opnieuw binnen het uur", duration(secs(now.Sub(t.lastIntervention)))))
		}
		if q, ok := killTarget(o.Res); ok {
			t.killedAt, t.killed = now, q
			return []stuckAction{{Kind: stuckKill, Node: o, Thread: q, Reason: reason}}
		}
		return tryRestart()
	case t.restartedAt.IsZero():
		if now.Sub(t.killedAt) < StuckKillWait {
			return nil
		}
		return tryRestart()
	case now.Sub(t.restartedAt) < StuckRestartWait:
		return nil
	}
	return alarm("ook na de herstart nog vast")
}

// upgradeDue zegt of ClusterForge nu mariadb-upgrade draait op deze node:
// automatisch aan, de automatische upgrade bij het starten staat uit, de
// node is Synced (of los), draait al twee minuten, en voor deze start liep
// het nog niet.
func upgradeDue(t *stuckTrack, o stuckObs, now time.Time) bool {
	r := o.Res
	if o.Mode != SelfHealAuto || o.Busy || r == nil || !o.synced() || r.AutoUpgrade || r.UptimeSeconds < 120 || t == nil || !t.since.IsZero() {
		return false
	}
	start := now.Add(-time.Duration(r.UptimeSeconds) * time.Second)
	d := start.Sub(t.upgradedStart)
	return t.upgradedStart.IsZero() || d > 2*time.Minute || d < -2*time.Minute
}

func duration(s int64) string {
	d := time.Duration(s) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%d s", s)
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%d u %d min", int(d.Hours()), int(d.Minutes())%60)
}

// valueRe is where the first value in a query starts.
var valueRe = regexp.MustCompile(`['"]|\b0[xX]`)

// queryText is the start of a query, up to the first text or hex value in
// it: enough to recognise the query. The values stay out of the log, the
// timeline and the notifications, because a password can be one of them, as
// in ALTER USER.
func queryText(q string, n int) string {
	if at := valueRe.FindStringIndex(q); at != nil {
		q = q[:at[0]] + "…"
	}
	return clip(q, n)
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

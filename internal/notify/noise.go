package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/textcut"
)

// belangrijke meldingen mogen niet meer verzuipen onder
// de ruis. Daarom:
//
//   - Kritiek gaat altijd eerst en altijd door: niet gebundeld, niet
//     gedempt, niet tegengehouden door de grens van 30 per uur.
//   - Dezelfde melding (soort en titel) die het laatste uur al vertrok, gaat
//     niet opnieuw; ze telt wel mee in de cijfers.
//   - Komen er in één ronde meer dan BundleAfter andere meldingen voor een
//     kanaal, dan krijgt dat kanaal er één bericht met de lijst.
//   - Een soort die je dempt, komt niet meer (behalve kritiek).
//   - Wat er met elke melding gebeurde, staat in notify_log; Instellingen →
//     Meldingen toont de luidste soorten van de laatste 7 dagen.

// BundleAfter: zoveel meldingen per ronde gaan los; meer worden één bericht.
const BundleAfter = 3

// RepeatWindow: dezelfde melding gaat binnen dit venster maar één keer.
const RepeatWindow = time.Hour

// logKeep is hoe lang notify_log bewaard blijft.
const logKeep = 30 * 24 * time.Hour

// Uitkomsten in notify_log.
const (
	OutcomeSent    = "sent"
	OutcomeBundled = "bundled"
	OutcomeRepeat  = "repeat"
	OutcomeMuted   = "muted"
	OutcomeLimited = "limited"
	OutcomeQuiet   = "quiet"
)

// standalone zijn meldingen die altijd los gaan: overzichten, herinneringen
// en "werkt weer" (wie hoorde dat iets plat lag, moet dat meteen zien).
var standalone = map[string]bool{"daily": true, "weekly": true, "remind": true, "service.up": true, "certificates": true, "test": true,
	// Reminders of an alert action repeat on purpose.
	"monitor.problem_escalated": true,
	// A test alarm goes out every time it is asked for.
	"monitor.alert_test": true}

// ownLifecycle are alarms about one problem with its own id. A second one
// with the same name within the hour is a new problem, and the message
// that the first was over already went out.
var ownLifecycle = map[string]bool{"monitor.problem_opened": true, "monitor.problem_grouped": true}

// eventLabels zijn de namen van meldingen die niet uit het logboek komen.
var eventLabels = map[string]string{
	"service.down": "Dienst plat", "service.up": "Dienst werkt weer", "daily": "Dagoverzicht", "weekly": "Weekrapport",
	"remind": "Herinnering Wat moet ik doen", "certificates": "Certificaten die verlopen", "bundle": "Gebundelde meldingen",
	// Centrale meldingen (8/12).
	"central.ntfy_down": "ntfy plat", "central.ntfy_refused": "ntfy weigert de meldingen", "test.problem": "Testprobleem",
}

// EventLabel geeft de naam van een soort melding voor mensen.
func EventLabel(event string) string {
	if l, ok := eventLabels[event]; ok {
		return l
	}
	return events.Lookup(event).Label
}

func msgKey(m Message) string { return m.Event + "|" + m.Title }

// deliver beslist per melding wat ermee gebeurt en stuurt ze.
func (s *Service) deliver(ctx context.Context, st Settings, sec map[string]Secret, msgs []Message) {
	// Plugin centrale-meldingen: kanaal per app, prioriteit en probleem-ID;
	// een herhaling van een open probleem gaat niet opnieuw (wel geteld).
	if c := s.centralHook(); c != nil {
		keep, rep := c.Prepare(ctx, msgs)
		for _, m := range rep {
			s.logOutcome(ctx, m, OutcomeRepeat, 0)
		}
		msgs = keep
	}
	// Alert actions name channels; if none of them exists any more, the
	// message goes to every channel rather than nowhere.
	batch := outboxIDs(msgs)
	for i := range msgs {
		if ref := retryRef(msgs[i]); msgs[i].Resolve && ref != "" {
			s.dropRetries(ctx, ref)
			s.dropQueued(ctx, ref, msgs[i], batch)
		}
		if msgs[i].Channels != nil && !anyChannel(st.Channels, msgs[i].Channels) {
			msgs[i].Channels = nil
		}
	}
	// Backlog 201: tijdens de stille uren gaat wat niet kritiek is alleen
	// naar de kanalen die de stille uren niet volgen.
	all := st
	quiet := s.quiet(st.Rules)
	if quiet {
		st.Channels = slices.DeleteFunc(slices.Clone(st.Channels), func(c Channel) bool { return c.Quiet != "off" })
		quiet = len(st.Channels) == 0
	}
	var crit, rest, follow []Message
	seen := map[string]bool{}
	for _, m := range msgs {
		if m.Level == "critical" {
			crit = append(crit, m)
			continue
		}
		k := msgKey(m)
		switch {
		case quiet && !followUps[m.Event]:
			s.logOutcome(ctx, m, OutcomeQuiet, 0)
		case st.Rules.MutedAt(m.Event, s.Now()) || st.Rules.MutedAt(k, s.Now()) || m.Cluster != "" && st.Rules.MutedAt(ClusterMuteKey(m.Cluster), s.Now()):
			s.logOutcome(ctx, m, OutcomeMuted, 0)
		case followUps[m.Event] && m.Ref != "":
			follow = append(follow, m)
		case m.Seq == "" && !standalone[m.Event] && !ownLifecycle[m.Event] && (seen[k] || s.sentRecently(ctx, k)):
			s.logOutcome(ctx, m, OutcomeRepeat, 0)
		default:
			seen[k] = true
			rest = append(rest, m)
		}
	}
	// After the alarms of this round, so an end never comes before its start.
	defer func() {
		for _, m := range follow {
			s.followUp(ctx, all, sec, m)
		}
	}()
	// Kritiek eerst, zonder grens.
	for _, m := range crit {
		s.logOutcome(ctx, m, OutcomeSent, s.sendAll(ctx, all, sec, m))
	}
	bundle := st.Rules.Bundle != "off"
	var loose, bundled []Message
	for _, m := range rest {
		// Een probleem met een ID gaat altijd los: Opgelost moet het kunnen
		// vervangen.
		if bundle && !standalone[m.Event] && m.Seq == "" && m.Channels == nil {
			bundled = append(bundled, m)
		} else {
			loose = append(loose, m)
		}
	}
	if len(bundled) <= BundleAfter {
		loose = append(loose, bundled...)
		bundled = nil
	}
	for _, m := range loose {
		if !s.allow() {
			s.log.Warn("notification not sent: more than 30 in an hour", "title", m.Title)
			s.logOutcome(ctx, m, OutcomeLimited, 0)
			continue
		}
		s.logOutcome(ctx, m, OutcomeSent, s.sendAll(ctx, st, sec, m))
	}
	if len(bundled) == 0 {
		return
	}
	if !s.allow() {
		for _, m := range bundled {
			s.logOutcome(ctx, m, OutcomeLimited, 0)
		}
		return
	}
	// Elk kanaal krijgt wat het wil; zijn dat er weinig, dan los.
	n := 0
	for _, c := range st.Channels {
		var want []Message
		for _, m := range bundled {
			if c.wants(m) {
				want = append(want, m)
			}
		}
		switch {
		case len(want) == 0:
			continue
		case len(want) <= BundleAfter:
			for _, m := range want {
				s.sendTo(ctx, c, sec, m)
			}
		default:
			if !s.sendTo(ctx, c, sec, bundleMessage(want, st.Rules.Link, s.Now())) {
				for _, m := range want {
					s.markUnsaved(m)
				}
			}
		}
		n++
	}
	for _, m := range bundled {
		s.logOutcome(ctx, m, OutcomeBundled, n)
	}
}

func (s *Service) sendAll(ctx context.Context, st Settings, sec map[string]Secret, m Message) int {
	n := 0
	if m.Channels != nil {
		// Chosen by an alert action: those channels, whatever level they
		// want (deliver already dropped the ones in quiet hours).
		for _, c := range st.Channels {
			if slices.Contains(m.Channels, c.ID) {
				s.sendTo(ctx, c, sec, m)
				n++
			}
		}
		return n
	}
	for _, c := range st.Channels {
		if c.wants(m) {
			s.sendTo(ctx, c, sec, m)
			n++
		}
	}
	return n
}

// sendTo sends m to one channel, or keeps it for another try. It gives
// false when neither worked; m then stays in the outbox.
func (s *Service) sendTo(ctx context.Context, c Channel, sec map[string]Secret, m Message) bool {
	err := s.send(ctx, c, sec[c.ID], m, false)
	if err != nil {
		s.log.Warn("sending a notification failed", "channel", c.Name, "err", err)
		if !s.keepForRetry(ctx, c, m) {
			s.markUnsaved(m)
			return false
		}
	}
	if h := s.centralHook(); h != nil && m.Seq != "" {
		h.Sent(ctx, c, m, err)
	}
	return true
}

// markUnsaved keeps m in the outbox for a later round.
func (s *Service) markUnsaved(m Message) {
	if m.outbox == 0 {
		return
	}
	if s.unsaved == nil {
		s.unsaved = map[int64]bool{}
	}
	s.unsaved[m.outbox] = true
}

// bundleMessage zet meldingen in één bericht: de titels, de zwaarste eerst.
func bundleMessage(ms []Message, link string, at time.Time) Message {
	sorted := slices.Clone(ms)
	slices.SortStableFunc(sorted, func(a, b Message) int { return levelRank[b.Level] - levelRank[a.Level] })
	level := "info"
	var b strings.Builder
	for i, m := range sorted {
		if levelRank[m.Level] > levelRank[level] {
			level = m.Level
		}
		if i == 12 {
			fmt.Fprintf(&b, "… en nog %d.\n", len(sorted)-i)
			break
		}
		fmt.Fprintf(&b, "• %s\n", m.Title)
	}
	b.WriteString("Kritieke meldingen komen altijd apart.")
	m := Message{Title: fmt.Sprintf("%d meldingen", len(ms)), Body: b.String(), Level: level, Event: "bundle", Tags: []string{"bell"}, At: at}
	// Backlog 218: van de gsm meteen naar Wat moet ik doen, waar alles uit
	// de bundel nog staat zolang het speelt.
	if link != "" {
		m.Link = link + "/#attention-list"
	}
	return m
}

// sentRecently zegt of dezelfde melding het laatste uur al vertrok.
func (s *Service) sentRecently(ctx context.Context, key string) bool {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM notify_log WHERE key = $1 AND outcome IN ('sent', 'bundled') AND ts > $2`,
		key, s.Now().Add(-RepeatWindow)).Scan(&n)
	return err == nil && n > 0
}

// logOutcome records what happened to m; m is then handled, unless a
// channel failed and m could not be kept: then a later round sends it again.
func (s *Service) logOutcome(ctx context.Context, m Message, outcome string, channels int) {
	if s.unsaved[m.outbox] {
		delete(s.unsaved, m.outbox)
		return
	}
	defer s.settle(ctx, m)
	if _, err := s.pool.Exec(ctx, `INSERT INTO notify_log (ts, event, level, title, key, outcome, channels, ref) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		s.Now(), m.Event, m.Level, textcut.At(m.Title, 300), msgKey(m), outcome, channels, m.Ref); err != nil {
		s.log.Warn("notifications: writing the notification log failed", "err", err)
	}
}

// pruneLog ruimt eens per uur notify_log op.
func (s *Service) pruneLog(ctx context.Context) {
	now := s.Now()
	if now.Sub(s.prunedAt) < time.Hour {
		return
	}
	s.prunedAt = now
	if _, err := s.pool.Exec(ctx, `DELETE FROM notify_log WHERE ts < $1`, now.Add(-logKeep)); err != nil {
		s.log.Warn("notifications: cleaning up old rows failed", "err", err)
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM notify_deliveries WHERE ts < $1`, now.Add(-logKeep)); err != nil {
		s.log.Warn("notifications: cleaning up old deliveries failed", "err", err)
	}
}

// NoiseSource is één soort melding met hoeveel er de laatste dagen kwamen.
type NoiseSource struct {
	Event string `json:"event"`
	Label string `json:"label"`
	// Total: zoveel meldingen van deze soort; Sent: zoveel gingen los weg.
	Total   int `json:"total"`
	Sent    int `json:"sent"`
	Bundled int `json:"bundled"`
	// Held: niet gestuurd (dezelfde binnen het uur, gedempt, grens of
	// stille uren).
	Held     int    `json:"held"`
	Critical int    `json:"critical"`
	Level    string `json:"level"`
	Muted    bool   `json:"muted"`
	Mutable  bool   `json:"mutable"`
	// Until (backlog 199): tot wanneer een soort gedempt is; nil is voor
	// altijd.
	Until *time.Time `json:"until,omitempty"`
	// Since (backlog 238): sinds wanneer gedempt; ontbreekt bij een
	// demping van voor deze versie.
	Since *time.Time `json:"since,omitempty"`
	// Example is de titel van de laatste.
	Example string    `json:"example"`
	Last    time.Time `json:"last"`
	// Titles (backlog 219): de luidste titels van deze soort, hoogstens
	// noiseTitles, zodat je ziet wat je zou dempen.
	Titles []NoiseTitle `json:"titles,omitempty"`
}

// NoiseTitle is één titel binnen een soort, met hoe vaak en wanneer laatst.
type NoiseTitle struct {
	Title string    `json:"title"`
	Count int       `json:"count"`
	Last  time.Time `json:"last"`
}

// noiseTitles: zoveel titels per soort onder Ruis.
const noiseTitles = 5

// Noise is wat de meldingen de laatste dagen deden.
type Noise struct {
	Days     int            `json:"days"`
	Outcomes map[string]int `json:"outcomes"`
	Sources  []NoiseSource  `json:"sources"`
	Muted    []NoiseSource  `json:"muted"`
}

// Noise telt de meldingen van de laatste days dagen per soort, de luidste
// eerst.
func (s *Service) Noise(ctx context.Context, days int) (Noise, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return Noise{}, err
	}
	now := s.Now()
	out := Noise{Days: days, Outcomes: map[string]int{}, Sources: []NoiseSource{}, Muted: []NoiseSource{}}
	for _, o := range []string{OutcomeSent, OutcomeBundled, OutcomeRepeat, OutcomeMuted, OutcomeLimited, OutcomeQuiet} {
		out.Outcomes[o] = 0
	}
	rows, err := s.pool.Query(ctx, `SELECT event, outcome, level, count(*)::int, max(ts),
			(array_agg(title ORDER BY ts DESC))[1]
		FROM notify_log WHERE ts > $1 GROUP BY event, outcome, level`, s.Now().AddDate(0, 0, -days))
	if err != nil {
		return Noise{}, err
	}
	defer rows.Close()
	by := map[string]*NoiseSource{}
	for rows.Next() {
		var ev, outcome, level, title string
		var n int
		var last time.Time
		if err := rows.Scan(&ev, &outcome, &level, &n, &last, &title); err != nil {
			return Noise{}, err
		}
		out.Outcomes[outcome] += n
		src := by[ev]
		if src == nil {
			src = &NoiseSource{Event: ev, Label: EventLabel(ev), Level: level, Muted: st.Rules.MutedAt(ev, now), Mutable: Mutable(ev)}
			by[ev] = src
		}
		src.Total += n
		switch outcome {
		case OutcomeSent:
			src.Sent += n
		case OutcomeBundled:
			src.Bundled += n
		default:
			src.Held += n
		}
		if level == "critical" {
			src.Critical += n
		}
		if levelRank[level] > levelRank[src.Level] {
			src.Level = level
		}
		if last.After(src.Last) {
			src.Last, src.Example = last, title
		}
	}
	if err := rows.Err(); err != nil {
		return Noise{}, err
	}
	rows.Close()
	if err := s.noiseTitles(ctx, by, days); err != nil {
		return Noise{}, err
	}
	for _, src := range by {
		out.Sources = append(out.Sources, *src)
	}
	sort.Slice(out.Sources, func(i, j int) bool {
		if out.Sources[i].Total != out.Sources[j].Total {
			return out.Sources[i].Total > out.Sources[j].Total
		}
		return out.Sources[i].Event < out.Sources[j].Event
	})
	for _, ev := range st.Rules.Muted {
		if !st.Rules.MutedAt(ev, now) {
			continue
		}
		src, ok := by[ev]
		if kind, title, one := strings.Cut(ev, "|"); one {
			// Backlog 221: één titel gedempt; tel wat ervan tegengehouden werd.
			src, ok = &NoiseSource{Event: ev, Label: MuteLabel(ev), Muted: true, Mutable: true, Example: title}, true
			if err := s.pool.QueryRow(ctx, `SELECT count(*)::int FROM notify_log WHERE ts > $1 AND event = $2 AND title = $3 AND outcome = 'muted'`,
				now.AddDate(0, 0, -days), kind, title).Scan(&src.Held); err != nil {
				return Noise{}, err
			}
		}
		if id, isCluster := strings.CutPrefix(ev, clusterMutePrefix); isCluster {
			// Backlog 236: een gedempt cluster, met zijn naam.
			name := id
			_ = s.pool.QueryRow(ctx, `SELECT name FROM clusters WHERE id::text = $1`, id).Scan(&name)
			src, ok = &NoiseSource{Event: ev, Label: "Cluster " + name, Muted: true, Mutable: true}, true
		}
		if !ok {
			src = &NoiseSource{Event: ev, Label: EventLabel(ev), Muted: true, Mutable: true}
		}
		if until, ok := st.Rules.MutedUntil[ev]; ok {
			src.Until = &until
		}
		if since, ok := st.Rules.MutedSince[ev]; ok {
			src.Since = &since
		}
		out.Muted = append(out.Muted, *src)
	}
	return out, nil
}

// HideTitles leaves the titles out of the kinds for which hide is true: a
// title can name an account or a host. The counts stay.
func (n *Noise) HideTitles(hide func(event string) bool) {
	for _, list := range [][]NoiseSource{n.Sources, n.Muted} {
		for i := range list {
			src := &list[i]
			if kind, _, _ := strings.Cut(src.Event, "|"); hide(kind) {
				src.Event, src.Label, src.Example, src.Titles = kind, EventLabel(kind), "", nil
			}
		}
	}
}

// Mutable zegt of een soort gedempt mag worden: overzichten, testen en wat
// altijd moet komen (dienst plat, doorgegeven Zabbix-probleem) niet.
func Mutable(event string) bool {
	if standalone[event] && event != "certificates" {
		return false
	}
	return event != "service.down" && event != "zabbix.problem_escalated"
}

// clusterMutePrefix: een gedempt cluster staat bij de gedempte soorten als
// "cluster:<id>" (backlog 236). Kritiek komt ook dan door.
const clusterMutePrefix = "cluster:"

// ClusterMuteKey is de sleutel om een cluster te dempen.
func ClusterMuteKey(id string) string { return clusterMutePrefix + id }

// MuteLabel geeft de naam van wat gedempt is: een soort, of (backlog 221)
// "soort: titel" voor één titel (sleutel "soort|titel").
func MuteLabel(key string) string {
	if kind, title, one := strings.Cut(key, "|"); one {
		return EventLabel(kind) + ": " + title
	}
	return EventLabel(key)
}

// SetMuted dempt een soort (event) of één titel van een soort
// ("event|titel", backlog 221), of zet ze weer aan.
func (s *Service) SetMuted(ctx context.Context, actor events.Actor, event string, mute bool, hours int) error {
	event = strings.TrimSpace(event)
	label := MuteLabel(event)
	// Backlog 236: een heel cluster dempen ("cluster:<id>").
	if id, ok := strings.CutPrefix(event, clusterMutePrefix); ok {
		var name string
		if err := s.pool.QueryRow(ctx, `SELECT name FROM clusters WHERE id::text = $1`, id).Scan(&name); err != nil {
			return &FieldError{"dit cluster bestaat niet"}
		}
		label = "Cluster " + name
	}
	kind, title, one := strings.Cut(event, "|")
	if kind == "" || len(kind) > 100 || len(title) > 300 || one && strings.TrimSpace(title) == "" || standalone[kind] && kind != "certificates" {
		return &FieldError{"deze soort melding kun je niet dempen"}
	}
	if !Mutable(kind) {
		return &FieldError{"een dienst die plat ligt en een doorgegeven Zabbix-probleem komen altijd"}
	}
	if !slices.Contains(MuteHours, hours) {
		return &FieldError{"dempen: kies voor altijd, 24 uur of 7 dagen"}
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	r := st.Rules
	has := slices.Contains(r.Muted, event)
	until := map[string]time.Time{}
	for k, v := range r.MutedUntil {
		// Een verlopen tijdelijke demping ruimen we hier mee op.
		if s.Now().Before(v) && slices.Contains(r.Muted, k) {
			until[k] = v
		}
	}
	r.Muted = slices.DeleteFunc(slices.Clone(r.Muted), func(e string) bool {
		_, timed := r.MutedUntil[e]
		_, still := until[e]
		return timed && !still
	})
	has = has && r.MutedAt(event, s.Now())
	if !mute && !has {
		return nil
	}
	since := map[string]time.Time{}
	for k, v := range r.MutedSince {
		if slices.Contains(r.Muted, k) && k != event {
			since[k] = v
		}
	}
	r.Muted = slices.DeleteFunc(r.Muted, func(e string) bool { return e == event })
	delete(until, event)
	if mute {
		if len(r.Muted) >= 50 {
			return &FieldError{"hoogstens 50 gedempte soorten"}
		}
		r.Muted = append(r.Muted, event)
		since[event] = s.Now().UTC().Truncate(time.Second)
		if hours > 0 {
			until[event] = s.Now().Add(time.Duration(hours) * time.Hour).UTC().Truncate(time.Second)
		}
	}
	r.MutedUntil = until
	r.MutedSince = since
	if r.Muted == nil {
		r.Muted = []string{}
	}
	if err := s.saveRules(ctx, r); err != nil {
		return err
	}
	action := "notify.unmuted"
	payload := map[string]any{"event": event, "label": label}
	if mute {
		action = "notify.muted"
		if hours > 0 {
			payload["hours"] = hours
		}
	}
	return s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "settings", SubjectID: "notify", Action: action,
		Payload: payload})
}

// MuteHours zijn de keuzes bij dempen (backlog 199); 0 is voor altijd.
var MuteHours = []int{0, 24, 168}

func (s *Service) saveRules(ctx context.Context, r Rules) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE notify_settings SET rules = $1, updated_at = now() WHERE id = 1`, b)
	return err
}

// withNoise (backlog 198) zet onder een overzicht hoeveel meldingen de
// laatste days dagen gebundeld of tegengehouden werden. Zonder ruis, of als
// het logboek niet te lezen is, blijft het overzicht zoals het was.
func (s *Service) withNoise(ctx context.Context, m Message, days int) Message {
	n, err := s.Noise(ctx, days)
	if err != nil {
		s.log.WarnContext(ctx, "meldingen: ruis voor het overzicht", "err", err)
		return m
	}
	if l := noiseSummary(n.Outcomes, days); l != "" {
		if m.Body != "" {
			m.Body += "\n"
		}
		m.Body += l
		// Backlog 223: het weekrapport noemt ook de luidste titel.
		if days >= 7 {
			if t := loudestTitle(n); t != "" {
				m.Body += " " + t
			}
		}
	}
	// Backlog 246: wat gedempt is, staat er altijd bij, ook zonder ruis.
	if l := mutedSummary(n.Muted); l != "" {
		if m.Body != "" {
			m.Body += "\n"
		}
		m.Body += l
	}
	return m
}

// mutedSummary noemt in één zin wat nu gedempt is, hoogstens vijf namen.
func mutedSummary(muted []NoiseSource) string {
	if len(muted) == 0 {
		return ""
	}
	var names []string
	for i, src := range muted {
		if i == 5 {
			names = append(names, fmt.Sprintf("en nog %d", len(muted)-5))
			break
		}
		names = append(names, src.Label)
	}
	return "Gedempt (kritiek komt toch): " + strings.Join(names, ", ") + "."
}

// loudestMin: zo vaak moet een titel komen om in het weekrapport te staan.
const loudestMin = 5

// loudestTitle geeft een zin over de titel die het vaakst kwam, buiten de
// overzichten en herinneringen; leeg als geen titel loudestMin haalt.
func loudestTitle(n Noise) string {
	var best NoiseTitle
	var label string
	for _, src := range n.Sources {
		if standalone[src.Event] {
			continue
		}
		for _, t := range src.Titles {
			if t.Count > best.Count {
				best, label = t, src.Label
			}
		}
	}
	if best.Count < loudestMin {
		return ""
	}
	return fmt.Sprintf("Luidste: \"%s\" (%s, %d keer).", best.Title, label, best.Count)
}

// noiseSummary zegt in één zin wat er met de meldingen gebeurde, maar alleen
// als er iets gebundeld of tegengehouden werd.
func noiseSummary(o map[string]int, days int) string {
	held := o[OutcomeRepeat] + o[OutcomeMuted] + o[OutcomeLimited] + o[OutcomeQuiet]
	if held == 0 && o[OutcomeBundled] == 0 {
		return ""
	}
	when := "Voorbije 24 uur"
	if days > 1 {
		when = fmt.Sprintf("Voorbije %d dagen", days)
	}
	parts := []string{plural(o[OutcomeSent], "melding los", "meldingen los")}
	if o[OutcomeBundled] > 0 {
		parts = append(parts, fmt.Sprintf("%d gebundeld", o[OutcomeBundled]))
	}
	var why []string
	for _, x := range []struct {
		k, label string
	}{{OutcomeRepeat, "herhaling"}, {OutcomeMuted, "gedempt"}, {OutcomeLimited, "boven de grens"}, {OutcomeQuiet, "stille uren"}} {
		if o[x.k] > 0 {
			why = append(why, fmt.Sprintf("%d %s", o[x.k], x.label))
		}
	}
	if held > 0 {
		parts = append(parts, fmt.Sprintf("%d tegengehouden (%s)", held, strings.Join(why, ", ")))
	}
	return when + ", meldingen: " + strings.Join(parts, ", ") + ". Zie Instellingen → Meldingen."
}

// noiseTitles vult per soort de luidste titels (backlog 219).
func (s *Service) noiseTitles(ctx context.Context, by map[string]*NoiseSource, days int) error {
	if len(by) == 0 {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT event, title, n, last FROM (
			SELECT event, title, count(*)::int AS n, max(ts) AS last,
				row_number() OVER (PARTITION BY event ORDER BY count(*) DESC, max(ts) DESC) AS r
			FROM notify_log WHERE ts > $1 GROUP BY event, title) x
		WHERE r <= $2 ORDER BY event, r`, s.Now().AddDate(0, 0, -days), noiseTitles)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var ev string
		var t NoiseTitle
		if err := rows.Scan(&ev, &t.Title, &t.Count, &t.Last); err != nil {
			return err
		}
		if src := by[ev]; src != nil {
			src.Titles = append(src.Titles, t)
		}
	}
	return rows.Err()
}

// anyChannel says whether one of ids is still a configured channel.
func anyChannel(chans []Channel, ids []string) bool {
	for _, c := range chans {
		if slices.Contains(ids, c.ID) {
			return true
		}
	}
	return false
}

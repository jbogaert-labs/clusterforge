package notify

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/servicedown"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Meldingen van ClusterForge zelf: wat er misgaat komt naar je telefoon,
// zonder dat je de webinterface open hebt. De lus leest nieuwe events
// (incidenten en mislukte acties) en stuurt ze naar de kanalen; elke ochtend
// komen de certificaten die bijna verlopen. Met twee servers stuurt er maar
// één: wie de cursor eerst verzet, stuurt.

// Incidentdrempels.
const (
	IncidentsOff      = "off"
	IncidentsCritical = "critical"
	IncidentsHigh     = "high"
	IncidentsAll      = "all"
)

// Rules zeggen wat een melding geeft.
type Rules struct {
	// Incidents is de laagste ernst van een incident dat een melding
	// geeft: off, critical, high of all.
	Incidents string `json:"incidents"`
	// Resolved meldt ook als een incident opgelost is.
	Resolved bool `json:"resolved"`
	// Lab: ook incidenten in labclusters.
	Lab bool `json:"lab"`
	// Failures: mislukte taken en acties (bijwerken, agentupdate, dump,
	// GitOps-wijziging, onderhoud).
	Failures bool `json:"failures"`
	// Certificates: elke ochtend om CertHour de certificaten die binnen
	// een week verlopen of verlopen zijn.
	Certificates bool `json:"certificates"`
	// Daily (backlog 19): elke ochtend om DailyHour een dagoverzicht.
	Daily bool `json:"daily"`
	// Weekly (backlog 26): elke maandag om DailyHour de link naar het
	// weekrapport van de week ervoor, met de cijfers in het kort.
	Weekly bool `json:"weekly"`
	// ServiceDown: een melding (kritiek) als een dienst plat ligt, en
	// een als hij weer werkt.
	ServiceDown bool `json:"service_down"`
	// ZabbixFrom: Zabbix-problemen op ClusterForge-nodes vanaf deze ernst
	// (3 gemiddeld, 4 hoog, 5 ramp) geven een melding, één per probleem,
	// en met Resolved ook als het opgelost is; 0 is uit (backlog 7).
	// Labclusters alleen met Lab.
	ZabbixFrom int `json:"zabbix_from"`
	// RemindRed (backlog 50): staat een rode regel van Wat moet ik doen
	// zoveel uur onafgebroken open, dan één herinnering; 0 is uit.
	RemindRed int `json:"remind_red"`
	// RemindRepeat (backlog 86): de herinnering elke 24 uur opnieuw zolang
	// de regel rood blijft, in plaats van één keer.
	RemindRepeat bool `json:"remind_repeat"`
	// QuietFrom en QuietTo zijn de stille uren (lokale tijd, 0-23); dan
	// komt alleen wat kritiek is. Gelijk is uit.
	QuietFrom int `json:"quiet_from"`
	QuietTo   int `json:"quiet_to"`
	// Link is het adres van ClusterForge, voor de link in een melding;
	// leeg zonder link.
	Link string `json:"link"`
	// Bundle: komen er in één ronde meer dan
	// BundleAfter meldingen die niet kritiek zijn, dan gaan ze samen in één
	// bericht. "" is aan (standaard), "off" stuurt ze los.
	Bundle string `json:"bundle,omitempty"`
	// Muted zijn soorten meldingen (event) die niet meer komen, behalve als
	// ze kritiek zijn.
	Muted []string `json:"muted,omitempty"`
	// MutedUntil (backlog 199): een soort die maar voor een tijd gedempt
	// is, met het einde. Na dat einde komt ze gewoon weer.
	MutedUntil map[string]time.Time `json:"muted_until,omitempty"`
	// MutedSince (backlog 238): sinds wanneer iets gedempt is. Ontbreekt
	// bij wat voor deze versie gedempt werd.
	MutedSince map[string]time.Time `json:"muted_since,omitempty"`
}

// MutedAt zegt of een soort melding op dat moment gedempt is.
func (r Rules) MutedAt(event string, now time.Time) bool {
	if !slices.Contains(r.Muted, event) {
		return false
	}
	until, ok := r.MutedUntil[event]
	return !ok || now.Before(until)
}

// DefaultRules: incidenten vanaf hoog buiten lab, met opgelost, mislukte
// acties en certificaten.
var DefaultRules = Rules{Incidents: IncidentsHigh, Resolved: true, Failures: true, Certificates: true, ServiceDown: true}

// CertHour is het uur (lokale tijd) van de certificatenmelding.
const CertHour = 9

// DailyHour is het uur (lokale tijd) van het dagoverzicht.
const DailyHour = 8

// Daily is de inhoud van het dagoverzicht (backlog 19).
type Daily struct {
	// Down is wat nu plat ligt.
	Down []string
	// WentDown: hoe vaak een cluster de voorbije 24 uur plat ging.
	WentDown int
	// FailedJobs: mislukte taken de voorbije 24 uur.
	FailedJobs int
	// Incidents: incidenten die nu open staan.
	Incidents int
	// Attention: de eerste regels van Wat moet ik doen, en hoeveel er zijn.
	Attention      []string
	AttentionTotal int
	// Week (backlog 56): wat binnen een week vol zit of verloopt, één
	// regel per soort, al opgemaakt.
	Week []string
	// Oldest (backlog 49): de regels die het langst onafgebroken openstaan,
	// al minstens een dag, oudste eerst.
	Oldest []DailyOld
	// ChainHead en ChainSeq (backlog 111): de kop van de hashketen, zoals
	// in de weekmelding; leeg zonder zegels.
	ChainHead string
	ChainSeq  int64
	// API (backlog 120): geremde sleutels van de voorbije 24 uur en routes
	// met veel 5xx in het laatste uur, één regel per soort.
	API []string
	// Security (backlog 166): nieuwe open bevindingen van ernst kritiek of
	// hoog van de voorbije 24 uur, één regel per bevinding, al opgemaakt.
	Security []string
	// Monitoring (backlog 178): syslog dat faalt en databases die niet in
	// orde zijn, één regel per stuk, al opgemaakt.
	Monitoring []string
}

// DailyOld is een regel van Wat moet ik doen met sinds wanneer ze er staat.
type DailyOld struct {
	Title string
	Since time.Time
}

// Weekly is de samenvatting van het weekrapport (backlog 26).
type Weekly struct {
	// Week is de maandag van de week (2006-01-02), voor de link.
	Week string
	// Lines zijn de cijfers in het kort, één per onderdeel.
	Lines []string
	// Problems: iets in de week vraagt aandacht (uitval, mislukte updates
	// of back-ups, volle schijven).
	Problems bool
	// ChainHead en ChainSeq (backlog 80): de kop van de hashketen over het
	// logboek. In een melding staat hij buiten ClusterForge; wie later de
	// zegels herrekent, krijgt een andere kop.
	ChainHead string
	ChainSeq  int64
}

// maxPerHour is hoeveel meldingen er hoogstens per uur vertrekken.
const maxPerHour = 30

// Channel is een kanaal zonder zijn geheim.
type Channel struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Target string `json:"target"`
	// MinLevel (backlog 18): wat naar dit kanaal gaat: "" of "all" alles,
	// "warning" vanaf waarschuwing, "critical" alleen kritiek, "none" niets
	// vanzelf: alleen wat een alarmactie er uitdrukkelijk heen stuurt en de
	// dead man's switch, bijvoorbeeld voor een openbare ntfy-server.
	MinLevel string `json:"min_level,omitempty"`
	// Digests en Reminders (backlog 76): of het dagoverzicht en de
	// weekmelding, en de herinneringen, naar dit kanaal gaan: "" volgt
	// MinLevel, "always" altijd, "never" nooit.
	Digests   string `json:"digests,omitempty"`
	Reminders string `json:"reminders,omitempty"`
	// Quiet (backlog 201): "" volgt de stille uren, "off" krijgt ook
	// tijdens de stille uren alles (bijvoorbeeld Discord, niet de gsm).
	Quiet string `json:"quiet,omitempty"`
}

var levelRank = map[string]int{"info": 0, "warning": 1, "critical": 2}

// wants zegt of het kanaal deze melding krijgt. "Werkt weer" gaat naar
// elk kanaal, ook als het alleen kritiek wil: wie hoorde dat iets plat lag,
// hoort ook dat het weer werkt.
func (c Channel) wants(m Message) bool {
	if c.MinLevel == "none" {
		return false
	}
	if m.Event == "service.up" {
		return true
	}
	choice := ""
	switch m.Event {
	case "daily", "weekly":
		choice = c.Digests
	case "remind":
		choice = c.Reminders
	}
	switch choice {
	case "always":
		return true
	case "never":
		return false
	}
	switch c.MinLevel {
	case "warning", "critical":
		return levelRank[m.Level] >= levelRank[c.MinLevel]
	}
	return true
}

// ChannelInput is een kanaal zoals de gebruiker het invult; een leeg adres
// of token houdt het oude.
type ChannelInput struct {
	ID, Kind, Name, URL, Token string
	MinLevel                   string
	Digests, Reminders         string
	Quiet                      string
}

// Settings zijn de meldingen.
type Settings struct {
	Channels  []Channel
	Rules     Rules
	UpdatedAt time.Time
	UpdatedBy *uuid.UUID
	// Available: de server heeft een masterkey, dus kanalen kunnen bewaard
	// worden.
	Available bool
	// Status (backlog 92): de laatste aflevering per kanaal-id.
	Status map[string]ChannelStatus
	enc    []byte
	keyID  string
	cursor int64
}

// ChannelStatus is de laatste aflevering naar een kanaal.
type ChannelStatus struct {
	At    time.Time `json:"at"`
	OK    bool      `json:"ok"`
	Error string    `json:"error,omitempty"`
	Test  bool      `json:"test,omitempty"`
	// Fails: zoveel afleveringen na elkaar mislukten (backlog 101).
	Fails int `json:"fails,omitempty"`
}

// send stuurt naar één kanaal en onthoudt hoe dat afliep.
func (s *Service) send(ctx context.Context, c Channel, sec Secret, m Message, test bool) error {
	var err error
	if c.Kind == KindEmail {
		err = s.mail(ctx, sec, m)
	} else {
		// The buttons are made here, for this channel and this try: a
		// later try gets fresh ones.
		if c.Kind == "ntfy" && s.Buttons != nil && !test {
			m.Actions = s.Buttons(ctx, c, m)
		}
		err = Send(ctx, s.HTTP, c.Kind, sec, m)
	}
	st := ChannelStatus{At: s.Now(), OK: err == nil, Test: test}
	if err != nil {
		st.Error = err.Error()
		if len(st.Error) > 300 {
			st.Error = st.Error[:300]
		}
	}
	b, _ := json.Marshal(st)
	if _, uerr := s.pool.Exec(ctx, `UPDATE notify_settings SET channel_status = channel_status || jsonb_build_object($1::text,
		$2::jsonb || jsonb_build_object('fails', CASE WHEN ($2::jsonb->>'ok')::bool THEN 0
			ELSE coalesce((channel_status->$1::text->>'fails')::int, 0) + 1 END)) WHERE id = 1`,
		c.ID, b); uerr != nil {
		s.log.Warn("notifications: saving the channel state", "err", uerr)
	}
	// Backlog 233: elke aflevering, voor de tabel notify_channels.
	if _, uerr := s.pool.Exec(ctx, `INSERT INTO notify_deliveries (ts, channel_id, channel, kind, event, ok, test, ref) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		st.At, c.ID, c.Name, c.Kind, m.Event, err == nil, test, m.Ref); uerr != nil {
		s.log.Warn("notifications: saving a delivery", "err", uerr)
	}
	return err
}

// CertAlert is een certificaat voor de ochtendmelding.
type CertAlert struct {
	Name, Where string
	Days        int
}

// DownAlert is iets dat plat ligt, voor de melding "dienst plat".
type DownAlert struct {
	// Key is vast voor dezelfde storing.
	Key, Title, Body, Path string
	Lab                    bool
	// Cluster en Node: waar het over gaat, als dat bekend is (centrale
	// meldingen: het kanaal van de app).
	Cluster, Node string
	// Muted: still down, but an admin muted it until a set time. It sends
	// no "Service down" push and, while it stays down, no "works again".
	Muted bool
	// Since is since when it is down, where the source knows; zero when not.
	Since time.Time
}

// Service stuurt de meldingen.
type Service struct {
	pool  *pgxpool.Pool
	q     *store.Queries
	ev    *events.Writer
	audit *audit.Service
	log   *slog.Logger

	Box  *secrets.Box
	HTTP *http.Client
	Now  func() time.Time
	Loc  *time.Location
	// Certs geeft de certificaten die binnen een week verlopen; nil zet de
	// ochtendmelding uit.
	Certs func(ctx context.Context) ([]CertAlert, error)
	// Due laat andere diensten bij elke ronde events schrijven voor wat nu
	// vervalt (herinnering van de spelmodus); die gaan dan als melding mee.
	Due func(ctx context.Context) error
	// Down geeft wat nu plat ligt; nil zet die meldingen uit.
	Down func(ctx context.Context) ([]DownAlert, error)
	// Every is hoe vaak de lus kijkt.
	Every time.Duration
	// Muted zegt of een actie bij een uitgezette plugin hoort: daar gaat
	// geen melding voor uit. nil: alles meldt.
	Muted func(action string) bool
	// Buttons gives the buttons of a message on an ntfy channel (plugin
	// meldknoppen); nil or an empty answer sends it without.
	Buttons func(ctx context.Context, c Channel, m Message) []Action
	// Context gives the lines that come below the text of an alert: what
	// changed shortly before on its node or cluster and where the runbook
	// is (plugin meldcontext). link is the address of ClusterForge, or
	// empty. nil or an empty answer leaves the alert as it is; it never
	// holds an alert back.
	Context func(ctx context.Context, m Message, link string) []string

	// daily geeft de inhoud van het dagoverzicht; zie SetDaily.
	dailyMu sync.Mutex
	daily   func(ctx context.Context) (Daily, error)
	weekly  func(ctx context.Context, now time.Time) (Weekly, error)
	// remind geeft de rode regels die al after openstaan en nog geen
	// herinnering kregen, en zet ze op herinnerd; zie SetRemind.
	remind func(ctx context.Context, after time.Duration, repeat bool) ([]Reminder, error)

	// Mailer sends a mail channel's message through the mail relay; nil
	// makes mail channels fail with a clear error.
	Mailer func(ctx context.Context, to []string, m Message) error

	// central: de plugin centrale-meldingen (zie SetCentral).
	centralMu sync.Mutex
	central   Central
	centralOn func() bool

	mu   sync.Mutex
	sent []time.Time
	tick sync.Mutex
	// prunedAt: wanneer notify_log laatst opgeruimd werd.
	prunedAt time.Time
	// handled are outbox rows still to delete; unsaved are those with a
	// channel that failed and could not be kept for another try. Both under
	// tick (outbox.go).
	handled []int64
	unsaved map[int64]bool
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	q := store.New(pool)
	return &Service{pool: pool, q: q, ev: ev, audit: audit.NewService(q), log: log, Now: time.Now, Loc: time.Local, Every: 30 * time.Second}
}

var aad = []byte("notify:channels")

// Settings leest de meldingen.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var st Settings
	var chans, rules, status []byte
	err := s.pool.QueryRow(ctx, `SELECT channels, channels_enc, key_id, rules, cursor, updated_at, updated_by, channel_status FROM notify_settings WHERE id = 1`).
		Scan(&chans, &st.enc, &st.keyID, &rules, &st.cursor, &st.UpdatedAt, &st.UpdatedBy, &status)
	if err != nil {
		return st, err
	}
	st.Rules = DefaultRules
	if len(rules) > 2 {
		_ = json.Unmarshal(rules, &st.Rules)
	}
	_ = json.Unmarshal(chans, &st.Channels)
	if st.Channels == nil {
		st.Channels = []Channel{}
	}
	for i, c := range st.Channels {
		st.Channels[i].Target = ShownTarget(c.Kind, c.Target)
	}
	st.Status = map[string]ChannelStatus{}
	_ = json.Unmarshal(status, &st.Status)
	st.Available = s.Box != nil
	return st, nil
}

func (s *Service) secrets(st Settings) (map[string]Secret, error) {
	out := map[string]Secret{}
	if len(st.enc) == 0 {
		return out, nil
	}
	if s.Box == nil {
		return nil, errors.New("de kanalen zijn niet te lezen zonder masterkey")
	}
	b, err := s.Box.Open(st.enc, aad, st.keyID)
	if err != nil {
		return nil, errors.New("de kanalen zijn niet te ontsleutelen (is CF_MASTER_KEY veranderd?); vul ze opnieuw in")
	}
	return out, json.Unmarshal(b, &out)
}

// Update bewaart kanalen en regels. extra zijn geheimen van kanalen die
// van elders komen (CrowdSec), per id.
func (s *Service) Update(ctx context.Context, actor events.Actor, userID *uuid.UUID, rules Rules, chans []ChannelInput, extra map[string]Secret) (Settings, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	switch rules.Incidents {
	case IncidentsOff, IncidentsCritical, IncidentsHigh, IncidentsAll:
	default:
		return Settings{}, &FieldError{"incidenten: kies off, critical, high of all"}
	}
	if rules.QuietFrom < 0 || rules.QuietFrom > 23 || rules.QuietTo < 0 || rules.QuietTo > 23 {
		return Settings{}, &FieldError{"stille uren zijn 0 tot 23"}
	}
	if !slices.Contains(RemindRedHours, rules.RemindRed) {
		return Settings{}, &FieldError{"herinnering: kies uit (0), 2, 4, 8 of 24 uur"}
	}
	if rules.ZabbixFrom != 0 && (rules.ZabbixFrom < 3 || rules.ZabbixFrom > 5) {
		return Settings{}, &FieldError{"Zabbix: kies uit (0), gemiddeld (3), hoog (4) of ramp (5)"}
	}
	rules.Link = strings.TrimRight(strings.TrimSpace(rules.Link), "/")
	switch rules.Bundle {
	case "", "on":
		rules.Bundle = ""
	case "off":
	default:
		return Settings{}, &FieldError{"bundelen: kies aan of uit"}
	}
	// Wie de regels bewaart zonder gedempte soorten mee te geven (de
	// gewone instellingen), houdt de gedempte soorten.
	if rules.Muted == nil {
		rules.Muted = st.Rules.Muted
	}
	if rules.MutedUntil == nil {
		rules.MutedUntil = st.Rules.MutedUntil
	}
	if rules.MutedSince == nil {
		rules.MutedSince = st.Rules.MutedSince
	}
	if rules.Link != "" && !strings.HasPrefix(rules.Link, "https://") && !strings.HasPrefix(rules.Link, "http://") {
		return Settings{}, &FieldError{"het adres van ClusterForge begint met http:// of https://"}
	}
	if len(chans) > 10 {
		return Settings{}, &FieldError{"hoogstens 10 kanalen"}
	}
	old, err := s.secrets(st)
	if err != nil {
		old = map[string]Secret{}
	}
	for id, v := range extra {
		old[id] = v
	}
	sec := map[string]Secret{}
	out := []Channel{}
	for _, c := range chans {
		c.Kind, c.Name, c.URL, c.Token = strings.TrimSpace(c.Kind), strings.TrimSpace(c.Name), strings.TrimSpace(c.URL), strings.TrimSpace(c.Token)
		if c.ID == "" {
			var b [6]byte
			_, _ = rand.Read(b[:])
			c.ID = hex.EncodeToString(b[:])
		}
		v := old[c.ID]
		if c.URL != "" {
			v.URL = c.URL
		}
		if c.Token != "" {
			v.Token = c.Token
		}
		if c.Kind == KindEmail {
			if _, err := MailAddresses(v.URL); err != nil {
				return Settings{}, err
			}
		} else if err := Check(c.Kind, v); err != nil {
			return Settings{}, err
		}
		if c.Name == "" {
			c.Name = c.Kind
		}
		switch c.MinLevel {
		case "", "all":
			c.MinLevel = ""
		case "warning", "critical", "none":
		default:
			return Settings{}, &FieldError{"kanaal " + c.Name + ": kies alles, vanaf waarschuwing, alleen kritiek of niets vanzelf"}
		}
		for _, f := range []*string{&c.Digests, &c.Reminders} {
			switch *f {
			case "", "auto":
				*f = ""
			case "always", "never":
			default:
				return Settings{}, &FieldError{"kanaal " + c.Name + ": kies volgens het niveau, altijd of nooit"}
			}
		}
		switch c.Quiet {
		case "", "follow":
			c.Quiet = ""
		case "off":
		default:
			return Settings{}, &FieldError{"kanaal " + c.Name + ": stille uren volgen of niet"}
		}
		sec[c.ID] = v
		out = append(out, Channel{ID: c.ID, Kind: c.Kind, Name: c.Name, Target: Target(c.Kind, v.URL), MinLevel: c.MinLevel,
			Digests: c.Digests, Reminders: c.Reminders, Quiet: c.Quiet})
	}
	var enc []byte
	keyID := ""
	if len(sec) > 0 {
		if s.Box == nil {
			return Settings{}, &FieldError{"de server heeft geen masterkey (CF_MASTER_KEY), dus hij kan de kanalen niet veilig bewaren"}
		}
		b, err := json.Marshal(sec)
		if err != nil {
			return Settings{}, err
		}
		enc, keyID = s.Box.Seal(b, aad), s.Box.KeyID
	}
	pubChans, _ := json.Marshal(out)
	pubRules, _ := json.Marshal(rules)
	if _, err := s.pool.Exec(ctx, `UPDATE notify_settings SET channels = $1, channels_enc = $2, key_id = $3, rules = $4,
		updated_at = now(), updated_by = $5 WHERE id = 1`, pubChans, enc, keyID, pubRules, userID); err != nil {
		return Settings{}, err
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "settings", SubjectID: "notify", Action: "notify.settings_changed",
		Payload: map[string]any{"channels": len(out), "incidents": rules.Incidents, "resolved": rules.Resolved, "lab": rules.Lab,
			"failures": rules.Failures, "certificates": rules.Certificates}}); err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx)
}

// Test stuurt een testmelding naar elk kanaal en geeft per kanaal de fout.
// Test stuurt een testmelding naar elk kanaal, of met channel alleen naar
// dat kanaal (backlog 78).
func (s *Service) Test(ctx context.Context, channel string) (map[string]string, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if len(st.Channels) == 0 {
		return nil, &FieldError{"voeg eerst een kanaal toe en bewaar"}
	}
	sec, err := s.secrets(st)
	if err != nil {
		return nil, &FieldError{err.Error()}
	}
	out := map[string]string{}
	for _, c := range st.Channels {
		if channel != "" && c.ID != channel {
			continue
		}
		out[c.Name] = ""
		m := Message{Title: "Testmelding van ClusterForge", Body: "Incidenten en andere meldingen van ClusterForge komen voortaan hier binnen.",
			Level: "info", Event: "test", Tags: []string{"white_check_mark"}, Link: st.Rules.Link, At: s.Now()}
		if err := s.send(ctx, c, sec[c.ID], m, true); err != nil {
			out[c.Name] = err.Error()
		}
	}
	if channel != "" && len(out) == 0 {
		return nil, &FieldError{"dat kanaal bestaat niet (meer); bewaar eerst"}
	}
	return out, nil
}

// ErrNoSource: de bron van het dag- of weekoverzicht is (nog) niet gezet.
var ErrNoSource = errors.New("dit overzicht is niet beschikbaar")

// SendNow stuurt het dagoverzicht ("daily") of de weekmelding ("weekly")
// meteen naar elk kanaal dat informatieve meldingen wil (backlog 37), ook
// als de regel uit staat. Het geplande overzicht van vandaag blijft
// gewoon komen. Geeft per kanaal de fout, of "slaat dit niveau over".
func (s *Service) SendNow(ctx context.Context, actor events.Actor, kind string) (map[string]string, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	if len(st.Channels) == 0 {
		return nil, &FieldError{"voeg eerst een kanaal toe en bewaar"}
	}
	s.dailyMu.Lock()
	daily, weekly := s.daily, s.weekly
	s.dailyMu.Unlock()
	var m Message
	switch kind {
	case "daily":
		if daily == nil {
			return nil, ErrNoSource
		}
		d, err := daily(ctx)
		if err != nil {
			return nil, err
		}
		m = dailyText(d, st.Rules.Link, s.Now())
	case "weekly":
		if weekly == nil {
			return nil, ErrNoSource
		}
		w, err := weekly(ctx, s.Now())
		if err != nil {
			return nil, err
		}
		m = weeklyText(w, st.Rules.Link, s.Now())
	default:
		return nil, &FieldError{"kies daily of weekly"}
	}
	sec, err := s.secrets(st)
	if err != nil {
		return nil, &FieldError{err.Error()}
	}
	out := map[string]string{}
	for _, c := range st.Channels {
		if !c.wants(m) {
			out[c.Name] = "slaat dit niveau over"
			continue
		}
		out[c.Name] = ""
		if err := s.send(ctx, c, sec[c.ID], m, false); err != nil {
			out[c.Name] = err.Error()
		}
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "settings", SubjectID: "notify", Action: "notify.sent_now",
		Payload: map[string]any{"kind": kind, "channels": len(out)}}); err != nil {
		return nil, err
	}
	return out, nil
}

// Loop kijkt elke Every naar nieuwe events en elke ochtend naar de
// certificaten.
func (s *Service) Loop(ctx context.Context) {
	if err := s.start(ctx); err != nil && ctx.Err() == nil {
		s.log.Warn("notifications: starting failed", "err", err)
	}
	t := time.NewTicker(s.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.Tick(ctx); err != nil && ctx.Err() == nil {
			s.log.Warn("notifications: round failed", "err", err)
		}
	}
}

// start zet de cursor op het laatste event als hij nog nooit liep, zodat
// een nieuwe installatie niet het hele logboek meldt.
func (s *Service) start(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `UPDATE notify_settings SET cursor = (SELECT coalesce(max(id), 0) FROM events) WHERE id = 1 AND cursor = 0`)
	return err
}

// Tick is één ronde.
func (s *Service) Tick(ctx context.Context) error {
	s.tick.Lock()
	defer s.tick.Unlock()
	if s.Due != nil {
		if err := s.Due(ctx); err != nil {
			s.log.Warn("reading reminders failed", "err", err)
		}
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if err := s.retry(ctx, st); err != nil {
		s.log.Warn("notifications: resending failed", "err", err)
	}
	// An error in one source does not hold up the messages of the others.
	errs := []error{s.fromEvents(ctx, st)}
	// msgs are the messages that could not be saved in the outbox first.
	var msgs []Message
	// De dagelijkse meldingen en de herinnering zetten bij het maken meteen
	// een merkteken (verstuurd vandaag, herinnerd). In de stille uren worden
	// ze niet gestuurd, dus maken we ze dan ook niet: anders gaan ze
	// verloren. Na de stille uren komen ze alsnog (backlog 65).
	if !s.quiet(st.Rules) {
		if m, ok, err := s.certMessage(ctx, st); err != nil {
			errs = append(errs, err)
		} else if ok {
			msgs = append(msgs, s.queued(ctx, []Message{m})...)
		}
		if m, ok, err := s.dailyMessage(ctx, st); err != nil {
			s.log.Warn("making the daily overview failed", "err", err)
		} else if ok {
			msgs = append(msgs, s.queued(ctx, []Message{m})...)
		}
		if m, ok, err := s.weeklyMessage(ctx, st); err != nil {
			s.log.Warn("creating the weekly report notification failed", "err", err)
		} else if ok {
			msgs = append(msgs, s.queued(ctx, []Message{m})...)
		}
		if m, ok, err := s.remindMessage(ctx, st); err != nil {
			s.log.Warn("creating a reminder failed", "err", err)
		} else if ok {
			msgs = append(msgs, s.queued(ctx, []Message{m})...)
		}
	}
	down, err := s.downMessages(ctx, st)
	errs = append(errs, err)
	msgs = append(msgs, s.queued(ctx, down)...)
	s.pruneLog(ctx)
	if len(st.Channels) == 0 {
		// Nobody to tell; a channel added later starts with what is new.
		_, err := s.pool.Exec(ctx, `DELETE FROM notify_outbox`)
		return errors.Join(append(errs, err)...)
	}
	sec, err := s.secrets(st)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	waiting, err := s.claim(ctx)
	errs = append(errs, err)
	if msgs = append(waiting, msgs...); len(msgs) > 0 {
		stop := s.keepClaim(ctx, msgs)
		s.deliver(ctx, st, sec, msgs)
		stop()
	}
	return errors.Join(errs...)
}

// quiet zegt of het nu in de stille uren valt.
func (s *Service) quiet(r Rules) bool {
	if r.QuietFrom == r.QuietTo {
		return false
	}
	h := s.Now().In(s.Loc).Hour()
	if r.QuietFrom < r.QuietTo {
		return h >= r.QuietFrom && h < r.QuietTo
	}
	return h >= r.QuietFrom || h < r.QuietTo
}

func (s *Service) allow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	s.sent = slices.DeleteFunc(s.sent, func(t time.Time) bool { return now.Sub(t) >= time.Hour })
	if len(s.sent) >= maxPerHour {
		return false
	}
	s.sent = append(s.sent, now)
	return true
}

// FailureActions zijn de mislukte acties die een melding geven met
// Failures aan.
var FailureActions = []string{
	"job.failed", "clusterforge.update_failed", "clusterforge.move_failed", "node.agent_upgrade_failed",
	"node.software_update_failed", "node.upkeep_failed", "backup.db_dump_failed", "gitops.change_failed",
	"cluster.heal_failed", "node.heal_failed", "firewall.apply_failed", "crowdsec.apply_failed",
	"auto.stopped", "game_mode.reminder", "disk.wear_high", "disk.smart_failed", "auth.login_blocked",
	"vip.flapping", "auth.login_new_ip", "clusterforge.standby_not_ready", "clusterforge.standby_image_failed", "crowdsec.parser_silent", "configbackup.failed",
}

var incidentActions = []string{"incident.opened", "incident.escalated", "incident.resolved"}

var zabbixActions = []string{"zabbix.problem_started", "zabbix.problem_resolved"}

var severityRank = map[string]int{"low": 1, "high": 2, "critical": 3}

var severityLabel = map[string]string{"low": "laag", "high": "hoog", "critical": "kritiek"}

// maxEventsPerRound bounds the events one notification round reads.
const maxEventsPerRound = 20000

// eventsSince gives the events with actions after cursor up to and with
// last, newest first.
func (s *Service) eventsSince(ctx context.Context, cursor, last int64, actions []string) ([]audit.Entry, error) {
	before := last + 1
	var out []audit.Entry
	for {
		page, next, err := s.audit.List(ctx, audit.Filter{Before: &before, Limit: 500, Actions: actions})
		if err != nil {
			return nil, err
		}
		for _, e := range page {
			if e.ID <= cursor {
				return out, nil
			}
			out = append(out, e)
		}
		if next == nil {
			return out, nil
		}
		if len(out) >= maxEventsPerRound {
			s.log.Warn("meldingen: te veel gebeurtenissen in één ronde; de oudste zijn overgeslagen", "read", len(out))
			return out, nil
		}
		before = *next
	}
}

// fromEvents reads the events after the cursor and saves their messages in
// the outbox, in one transaction with the new cursor: a round that fails
// anywhere before that reads them again. With two servers the one that
// moves the cursor first wins.
func (s *Service) fromEvents(ctx context.Context, st Settings) error {
	// Not simply the highest number: an event of a transaction that is still
	// open can have a lower one and would be skipped for good.
	last, err := events.Settled(ctx, s.pool, st.cursor)
	if err != nil || last <= st.cursor {
		return err
	}
	var out []Message
	if len(st.Channels) > 0 {
		if out, err = s.eventMessages(ctx, st, last); err != nil {
			return err
		}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE notify_settings SET cursor = $1 WHERE id = 1 AND cursor = $2`, last, st.cursor)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return queue(ctx, tx, out)
	})
}

// eventActions are the events that give an alert with these settings.
func (s *Service) eventActions(st Settings) []string {
	var actions []string
	if st.Rules.Incidents != IncidentsOff {
		actions = append(actions, incidentActions...)
	}
	if st.Rules.Failures {
		actions = append(actions, FailureActions...)
	}
	// Met de centrale meldingen stuurt die plugin de Zabbix-problemen zelf
	// (alleen wat ClusterForge niet ziet): hier dan niet, anders dubbel.
	if c := s.centralHook(); st.Rules.ZabbixFrom > 0 && (c == nil || !c.OwnsZabbix()) {
		actions = append(actions, zabbixActions...)
	}
	// Escaleren is een bewuste keuze van iemand: altijd een melding. Een
	// login met het break-glass-account ook (backlog 327).
	actions = append(actions, "zabbix.problem_escalated", "auth.break_glass_login")
	// Een vastgelopen MariaDB: elke ingreep en het
	// alarm, altijd.
	actions = append(actions, "cluster.database_stuck_killed", "cluster.database_stuck_restarted", "cluster.database_stuck_alarm")
	// Een MariaDB die niet start en een dienst die langer dan een uur
	// gefaald is: altijd.
	actions = append(actions, "cluster.database_start_fixed", "cluster.database_start_alarm",
		"node.service_failed_long", "node.service_failed_recovered")
	// Incident 9/12: ufw in een LXC kapot na een herstart van de host; de
	// agent herstelde het zelf (of niet). Altijd.
	actions = append(actions, "node.ufw_repaired", "node.ufw_repair_failed")
	// Verbindingen van PostgreSQL (backlog 369): het alarm en een nieuwe
	// rolinstelling, altijd.
	actions = append(actions, "cluster.database_conns_alarm", "cluster.database_conns_role_timeout")
	// ZFS op de Proxmox-hosts (bugs 7/12 punt 2): het arc_prune-alarm, altijd.
	actions = append(actions, "zfs.arc_prune_alarm")
	// 7/12: AIDE (of een andere tool) afgebroken na de tijdslimiet, en een
	// dienst in een crashlus, altijd.
	actions = append(actions, "security.tool_timeout", "node.service_crashloop")
	// Incident 6/12: een achtergebleven postmaster en replica's die niet
	// repliceren of opnieuw opgebouwd worden, altijd.
	actions = append(actions, "cluster.database_orphan_stopped", "cluster.database_orphan_alarm",
		"cluster.database_replica_alarm", "cluster.database_replica_reinit",
		"cluster.database_replica_healed", "cluster.database_replica_reinit_failed")
	// Kapotte bestanden in SeaweedFS (plugin seaweed-controle, 8/12): altijd.
	actions = append(actions, SeaweedActions...)
	// Problems of the plugin monitoring (plan 20/12): always; the event says
	// whether it alerts.
	actions = append(actions, MonitorActions...)
	// VIP van buiten onbereikbaar (plugin vip-bereik, incident 13/12): altijd.
	actions = append(actions, VIPReachActions...)
	// ntfy-gebruikers per relay-node gelijkgezet of verschillend (bug 13/12):
	// altijd.
	actions = append(actions, NtfyAuthActions...)
	// An older server on a database that a newer one migrated: always.
	actions = append(actions, "clusterforge.server_behind")
	// Een nieuwe kritieke kwetsbaarheid volgens de AI-CVE-check:
	// altijd, één melding per bevinding.
	actions = append(actions, "security.cve_critical")
	return actions
}

// eventMessages makes the messages of the events after the cursor up to
// and with last.
func (s *Service) eventMessages(ctx context.Context, st Settings, last int64) ([]Message, error) {
	actions := s.eventActions(st)
	if len(actions) == 0 {
		return nil, nil
	}
	// Every event since the cursor, page by page (newest first): during a
	// storm one round can bring hundreds, and an event that is skipped is
	// an alert that never arrives. maxEventsPerRound only bounds memory.
	items, err := s.eventsSince(ctx, st.cursor, last, actions)
	if err != nil {
		return nil, err
	}
	var out []Message
	envs := map[string]string{}
	// Een Zabbix-probleem op meer nodes staat er per node; één melding.
	zbx := map[string]bool{}
	for i := len(items) - 1; i >= 0; i-- {
		e := items[i]
		if e.ID <= st.cursor {
			continue
		}
		if s.Muted != nil && s.Muted(e.Action) {
			continue
		}
		if strings.HasPrefix(e.Action, "zabbix.") {
			id, _ := e.Payload["eventid"].(string)
			if zbx[e.Action+id] {
				continue
			}
			zbx[e.Action+id] = true
		}
		if m, ok := s.message(ctx, st.Rules, e, envs); ok {
			out = append(out, s.withContext(ctx, st.Rules, m))
		}
	}
	return out, nil
}

// withContext puts the lines of Context below an alert. Only where an alert
// is made for the first time: a later try sends what was saved.
func (s *Service) withContext(ctx context.Context, r Rules, m Message) Message {
	if s.Context != nil && !m.Resolve {
		m.More = s.Context(ctx, m, r.Link)
	}
	return m
}

func (s *Service) message(ctx context.Context, r Rules, e audit.Entry, envs map[string]string) (Message, bool) {
	m, ok := s.eventMessage(ctx, r, e, envs)
	if ok {
		m.Key, m.Resolvable, m.Resolve = ProblemKey(e)
	}
	return m, ok
}

func (s *Service) eventMessage(ctx context.Context, r Rules, e audit.Entry, envs map[string]string) (Message, bool) {
	m := Message{Body: e.Summary, At: e.Ts, Level: "warning", Event: e.Action}
	if e.Cluster != nil {
		m.Cluster = e.Cluster.ID
	}
	if e.Node != nil {
		m.Node = e.Node.ID
	}
	if r.Link != "" {
		m.Link = r.Link + "/logboek"
	}
	if e.Action == "auto.stopped" {
		// Testronde 30/11, punt 2: één melding als een automatische actie
		// stopt, in plaats van een melding per mislukte poging.
		label, _ := e.Payload["label"].(string)
		name, _ := e.Payload["name"].(string)
		reason, _ := e.Payload["reason"].(string)
		m.Title = "Automatisch gestopt: " + label + " op " + name
		m.Body = reason + ". ClusterForge probeert het niet meer vanzelf tot je het weer aanzet op het overzicht."
		m.Tags = []string{"no_entry"}
		if r.Link != "" {
			m.Link = r.Link + "/"
		}
		return m, true
	}
	if e.Action == "auth.login_new_ip" {
		// Backlog 129: een login vanaf een adres dat de gebruiker nog niet
		// gebruikte. De eerste login ooit (of na de update) niet: dan is
		// elk adres nieuw.
		if first, _ := e.Payload["first"].(bool); first {
			return m, false
		}
		user, _ := e.Payload["username"].(string)
		ip, _ := e.Payload["ip"].(string)
		m.Title = "Login vanaf een nieuw adres: " + user
		m.Body = user + " logde in vanaf " + ip + ", een adres dat nog niet gebruikt werd. Was jij het niet, wijzig dan meteen het " +
			"wachtwoord en beëindig de andere sessies (Instellingen → Wachtwoord en Sessies)."
		m.Tags = []string{"key"}
		if r.Link != "" {
			m.Link = r.Link + "/logboek?category=security"
		}
		return m, true
	}
	if slices.Contains(MonitorActions, e.Action) {
		mm, ok := monitorMessage(e)
		if !ok {
			return m, false
		}
		mm.At, mm.Event, mm.Cluster, mm.Node = m.At, m.Event, m.Cluster, m.Node
		if r.Link != "" {
			mm.Link = r.Link + "/monitor/problems"
		}
		return mm, true
	}
	if strings.HasPrefix(e.Action, "seaweed.") {
		// Plugin seaweed-controle: kapotte bestanden in SeaweedFS.
		if mm, ok := seaweedMessage(e); ok {
			mm.At, mm.Event, mm.Cluster, mm.Node = m.At, m.Event, m.Cluster, m.Node
			if r.Link != "" {
				mm.Link = r.Link + "/back-ups/seaweed"
			}
			return mm, true
		}
	}
	if e.Action == "configbackup.failed" {
		name, _ := e.Payload["name"].(string)
		msg, _ := e.Payload["error"].(string)
		m.Title = "Config-back-up van " + name + " mislukt"
		m.Body = msg + ". ClusterForge probeert het elk uur opnieuw; je krijgt pas weer een melding na een geslaagde back-up en een nieuwe fout."
		m.Tags = []string{"floppy_disk"}
		if r.Link != "" {
			m.Link = r.Link + "/config-backup"
		}
		return m, true
	}
	if e.Action == "crowdsec.parser_silent" {
		host, _ := e.Payload["hostname"].(string)
		src, _ := e.Payload["source"].(string)
		m.Title = "CrowdSec op " + host + " herkent niets in " + src
		m.Body = e.Summary + ". Aanvallen in die logs ziet CrowdSec dus niet. Kijk bij CrowdSec → node → profielen of de collectie en het logtype kloppen (cscli metrics op de node)."
		m.Tags = []string{"shield"}
		if r.Link != "" {
			m.Link = r.Link + "/crowdsec"
		}
		return m, true
	}
	if e.Action == "security.tool_timeout" {
		host, _ := e.Payload["hostname"].(string)
		tool, _ := e.Payload["tool"].(string)
		m.Title = tool + " op " + host + " afgebroken na de tijdslimiet"
		m.Body = e.Summary + ". De scan duurde te lang en hield de host bezig. Kijk de uitsluitingen na, of zet " + tool + " uit voor deze node of dit cluster bij Kwetsbaarheden → Tools."
		m.Level, m.Tags = "warning", []string{"hourglass"}
		if r.Link != "" {
			m.Link = r.Link + "/kwetsbaarheden/tools"
		}
		return m, true
	}
	if e.Action == "node.service_crashloop" {
		host, _ := e.Payload["hostname"].(string)
		unit, _ := e.Payload["unit"].(string)
		m.Title = unit + " op " + host + " crasht steeds opnieuw"
		m.Body = e.Summary + ". systemd start hem telkens opnieuw; kijk in de logs van " + unit + " (Logs → journal)."
		m.Level, m.Tags = "warning", []string{"repeat"}
		if r.Link != "" {
			m.Link = r.Link + "/logs"
		}
		return m, true
	}
	if e.Action == "zfs.arc_prune_alarm" {
		host, _ := e.Payload["hostname"].(string)
		reason, _ := e.Payload["reason"].(string)
		m.Title = "ZFS op " + host + ": arc_prune eet de CPU op"
		m.Body = reason + ". De dnode-cache van de ARC zit aan zijn limiet. Zet de limiet hoger (aangeraden 30%) bij Proxmox → Opslag → ZFS."
		m.Level, m.Tags = "critical", []string{"rotating_light"}
		if r.Link != "" {
			m.Link = r.Link + "/proxmox/zfs"
		}
		return m, true
	}
	if e.Action == "cluster.database_conns_alarm" || e.Action == "cluster.database_conns_role_timeout" {
		host, _ := e.Payload["hostname"].(string)
		reason, _ := e.Payload["reason"].(string)
		if e.Action == "cluster.database_conns_alarm" {
			m.Title = "PostgreSQL op " + host + ": verbindingen bijna op"
			m.Body = reason + ". Nieuwe verbindingen worden weldra geweigerd (apps geven fout 500). ClusterForge brak al idle verbindingen af; " +
				"kijk welke app zoveel openhoudt (Databases → verbindingen) of verhoog max_connections."
			m.Level, m.Tags = "critical", []string{"rotating_light"}
		} else {
			role, _ := e.Payload["role"].(string)
			m.Title = "PostgreSQL op " + host + ": idle_session_timeout op " + role
			m.Body = reason + ". ClusterForge zette idle_session_timeout = 120s op die rol, zodat PostgreSQL verbindingen die 2 minuten niets doen zelf sluit."
			m.Tags = []string{"wrench"}
		}
		if r.Link != "" {
			m.Link = r.Link + "/logboek"
		}
		return m, true
	}
	if strings.HasPrefix(e.Action, "cluster.database_orphan_") || strings.HasPrefix(e.Action, "cluster.database_replica_") {
		host, _ := e.Payload["hostname"].(string)
		reason, _ := e.Payload["reason"].(string)
		failed, _ := e.Payload["error"].(string)
		m.Body = e.Summary
		switch e.Action {
		case "cluster.database_orphan_stopped":
			m.Title = "PostgreSQL op " + host + ": achtergebleven postmaster gestopt"
			m.Body = reason + ". ClusterForge stopte hem met immediate; Patroni start PostgreSQL zelf opnieuw."
			m.Tags = []string{"wrench"}
		case "cluster.database_orphan_alarm":
			m.Title = "PostgreSQL op " + host + ": achtergebleven postmaster"
			m.Body = reason + ". Patroni kan PostgreSQL niet starten zolang die draait. Zelfherstel staat op melden: stop hem met pg_ctl stop -m immediate."
			m.Level, m.Tags = "critical", []string{"rotating_light"}
		case "cluster.database_replica_alarm":
			m.Title = "Replica " + host + " repliceert niet"
			m.Body = reason + ". Zonder werkende replica heeft de database geen HA meer."
			m.Level, m.Tags = "critical", []string{"rotating_light"}
		case "cluster.database_replica_reinit":
			m.Title = "Replica " + host + " opnieuw opgebouwd"
			m.Body = reason + ". Patroni kopieert de data opnieuw van de leader."
			if b, _ := e.Payload["backup"].(bool); b {
				m.Title = "Replica " + host + " wordt opnieuw opgebouwd"
				m.Body = reason + ". Eerst een back-up van elke database op de primary, dan kopieert Patroni de data opnieuw van de leader."
			}
			m.Tags = []string{"arrows_counterclockwise"}
		case "cluster.database_replica_healed":
			m.Title = "Replica " + host + " vanzelf hersteld"
			m.Body = reason + ". ClusterForge maakte een back-up op de primary en bouwde de replica opnieuw op; ze repliceert weer."
			m.Tags = []string{"white_check_mark"}
		case "cluster.database_replica_reinit_failed":
			m.Title = "Replica " + host + " vanzelf herstellen mislukt"
			m.Body = reason + "."
			m.Level, m.Tags = "critical", []string{"rotating_light"}
		}
		if failed != "" {
			m.Body += " Mislukt: " + failed
			m.Level, m.Tags = "critical", []string{"rotating_light"}
		}
		if r.Link != "" {
			m.Link = r.Link + "/logboek"
		}
		return m, true
	}
	if strings.HasPrefix(e.Action, "cluster.database_stuck_") {
		host, _ := e.Payload["hostname"].(string)
		reason, _ := e.Payload["reason"].(string)
		m.Body = e.Summary
		switch e.Action {
		case "cluster.database_stuck_alarm":
			m.Title = "MariaDB vastgelopen op " + host
			m.Body = "MariaDB op " + host + " zit vast: " + reason + ". ClusterForge grijpt niet meer vanzelf in; kijk naar de processlist " +
				"en de wsrep-status van die node (draaiboek van de database)."
			m.Level, m.Tags = "critical", []string{"rotating_light"}
		case "cluster.database_stuck_killed":
			m.Title = "MariaDB op " + host + ": vastgelopen query afgebroken"
			m.Tags = []string{"wrench"}
		case "cluster.database_stuck_restarted":
			m.Title = "MariaDB op " + host + " herstart omdat hij vastzat"
			m.Tags = []string{"arrows_counterclockwise"}
		}
		if r.Link != "" {
			m.Link = r.Link + "/logboek"
		}
		return m, true
	}
	if strings.HasPrefix(e.Action, "cluster.database_start_") {
		host, _ := e.Payload["hostname"].(string)
		reason, _ := e.Payload["reason"].(string)
		switch e.Action {
		case "cluster.database_start_alarm":
			m.Title = "MariaDB start niet op " + host
			m.Body = "MariaDB op " + host + " is gefaald bij het starten: " + reason + ". ClusterForge lost dit niet vanzelf op; " +
				"bekijk journalctl -u mariadb op die node (draaiboek van de database)."
			m.Level, m.Tags = "critical", []string{"rotating_light"}
		case "cluster.database_start_fixed":
			m.Title = "MariaDB op " + host + ": gefaalde start hersteld"
			m.Tags = []string{"wrench"}
		}
		if r.Link != "" {
			m.Link = r.Link + "/logboek"
		}
		return m, true
	}
	if e.Action == "node.ufw_repaired" || e.Action == "node.ufw_repair_failed" {
		host, _ := e.Payload["hostname"].(string)
		reason, _ := e.Payload["reason"].(string)
		var missing []string
		if l, ok := e.Payload["missing"].([]any); ok {
			for _, v := range l {
				if s, ok := v.(string); ok {
					missing = append(missing, s)
				}
			}
		}
		mods := ""
		if len(missing) > 0 {
			mods = " Ontbrekende kernelmodules (op de Proxmox-host): " + strings.Join(missing, ", ") + "."
		}
		if e.Action == "node.ufw_repaired" {
			m.Title = "ufw op " + host + " vanzelf hersteld"
			m.Body = reason + ". ClusterForge zette ufw opnieuw op (ufw-init flush-all + start); de node is weer bereikbaar met al zijn regels."
			if b, _ := e.Payload["docker_restarted"].(bool); b {
				m.Body += " Docker werd herstart om zijn eigen regels terug te zetten."
			}
			m.Body += mods
			m.Level, m.Tags = "info", []string{"wrench"}
		} else {
			m.Title = "ufw op " + host + " start niet: firewall staat open"
			m.Body = reason + ". ClusterForge kon ufw niet herstellen en zette de firewall open (policy ACCEPT), zodat de node bereikbaar blijft. Het probeert elke 5 minuten opnieuw." + mods
			if er, _ := e.Payload["error"].(string); er != "" {
				m.Body += " Fout: " + er
			}
			m.Level, m.Tags = "critical", []string{"rotating_light"}
		}
		if r.Link != "" {
			m.Link = r.Link + "/logboek"
		}
		return m, true
	}
	if e.Action == "node.service_failed_long" || e.Action == "node.service_failed_recovered" {
		host, _ := e.Payload["hostname"].(string)
		unit, _ := e.Payload["unit"].(string)
		if e.Action == "node.service_failed_long" {
			m.Title = "Dienst " + unit + " op " + host + " al meer dan een uur gefaald"
			m.Level, m.Tags = "critical", []string{"rotating_light"}
			// The alert comes an hour after the service failed.
			if sec, ok := e.Payload["since_seconds"].(float64); ok && sec > 0 {
				m.Since = e.Ts.Add(-time.Duration(sec) * time.Second)
			}
			if reason, _ := e.Payload["reason"].(string); reason != "" {
				m.Body += ". Laatste fout: " + reason
			}
		} else {
			m.Title = "Dienst " + unit + " op " + host + " werkt weer"
			m.Level, m.Tags = "info", []string{"white_check_mark"}
		}
		if r.Link != "" {
			m.Link = r.Link + "/logboek"
		}
		return m, true
	}
	if e.Action == "clusterforge.server_behind" {
		version, _ := e.Payload["version"].(string)
		m.Title = "ClusterForge-server is ouder dan zijn database"
		m.Body = "De server draait versie " + version + ", maar een nieuwere server heeft de database al bijgewerkt. Werk deze node bij naar de versie van de andere nodes, of laat een bijgewerkte node overnemen."
		m.Level, m.Tags = "critical", []string{"rotating_light"}
		if r.Link != "" {
			m.Link = r.Link + "/instellingen/over"
		}
		return m, true
	}
	if e.Action == "clusterforge.standby_not_ready" {
		// Incident 6/12: een CF-node die de server niet kan overnemen.
		host, _ := e.Payload["hostname"].(string)
		reason, _ := e.Payload["reason"].(string)
		m.Title = "ClusterForge: " + host + " kan niet overnemen"
		m.Body = host + " kan de server van ClusterForge niet overnemen als de VIP-node wegvalt: " + reason +
			". Valt de VIP-node nu uit, dan is ClusterForge onbereikbaar. Kijk op " + host + ": clusterforge-ctl.sh klaar en clusterforge-ctl.sh status."
		m.Level, m.Tags = "critical", []string{"rotating_light"}
		return m, true
	}
	if e.Action == "auth.break_glass_login" {
		user, _ := e.Payload["username"].(string)
		ip, _ := e.Payload["ip"].(string)
		m.Title = "Break-glass gebruikt: " + user
		m.Body = "Iemand meldde aan met het break-glass-account " + user + " vanaf " + ip + ". Was dat gepland (Authentik plat, test)? " +
			"Zo niet: schakel het account uit bij Instellingen → Accounts en kijk in het logboek wat er gebeurde."
		m.Level, m.Tags = "critical", []string{"rotating_light"}
		if r.Link != "" {
			m.Link = r.Link + "/logboek?category=security"
		}
		return m, true
	}
	if e.Action == "auth.login_blocked" {
		// Backlog 13: iemand probeert wachtwoorden; één melding per blokkade.
		m.Title = "Inloggen geblokkeerd"
		m.Body = e.Summary + ". Was jij het niet, kijk dan in het logboek vanaf welk adres en blokkeer het in de firewall of CrowdSec."
		m.Tags = []string{"lock"}
		return m, true
	}
	if strings.HasPrefix(e.Action, "ntfy.auth_") {
		if mm, ok := ntfyAuthMessage(e); ok {
			mm.At, mm.Event, mm.Cluster, mm.Node = m.At, m.Event, m.Cluster, m.Node
			if r.Link != "" {
				mm.Link = r.Link + "/logboek"
			}
			return mm, true
		}
	}
	if strings.HasPrefix(e.Action, "vipreach.") {
		if mm, ok := vipReachMessage(e); ok {
			mm.At, mm.Event, mm.Cluster, mm.Node = m.At, m.Event, m.Cluster, m.Node
			if r.Link != "" {
				mm.Link = r.Link + "/logboek"
			}
			return mm, true
		}
	}
	if e.Action == "vip.flapping" {
		// Backlog 42: één melding per reeks wissels.
		addr, _ := e.Payload["address"].(string)
		m.Title = "VIP " + addr + " wisselt vaak"
		if e.Cluster != nil {
			m.Title += " (" + e.Cluster.Name + ")"
		}
		m.Body = e.Summary + ". Verbindingen breken bij elke wissel. Kijk of VRRP (protocol 112) tussen de nodes doorkomt, of het controlescript van Keepalived (track_script) telkens faalt, en of beide nodes hetzelfde VRID en wachtwoord hebben."
		m.Tags = []string{"repeat"}
		return m, true
	}
	if e.Action == "disk.wear_high" || e.Action == "disk.smart_failed" {
		// Testronde 30/11, punt 15: één melding per drempel per schijf.
		host, _ := e.Payload["host"].(string)
		disk, _ := e.Payload["disk"].(string)
		m.Title = "Schijf " + disk + " op " + host
		m.Body = e.Summary + ". Plan een vervanging; zie Proxmox → Opslag → Slijtage."
		m.Tags = []string{"floppy_disk"}
		if e.Action == "disk.smart_failed" {
			m.Level = "critical"
			m.Body = e.Summary + ". Vervang de schijf zo snel mogelijk; zie Proxmox → Opslag → Slijtage."
		}
		if r.Link != "" {
			m.Link = r.Link + "/proxmox/slijtage"
		}
		return m, true
	}
	if e.Action == "zabbix.problem_escalated" {
		name, _ := e.Payload["name"].(string)
		host, _ := e.Payload["host"].(string)
		by, _ := e.Payload["by"].(string)
		note, _ := e.Payload["note"].(string)
		m.Title = "Geëscaleerd: " + name
		m.Body = by + " vraagt hulp bij dit Zabbix-probleem op " + host + "."
		if note != "" {
			m.Body += " " + note
		}
		m.Level, m.Tags = "critical", []string{"sos"}
		if r.Link != "" {
			m.Link = r.Link + "/zabbix/problemen"
		}
		return m, true
	}
	if strings.HasPrefix(e.Action, "zabbix.problem_") {
		return s.zabbixMessage(ctx, r, e, envs, m)
	}
	if e.Action == "game_mode.reminder" {
		// Testronde 30/11, punt 13: de tijd van de spelmodus is om.
		host, _ := e.Payload["host"].(string)
		ids, _ := e.Payload["vmids"].(string)
		m.Title = "Spelmodus op " + host + " loopt nog"
		m.Body = "De gekozen tijd is om; " + ids + " staan nog uit. Stop de spelmodus in ClusterForge om ze weer te starten."
		m.Tags = []string{"video_game"}
		if r.Link != "" {
			m.Link = r.Link + "/proxmox/spelmodus"
		}
		return m, true
	}
	if !strings.HasPrefix(e.Action, "incident.") {
		m.Title = "Mislukt"
		if e.Cluster != nil && e.Cluster.Name != "" {
			m.Title += ": " + e.Cluster.Name
		} else if e.Node != nil && e.Node.Name != "" {
			m.Title += ": " + e.Node.Name
		}
		m.Tags = []string{"x"}
		if e.Job != nil && r.Link != "" {
			m.Link = r.Link + "/taken/detail?id=" + e.Job.ID
		}
		return m, true
	}
	sev, _ := e.Payload["severity"].(string)
	minRank := map[string]int{IncidentsCritical: 3, IncidentsHigh: 2, IncidentsAll: 1}[r.Incidents]
	if severityRank[sev] < minRank {
		return m, false
	}
	if e.Action == "incident.resolved" && !r.Resolved {
		return m, false
	}
	if e.Cluster != nil && !r.Lab {
		env, ok := envs[e.Cluster.ID]
		if !ok {
			if id, err := uuid.Parse(e.Cluster.ID); err == nil {
				if c, err := s.q.GetCluster(ctx, id); err == nil {
					env = string(c.Environment)
				}
			}
			envs[e.Cluster.ID] = env
		}
		if env == "lab" {
			return m, false
		}
	}
	title, _ := e.Payload["title"].(string)
	num := ""
	if n, ok := e.Payload["number"].(float64); ok {
		num = fmt.Sprintf(" #%d", int(n))
	}
	switch e.Action {
	case "incident.opened":
		m.Title = "Incident" + num + " (" + severityLabel[sev] + "): " + title
		m.Tags = []string{"rotating_light"}
	case "incident.escalated":
		m.Title = "Incident" + num + " erger (" + severityLabel[sev] + "): " + title
		m.Tags = []string{"rotating_light"}
	case "incident.resolved":
		m.Title = "Opgelost" + num + ": " + title
		m.Level, m.Tags = "info", []string{"white_check_mark"}
	}
	if sev == "critical" && e.Action != "incident.resolved" {
		m.Level = "critical"
	}
	if r.Link != "" {
		m.Link = r.Link + "/incidenten/detail?id=" + e.Subject.ID
	}
	return m, true
}

// certMessage geeft één keer per dag, vanaf CertHour, de certificaten die
// binnen een week verlopen.
func (s *Service) certMessage(ctx context.Context, st Settings) (Message, bool, error) {
	if !st.Rules.Certificates || s.Certs == nil || len(st.Channels) == 0 {
		return Message{}, false, nil
	}
	now := s.Now().In(s.Loc)
	if now.Hour() < CertHour {
		return Message{}, false, nil
	}
	today := now.Format("2006-01-02")
	tag, err := s.pool.Exec(ctx, `UPDATE notify_settings SET certs_sent_on = $1::date WHERE id = 1 AND certs_sent_on IS DISTINCT FROM $1::date`, today)
	if err != nil || tag.RowsAffected() == 0 {
		return Message{}, false, err
	}
	list, err := s.Certs(ctx)
	if err != nil || len(list) == 0 {
		return Message{}, false, err
	}
	m := Message{Level: "warning", Event: "certificates", Tags: []string{"lock"}, At: s.Now()}
	expired := 0
	var lines []string
	for i, c := range list {
		if c.Days < 0 {
			expired++
		}
		if i < 15 {
			when := fmt.Sprintf("nog %d dagen", c.Days)
			switch {
			case c.Days < 0:
				when = "verlopen"
			case c.Days == 0:
				when = "verloopt vandaag"
			case c.Days == 1:
				when = "nog 1 dag"
			}
			lines = append(lines, "- "+c.Name+" op "+c.Where+": "+when)
		}
	}
	if len(list) > 15 {
		lines = append(lines, fmt.Sprintf("… en nog %d", len(list)-15))
	}
	m.Title = fmt.Sprintf("%d certificaten verlopen binnen een week", len(list))
	if len(list) == 1 {
		m.Title = "1 certificaat verloopt binnen een week"
	}
	if expired > 0 {
		m.Level = "critical"
	}
	m.Body = strings.Join(lines, "\n")
	if st.Rules.Link != "" {
		m.Link = st.Rules.Link + "/certificaten"
	}
	return m, true, nil
}

// downMessages vergelijkt wat nu plat ligt met wat al gemeld is: nieuw
// geeft een kritieke melding, voorbij een melding "werkt weer". Wie de lijst
// eerst verzet, stuurt (twee servers).
func (s *Service) downMessages(ctx context.Context, st Settings) ([]Message, error) {
	// Zonder kanalen of met de regel uit blijft de lijst staan: wie later een
	// kanaal toevoegt, hoort meteen wat nu plat ligt.
	if s.Down == nil || !st.Rules.ServiceDown || len(st.Channels) == 0 {
		return nil, nil
	}
	list, err := s.Down(ctx)
	if err != nil {
		return nil, err
	}
	// Een nieuwe lijst: DeleteFunc zou de lijst van de aanroeper wijzigen.
	var keep []DownAlert
	for _, d := range list {
		if d.Key != "" && (st.Rules.Lab || !d.Lab) {
			keep = append(keep, d)
		}
	}
	list = keep
	var old []string
	if err := s.pool.QueryRow(ctx, `SELECT down_sent FROM notify_settings WHERE id = 1`).Scan(&old); err != nil {
		return nil, err
	}
	now := make([]string, 0, len(list))
	for _, d := range list {
		now = append(now, d.Key)
	}
	slices.Sort(now)
	slices.Sort(old)
	if slices.Equal(now, old) {
		return nil, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE notify_settings SET down_sent = $1 WHERE id = 1 AND down_sent = $2`, now, old)
	if err != nil || tag.RowsAffected() == 0 {
		return nil, err
	}
	link := func(path string) string {
		if st.Rules.Link == "" {
			return ""
		}
		return st.Rules.Link + path
	}
	var out []Message
	for _, d := range list {
		if d.Muted || slices.Contains(old, d.Key) {
			continue
		}
		out = append(out, s.withContext(ctx, st.Rules, Message{Title: "Dienst plat: " + d.Title, Body: d.Body, Level: "critical",
			Event: "service.down", Tags: []string{"rotating_light"}, Link: link(d.Path), At: s.Now(), Cluster: d.Cluster, Node: d.Node,
			Key: d.Key, Resolvable: true, Since: d.Since}))
	}
	if st.Rules.Resolved {
		for _, k := range old {
			if !slices.Contains(now, k) {
				out = append(out, Message{Title: "Werkt weer", Body: resolvedText(k), Level: "info", Event: "service.up",
					Tags: []string{"white_check_mark"}, Link: link("/"), At: s.Now(), Key: k, Resolvable: true, Resolve: true})
			}
		}
	}
	return out, nil
}

// resolvedText zegt in gewone taal wat weer werkt; de sleutel is alles wat
// er nog van over is.
func resolvedText(key string) string {
	switch {
	case strings.HasPrefix(key, "cluster:"):
		return "Een cluster dat plat lag, werkt weer."
	case strings.HasPrefix(key, "guest:"):
		return "Een VM of container die uit stond, draait weer."
	case strings.HasPrefix(key, "ak-outpost:"):
		return "Een Authentik-outpost meldt zich weer: inloggen via die outpost werkt."
	}
	return "Een storing is voorbij."
}

// zabbixMessage maakt de melding van een Zabbix-probleem (backlog 7).
func (s *Service) zabbixMessage(ctx context.Context, r Rules, e audit.Entry, envs map[string]string, m Message) (Message, bool) {
	sev, _ := e.Payload["severity"].(float64)
	if r.ZabbixFrom <= 0 || int(sev) < r.ZabbixFrom {
		return m, false
	}
	if e.Action == "zabbix.problem_resolved" && !r.Resolved {
		return m, false
	}
	if e.Cluster != nil && !r.Lab && s.env(ctx, e.Cluster.ID, envs) == "lab" {
		return m, false
	}
	name, _ := e.Payload["name"].(string)
	host, _ := e.Payload["host"].(string)
	label, _ := e.Payload["severity_label"].(string)
	if e.Action == "zabbix.problem_resolved" {
		m.Title = "Zabbix opgelost: " + name
		m.Body = "Op " + host
		if d, ok := e.Payload["duration_s"].(float64); ok && d > 0 {
			m.Body += ", na " + durText(int(d))
		}
		m.Body += "."
		m.Level, m.Tags = "info", []string{"white_check_mark"}
	} else {
		m.Title = "Zabbix (" + label + "): " + name
		m.Body = "Op " + host + ". Bekijk het bij Zabbix → Problemen; daar zie je ook wat ClusterForge vlak ervoor veranderde."
		m.Tags = []string{"rotating_light"}
		if sev >= 5 {
			m.Level = "critical"
		}
	}
	if r.Link != "" {
		m.Link = r.Link + "/zabbix/problemen"
	}
	return m, true
}

// env geeft de omgeving van een cluster, met een kleine cache per ronde.
func (s *Service) env(ctx context.Context, clusterID string, envs map[string]string) string {
	env, ok := envs[clusterID]
	if !ok {
		if id, err := uuid.Parse(clusterID); err == nil {
			if c, err := s.q.GetCluster(ctx, id); err == nil {
				env = string(c.Environment)
			}
		}
		envs[clusterID] = env
	}
	return env
}

// durText zegt een duur als "5 min" of "1 u 2 min".
func durText(sec int) string {
	m := (sec + 30) / 60
	switch {
	case m < 1:
		return fmt.Sprintf("%d s", sec)
	case m < 60:
		return fmt.Sprintf("%d min", m)
	case m%60 == 0:
		return fmt.Sprintf("%d u", m/60)
	}
	return fmt.Sprintf("%d u %d min", m/60, m%60)
}

// ServiceDown is de bron voor Down zoals de server die gebruikt: wat
// servicedown nu als plat ziet (testronde 30/11). Apart, zodat de
// einde-tot-einde-test (backlog 14) dezelfde keten test als de server.
func ServiceDown(q *store.Queries, now func() time.Time) func(ctx context.Context) ([]DownAlert, error) {
	return func(ctx context.Context) ([]DownAlert, error) {
		items, err := servicedown.ListAll(ctx, q, now())
		if err != nil {
			return nil, err
		}
		out := make([]DownAlert, 0, len(items))
		for _, it := range items {
			d := DownAlert{Key: it.Key, Title: it.Title, Body: it.Detail, Path: it.Href, Lab: it.Lab, Cluster: it.Cluster, Node: it.Node,
				Muted: it.Muted}
			if it.Since != nil {
				d.Since = *it.Since
			}
			out = append(out, d)
		}
		return out, nil
	}
}

// CombineDown voegt bronnen van Dienst plat samen (backlog 32: ook een
// Authentik-outpost die zich niet meldt). Een fout van één bron stopt de
// ronde: anders zou wat die bron meldde onterecht "Werkt weer" krijgen.
func CombineDown(srcs ...func(ctx context.Context) ([]DownAlert, error)) func(ctx context.Context) ([]DownAlert, error) {
	return func(ctx context.Context) ([]DownAlert, error) {
		var out []DownAlert
		for _, src := range srcs {
			l, err := src(ctx)
			if err != nil {
				return nil, err
			}
			out = append(out, l...)
		}
		return out, nil
	}
}

// SetDaily zet de bron van het dagoverzicht. Veilig terwijl de lus loopt:
// de server bestaat pas na de start van de meldingen.
func (s *Service) SetDaily(f func(ctx context.Context) (Daily, error)) {
	s.dailyMu.Lock()
	s.daily = f
	s.dailyMu.Unlock()
}

// dailyMessage geeft één keer per dag, vanaf DailyHour, het dagoverzicht.
func (s *Service) dailyMessage(ctx context.Context, st Settings) (Message, bool, error) {
	s.dailyMu.Lock()
	src := s.daily
	s.dailyMu.Unlock()
	if !st.Rules.Daily || src == nil || len(st.Channels) == 0 {
		return Message{}, false, nil
	}
	now := s.Now().In(s.Loc)
	if now.Hour() < DailyHour {
		return Message{}, false, nil
	}
	today := now.Format("2006-01-02")
	tag, err := s.pool.Exec(ctx, `UPDATE notify_settings SET daily_sent_on = $1::date WHERE id = 1 AND daily_sent_on IS DISTINCT FROM $1::date`, today)
	if err != nil || tag.RowsAffected() == 0 {
		return Message{}, false, err
	}
	d, err := src(ctx)
	if err != nil {
		return Message{}, false, err
	}
	return s.withNoise(ctx, dailyText(d, st.Rules.Link, s.Now()), 1), true, nil
}

// RemindRedHours zijn de keuzes voor Rules.RemindRed; 0 is uit.
var RemindRedHours = []int{0, 2, 4, 8, 24}

// SetRemind zet de bron van de herinneringen (backlog 50).
func (s *Service) SetRemind(f func(ctx context.Context, after time.Duration, repeat bool) ([]Reminder, error)) {
	s.dailyMu.Lock()
	s.remind = f
	s.dailyMu.Unlock()
}

// remindMessage geeft één melding met de rode regels die al RemindRed uur
// openstaan. De bron zet ze meteen op herinnerd, zodat er per regel maar
// één herinnering komt, ook met twee servers.
func (s *Service) remindMessage(ctx context.Context, st Settings) (Message, bool, error) {
	s.dailyMu.Lock()
	src := s.remind
	s.dailyMu.Unlock()
	if st.Rules.RemindRed <= 0 || src == nil || len(st.Channels) == 0 {
		return Message{}, false, nil
	}
	titles, err := src(ctx, time.Duration(st.Rules.RemindRed)*time.Hour, st.Rules.RemindRepeat)
	if err != nil || len(titles) == 0 {
		return Message{}, false, err
	}
	return remindText(titles, st.Rules.RemindRed, st.Rules.Link, s.Now()), true, nil
}

// Reminder is een rode regel voor een herinnering; Since is sinds wanneer
// hij onafgebroken openstaat (backlog 96), nul als dat niet gekend is.
type Reminder struct {
	Title string
	Since time.Time
}

// redFor zegt hoe lang een regel al rood is: in uren tot twee dagen,
// daarna in dagen.
func redFor(d time.Duration) string {
	if d < 48*time.Hour {
		return plural(max(1, int(d.Hours())), "uur", "uur")
	}
	return daysAgo(d)
}

func remindText(titles []Reminder, hours int, link string, at time.Time) Message {
	m := Message{Level: "warning", Event: "remind", Tags: []string{"hourglass"}, At: at,
		Title: fmt.Sprintf("Nog altijd rood na %d uur", hours)}
	if len(titles) > 1 {
		m.Title = fmt.Sprintf("%d regels nog altijd rood na %d uur", len(titles), hours)
	}
	lines := make([]string, 0, len(titles)+1)
	for _, t := range titles {
		l := "- " + t.Title
		if !t.Since.IsZero() && at.After(t.Since) {
			l += " (al " + redFor(at.Sub(t.Since)) + " rood)"
		}
		lines = append(lines, l)
	}
	lines = append(lines, "Zie Wat moet ik doen; je kunt een regel daar ook wegzetten.")
	m.Body = strings.Join(lines, "\n")
	if link != "" {
		m.Link = link + "/"
	}
	return m
}

// SetWeekly zet de bron van de weekmelding (backlog 26).
func (s *Service) SetWeekly(f func(ctx context.Context, now time.Time) (Weekly, error)) {
	s.dailyMu.Lock()
	s.weekly = f
	s.dailyMu.Unlock()
}

// weeklyMessage geeft één keer per week, op maandag vanaf DailyHour, de
// link naar het weekrapport van de week ervoor.
func (s *Service) weeklyMessage(ctx context.Context, st Settings) (Message, bool, error) {
	s.dailyMu.Lock()
	src := s.weekly
	s.dailyMu.Unlock()
	if !st.Rules.Weekly || src == nil || len(st.Channels) == 0 {
		return Message{}, false, nil
	}
	now := s.Now().In(s.Loc)
	if now.Weekday() != time.Monday || now.Hour() < DailyHour {
		return Message{}, false, nil
	}
	today := now.Format("2006-01-02")
	tag, err := s.pool.Exec(ctx, `UPDATE notify_settings SET weekly_sent_on = $1::date WHERE id = 1 AND weekly_sent_on IS DISTINCT FROM $1::date`, today)
	if err != nil || tag.RowsAffected() == 0 {
		return Message{}, false, err
	}
	w, err := src(ctx, s.Now())
	if err != nil {
		return Message{}, false, err
	}
	return s.withNoise(ctx, weeklyText(w, st.Rules.Link, s.Now()), 7), true, nil
}

// weeklyText zet de weekmelding in gewone taal.
func weeklyText(w Weekly, link string, at time.Time) Message {
	m := Message{Title: "Weekrapport ClusterForge", Level: "info", Event: "weekly", Tags: []string{"bar_chart"}, At: at}
	if !w.Problems {
		m.Title = "Weekrapport ClusterForge: rustige week"
	}
	lines := append([]string{}, w.Lines...)
	if w.ChainHead != "" {
		lines = append(lines, fmt.Sprintf("Logboek: kop van de keten na zegel %d is %s. Bewaar deze melding: zo valt een herrekend logboek later op (Logboek → Echtheid).", w.ChainSeq, w.ChainHead))
	}
	if link != "" {
		m.Link = link + "/rapporten/week?week=" + w.Week
		lines = append(lines, "Het volledige rapport (afdrukbaar): "+m.Link)
	}
	m.Body = strings.Join(lines, "\n")
	return m
}

// dailyText zet het dagoverzicht in gewone taal.
func dailyText(d Daily, link string, at time.Time) Message {
	m := Message{Title: "Dagoverzicht ClusterForge", Level: "info", Event: "daily", Tags: []string{"sunny"}, At: at}
	var lines []string
	if len(d.Down) > 0 {
		lines = append(lines, fmt.Sprintf("Nu plat (%d): %s", len(d.Down), strings.Join(d.Down, "; ")))
	} else {
		lines = append(lines, "Nu ligt niets plat.")
	}
	var day []string
	if d.WentDown > 0 {
		day = append(day, plural(d.WentDown, "keer een cluster plat", "keer een cluster plat"))
	}
	if d.FailedJobs > 0 {
		day = append(day, plural(d.FailedJobs, "mislukte taak", "mislukte taken"))
	}
	if len(day) > 0 {
		lines = append(lines, "Voorbije 24 uur: "+strings.Join(day, ", ")+".")
	} else {
		lines = append(lines, "Voorbije 24 uur: geen uitval en geen mislukte taken.")
	}
	if d.Incidents > 0 {
		lines = append(lines, plural(d.Incidents, "incident staat open.", "incidenten staan open."))
	}
	if d.AttentionTotal > 0 {
		lines = append(lines, fmt.Sprintf("Wat moet ik doen (%d):", d.AttentionTotal))
		for _, a := range d.Attention {
			lines = append(lines, "- "+a)
		}
		if d.AttentionTotal > len(d.Attention) {
			lines = append(lines, fmt.Sprintf("… en nog %d", d.AttentionTotal-len(d.Attention)))
		}
	} else {
		lines = append(lines, "Wat moet ik doen: niets.")
	}
	if len(d.Week) > 0 {
		lines = append(lines, "Binnen een week:")
		for _, w := range d.Week {
			lines = append(lines, "- "+w)
		}
	}
	if len(d.Oldest) > 0 {
		lines = append(lines, "Staat het langst open:")
		for _, o := range d.Oldest {
			lines = append(lines, "- "+o.Title+" (sinds "+daysAgo(at.Sub(o.Since))+")")
		}
	}
	if len(d.API) > 0 {
		lines = append(lines, "API:")
		for _, a := range d.API {
			lines = append(lines, "- "+a)
		}
	}
	if len(d.Monitoring) > 0 {
		lines = append(lines, "Bewaking:")
		for _, m := range d.Monitoring {
			lines = append(lines, "- "+m)
		}
	}
	if len(d.Security) > 0 {
		lines = append(lines, "Nieuwe beveiligingsbevindingen:")
		for _, f := range d.Security {
			lines = append(lines, "- "+f)
		}
	}
	if d.ChainHead != "" {
		lines = append(lines, fmt.Sprintf("Logboek: kop van de keten na zegel %d is %s.", d.ChainSeq, d.ChainHead))
	}
	if len(d.Down) == 0 && d.WentDown == 0 && d.FailedJobs == 0 && d.AttentionTotal == 0 {
		m.Title = "Dagoverzicht ClusterForge: alles in orde"
	}
	m.Body = strings.Join(lines, "\n")
	if link != "" {
		m.Link = link + "/"
	}
	return m
}

// daysAgo zegt een duur van minstens een dag in hele dagen.
func daysAgo(d time.Duration) string {
	return plural(max(1, int(d.Hours()/24)), "dag", "dagen")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// mail sends a message to the addresses of a mail channel.
func (s *Service) mail(ctx context.Context, sec Secret, m Message) error {
	to, err := MailAddresses(sec.URL)
	if err != nil {
		return err
	}
	if s.Mailer == nil {
		return errors.New("mailen kan niet: ClusterForge kent geen Postfix-relay")
	}
	return s.Mailer(ctx, to, m)
}

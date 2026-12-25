// Package aiops is de AI van ClusterForge met een lokaal model (plugin ai): een assistent bij "Wat moet ik doen" die vragen over
// ClusterForge beantwoordt en acties voorstelt, en een AI-scan die de hele
// toestand leest, de impact inschat en fixes voorstelt.
//
// Het model draait in Ollama op de AI-machine (LokaleAI-1, CT 151), die
// elders beheerd wordt: ClusterForge leest alleen /api/version, /api/tags en
// /api/ps en stelt vragen met /api/chat, met het ingestelde model en de
// ingestelde contextgrootte. Het laadt nooit een ander model: staat er een
// ander model in de GPU, dan wacht het. De GPU is in tijdsloten verdeeld;
// vragen en scans wachten in een wachtrij tot een venster van ClusterForge
// open is, en elk antwoord stopt uiterlijk als het venster sluit.
//
// De AI voert niets zelf uit. Een voorgestelde actie komt in ai_actions en
// gebeurt pas als een beheerder ze bevestigt (zie actions.go). Alles wat de
// AI leest, vraagt, voorstelt of doet, komt in het auditlog ai_audit; de
// voorstellen, bevestigingen en weigeringen ook in het gewone logboek.
//
// ClusterForge werkt volledig zonder deze plugin: niets in de kern hangt
// ervan af, en staat de plugin uit, dan draait de wachtrij niet.
package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/textcut"
)

// Grenzen.
const (
	// MinRun: korter dan dit in een venster begint ClusterForge geen
	// antwoord meer.
	MinRun = 60 * time.Second
	// MaxQuestion is de langste vraag in tekens.
	MaxQuestion = 4000
	// MaxAttempts: zo vaak mag een vraag door een gesloten venster of een
	// fout van Ollama opnieuw in de wachtrij.
	MaxAttempts = 3
	// MaxQueued: zoveel vragen en scans mogen samen wachten.
	MaxQueued = 20
	// ActionTTL: zo lang blijft een voorstel staan.
	ActionTTL = 24 * time.Hour
	// AuditRetention: zo lang blijft het auditlog.
	AuditRetention = 90 * 24 * time.Hour
	// JobRetention: zo lang blijven klare vragen en scans in de wachtrij.
	JobRetention = 30 * 24 * time.Hour
	// stale: een lopende vraag zonder hartslag is van een gestopte server.
	stale = 2 * time.Minute
)

// Fouten.
var (
	ErrForbidden  = errors.New("de AI-assistent is alleen voor beheerders; een beheerder kan viewers toelaten bij AI-assistent → Instellingen")
	ErrBusy       = errors.New("de AI is in dit gesprek nog met een vraag bezig; wacht op het antwoord of annuleer het")
	ErrQueueFull  = errors.New("de wachtrij van de AI is vol; wacht tot de vragen ervoor klaar zijn")
	ErrNotPending = errors.New("deze actie wacht niet meer op een bevestiging")
)

// Source is wie de AI gebruikt: de assistent of de scan (voor een
// gebruiker), een API-token, of een beheerder in de webinterface.
type Source struct {
	Kind      string // assistant, scan, api, gui
	UserID    *uuid.UUID
	TokenID   *uuid.UUID
	TokenName string
	JobID     *uuid.UUID
	IP        string
}

// Snapshot is de toestand van ClusterForge in delen, voor de scan en de
// API. Elk deel heeft regels; wat niet in de context past, valt weg.
type Snapshot struct {
	Taken    time.Time
	Sections []Section
}

type Section struct {
	Title string
	Lines []string
	// Logs: het deel komt uit de logs van de nodes; de AI-API geeft het
	// alleen met de scope ai.logs.
	Logs bool
}

// Service is de AI met zijn wachtrij.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	Now  func() time.Time
	// HTTP is de client voor Ollama (een test zet een nagespeelde).
	HTTP *http.Client
	// Tools zijn de leestools; Resolver zoekt de namen van acties op;
	// Snapshot geeft de toestand voor de scan; Brief een korte context voor
	// een vraag. De HTTP-server zet ze.
	Tools    []ReadTool
	Resolver Resolver
	Snapshot func(ctx context.Context) (Snapshot, error)
	Brief    func(ctx context.Context, c assistant.Caller) (string, error)
	// CallerOf geeft de aanroeper voor een gebruiker (met zijn rol).
	CallerOf func(ctx context.Context, user *uuid.UUID) (assistant.Caller, error)
	// RouteOff zegt of een route van de API bij een plugin hoort die uit
	// staat.
	RouteOff func(route string) bool
	// Poll is hoe vaak de wachtrij kijkt als er iets wacht.
	Poll time.Duration
	// MinRun: zie de constante; een test zet hem lager.
	MinRun time.Duration
	// Box versleutelt de API-sleutel van het cloudmodel (nil: geen cloud).
	Box *secrets.Box
	// CloudBaseURL: een ander adres voor de API van Anthropic (tests).
	CloudBaseURL string
	// TakeSnapshot neemt een Proxmox-snapshot van de gast achter een node
	// vóór een fix (naam; ok false: de node heeft geen Proxmox-gast). De
	// HTTP-server zet hem.
	TakeSnapshot func(ctx context.Context, node uuid.UUID) (name string, ok bool, err error)
	// Language geeft de taal van de installatie (en, nl) voor de tekst van
	// de diagnose; nil = Nederlands.
	Language func(ctx context.Context) string

	kick chan struct{}

	mu        sync.Mutex
	gate      Gate
	running   map[uuid.UUID]context.CancelFunc
	tags      []ModelInfo
	tagsAt    time.Time
	lastPrune time.Time
	// cveAt: de laatste keer dat de planning van de CVE-check keek.
	cveAt time.Time
	// Het cloudmodel: laatst gecontroleerd (model, tijd) en zijn context.
	cloudOK  string
	cloudAt  time.Time
	cloudCtx int
}

func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Service {
	return &Service{
		pool: pool, ev: ev, log: log, Now: time.Now, Poll: 10 * time.Second, MinRun: MinRun,
		HTTP:    &http.Client{Transport: &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, ResponseHeaderTimeout: time.Hour, IdleConnTimeout: 90 * time.Second}},
		kick:    make(chan struct{}, 1),
		running: map[uuid.UUID]context.CancelFunc{},
	}
}

// Kick laat de wachtrij meteen kijken.
func (s *Service) Kick() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (s *Service) ollama(st Settings) Ollama { return Ollama{BaseURL: st.OllamaURL, HTTP: s.HTTP} }

// --- het venster en Ollama ---

// Gate is of ClusterForge nu een vraag aan het model mag stellen, en
// waarom niet.
type Gate struct {
	OK      bool
	Why     string
	Checked time.Time
	// WindowOpen: het GPU-venster van ClusterForge is nu open.
	WindowOpen bool
	// Closes: wanneer het venster sluit (nul: geen vensters).
	Closes time.Time
	// NextOpen: wanneer het volgende venster opent.
	NextOpen  time.Time
	Reachable bool
	Version   string
	// Models: de modellen op de AI-machine; ModelPresent: het ingestelde
	// staat erbij.
	Models       []ModelInfo
	ModelPresent bool
	Loaded       []Loaded
	// NumCtx is de contextgrootte voor de volgende vraag: die van het
	// geladen model als dat de ingestelde model is (anders herlaadt Ollama
	// het), anders de ingestelde.
	NumCtx int
}

// modelName vult :latest aan zoals Ollama.
func modelName(m string) string {
	if !strings.Contains(m, ":") {
		return m + ":latest"
	}
	return m
}

// Check kijkt of een vraag nu kan: het venster, Ollama, het model, en of
// er geen ander model in de GPU staat.
func (s *Service) Check(ctx context.Context, st Settings) Gate {
	if st.Killed() {
		return Gate{Checked: s.Now(), NumCtx: st.NumCtx, Why: "de kill-switch staat aan: de AI doet niets tot een beheerder hem uitzet"}
	}
	if st.Cloud() {
		return s.checkCloud(ctx, st)
	}
	now := s.Now()
	ws := st.ParsedWindows()
	g := Gate{Checked: now, NumCtx: st.NumCtx}
	open, closes := ws.Open(now)
	g.WindowOpen, g.Closes = open, closes
	if !open {
		g.NextOpen = ws.Next(now)
	}
	o := s.ollama(st)
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	loaded, err := o.PS(cctx)
	if err != nil {
		g.Why = "Ollama op " + st.OllamaURL + " antwoordt niet: " + shortErr(err)
		return g
	}
	g.Reachable, g.Loaded = true, loaded
	if v, err := o.Version(cctx); err == nil {
		g.Version = v
	}
	g.Models = s.models(cctx, o, now)
	want := modelName(st.Model)
	g.ModelPresent = slices.ContainsFunc(g.Models, func(m ModelInfo) bool { return modelName(m.Name) == want })
	if !g.ModelPresent && len(g.Models) > 0 {
		g.Why = "het model " + st.Model + " staat niet op de AI-machine; ClusterForge haalt of laadt zelf geen modellen"
		return g
	}
	for _, l := range loaded {
		if modelName(l.Name) != want {
			g.Why = "er staat een ander model in de GPU (" + l.Name + "); ClusterForge laadt geen ander model en wacht tot het weg is"
			return g
		}
		if l.Context > 0 {
			g.NumCtx = l.Context
		}
	}
	if !open {
		g.Why = describeWait(ws, now)
		return g
	}
	if !closes.IsZero() && closes.Sub(now) < s.MinRun {
		g.Why = fmt.Sprintf("het venster sluit om :%02d, te kort voor een antwoord; het volgende opent om :%02d",
			closes.Minute(), ws.Next(closes).Minute())
		g.NextOpen = ws.Next(closes)
		return g
	}
	g.OK = true
	return g
}

// models leest de modellen hoogstens elke 5 minuten.
func (s *Service) models(ctx context.Context, o Ollama, now time.Time) []ModelInfo {
	s.mu.Lock()
	if now.Sub(s.tagsAt) < 5*time.Minute && s.tags != nil {
		out := s.tags
		s.mu.Unlock()
		return out
	}
	s.mu.Unlock()
	tags, err := o.Tags(ctx)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	s.tags, s.tagsAt = tags, now
	s.mu.Unlock()
	return tags
}

func shortErr(err error) string {
	var oe *OllamaError
	if errors.As(err, &oe) {
		return oe.Error()
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "geen antwoord binnen de tijd"
	}
	msg := err.Error()
	if i := strings.LastIndex(msg, ": "); i > 0 && strings.Contains(msg, "dial") {
		msg = msg[i+2:]
	}
	return msg
}

// GateNow geeft de laatste stand, of kijkt opnieuw als die ouder is dan
// maxAge (de webinterface vraagt hem elke paar seconden).
func (s *Service) GateNow(ctx context.Context, maxAge time.Duration) (Gate, error) {
	g := s.LastGate()
	if !g.Checked.IsZero() && s.Now().Sub(g.Checked) < maxAge {
		return g, nil
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return Gate{}, err
	}
	g = s.Check(ctx, st)
	s.setGate(g)
	return g, nil
}

// LastGate is de laatste stand van de wachtrij.
func (s *Service) LastGate() Gate {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.gate
}

// SetGate bewaart een stand (een test van de verbinding met de bewaarde
// instellingen).
func (s *Service) SetGate(g Gate) { s.setGate(g) }

func (s *Service) setGate(g Gate) {
	s.mu.Lock()
	s.gate = g
	s.mu.Unlock()
}

// --- toegang ---

// CanAsk zegt of c vragen mag stellen.
func (s *Service) CanAsk(ctx context.Context, c assistant.Caller) error {
	if c.System || c.Principal.User.Role == "admin" {
		return nil
	}
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if !st.ViewerAccess {
		return ErrForbidden
	}
	return nil
}

func admin(c assistant.Caller) bool { return c.System || c.Principal.User.Role == "admin" }

// --- auditlog ---

// AuditEntry is één regel van het auditlog.
type AuditEntry struct {
	ID        int64
	At        time.Time
	Source    string
	Kind      string
	Tool      string
	Args      any
	OK        bool
	Status    int
	Error     string
	Duration  time.Duration
	UserID    *uuid.UUID
	Username  string
	TokenID   *uuid.UUID
	TokenName string
	JobID     *uuid.UUID
	ActionID  *uuid.UUID
	IP        string
}

func (s *Service) audit(ctx context.Context, e AuditEntry) {
	if e.Source == "" {
		e.Source = "gui"
	}
	args := []byte("{}")
	switch v := e.Args.(type) {
	case nil:
	case json.RawMessage:
		if json.Valid(v) {
			args = v
		}
	default:
		if b, err := json.Marshal(v); err == nil {
			args = b
		}
	}
	if len(args) > 4096 {
		b, _ := json.Marshal(map[string]any{"afgekapt": string(args[:4000])})
		args = b
	}
	e.Error = textcut.At(e.Error, 1000)
	// Een audit mag niet mislukken omdat de vraag afgebroken werd.
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := s.pool.Exec(actx, `INSERT INTO ai_audit (source, kind, tool, args, ok, status, error, duration_ms, user_id, token_id, token_name, job_id, action_id, ip)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)`,
		e.Source, e.Kind, e.Tool, args, e.OK, e.Status, e.Error, int(e.Duration/time.Millisecond), e.UserID, e.TokenID, e.TokenName,
		e.JobID, e.ActionID, e.IP)
	if err != nil {
		s.log.WarnContext(ctx, "AI-auditlog schrijven mislukt", "err", err)
	}
}

// Audit schrijft een regel van buiten het pakket (de API, de webinterface).
func (s *Service) Audit(ctx context.Context, e AuditEntry) { s.audit(ctx, e) }

// AuditList geeft het auditlog, nieuwste eerst; before is het id van de
// laatste regel van de vorige pagina (0: begin). Met token alleen de
// regels van dat API-token.
func (s *Service) AuditList(ctx context.Context, before int64, limit int, token *uuid.UUID) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT a.id, a.at, a.source, a.kind, a.tool, a.args, a.ok, a.status, a.error, a.duration_ms,
		a.user_id, coalesce(u.username, ''), a.token_id, a.token_name, a.job_id, a.action_id, a.ip
		FROM ai_audit a LEFT JOIN users u ON u.id = a.user_id
		WHERE ($1 = 0 OR a.id < $1) AND ($3::uuid IS NULL OR a.token_id = $3) ORDER BY a.id DESC LIMIT $2`, before, limit, token)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var args []byte
		var ms int
		if err := rows.Scan(&e.ID, &e.At, &e.Source, &e.Kind, &e.Tool, &args, &e.OK, &e.Status, &e.Error, &ms, &e.UserID, &e.Username,
			&e.TokenID, &e.TokenName, &e.JobID, &e.ActionID, &e.IP); err != nil {
			return nil, err
		}
		e.Args = json.RawMessage(args)
		e.Duration = time.Duration(ms) * time.Millisecond
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Service) event(ctx context.Context, actor events.Actor, id, action string, payload map[string]any) {
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "ai_action", SubjectID: id, Action: action, Payload: payload}); err != nil {
		s.log.WarnContext(ctx, "AI: logboek schrijven mislukt", "action", action, "err", err)
	}
}

func ptr[T any](v T) *T { return &v }

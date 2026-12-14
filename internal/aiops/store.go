package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/assistant"
	"github.com/Jonasz1996/clusterforge/internal/events"
)

// --- de wachtrij ---

// Job is een vraag of scan in de wachtrij.
type Job struct {
	ID             uuid.UUID
	Kind           string
	Status         string
	UserID         *uuid.UUID
	ConversationID *uuid.UUID
	Input          string
	Attempts       int
	Error          string
	ResultID       *uuid.UUID
	CreatedAt      time.Time
	Deadline       time.Time
	StartedAt      *time.Time
	FinishedAt     *time.Time
	// Position is de plaats in de wachtrij (1 = de volgende), 0 als hij
	// niet wacht.
	Position int
	// Waiting zegt waarop een wachtende vraag wacht.
	Waiting string
	// Progress is wat een lopende vraag nu doet.
	Progress Progress
}

const jobCols = `id, kind, status, user_id, conversation_id, input, attempts, error, result_id, created_at, deadline, started_at, finished_at, state`

func scanJob(row pgx.Row) (Job, error) {
	var j Job
	var state []byte
	err := row.Scan(&j.ID, &j.Kind, &j.Status, &j.UserID, &j.ConversationID, &j.Input, &j.Attempts, &j.Error, &j.ResultID,
		&j.CreatedAt, &j.Deadline, &j.StartedAt, &j.FinishedAt, &state)
	if err == nil && j.Status == "running" {
		_ = json.Unmarshal(state, &j.Progress)
	}
	return j, err
}

func (s *Service) enqueue(ctx context.Context, kind string, user *uuid.UUID, conv *uuid.UUID, input string) (Job, error) {
	st, err := s.Settings(ctx)
	if err != nil {
		return Job{}, err
	}
	if st.Killed() {
		return Job{}, ErrKilled
	}
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ai_jobs WHERE status IN ('queued', 'running')`).Scan(&n); err != nil {
		return Job{}, err
	}
	if n >= MaxQueued {
		return Job{}, ErrQueueFull
	}
	j, err := scanJob(s.pool.QueryRow(ctx, `INSERT INTO ai_jobs (kind, user_id, conversation_id, input, deadline)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+jobCols, kind, user, conv, input, s.Now().Add(st.MaxWait)))
	if err != nil {
		return Job{}, err
	}
	s.Kick()
	return s.decorate(ctx, j)
}

// Job geeft een vraag of scan met zijn plaats in de wachtrij.
func (s *Service) Job(ctx context.Context, id uuid.UUID) (Job, error) {
	j, err := scanJob(s.pool.QueryRow(ctx, `SELECT `+jobCols+` FROM ai_jobs WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, err
	}
	return s.decorate(ctx, j)
}

func (s *Service) decorate(ctx context.Context, j Job) (Job, error) {
	if j.Status != "queued" {
		return j, nil
	}
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ai_jobs WHERE status IN ('queued', 'running') AND created_at <= $1`,
		j.CreatedAt).Scan(&j.Position); err != nil {
		return j, err
	}
	g := s.LastGate()
	switch {
	case !g.Checked.IsZero() && !g.OK:
		j.Waiting = g.Why
	case j.Position > 1:
		j.Waiting = fmt.Sprintf("plaats %d in de wachtrij", j.Position)
	default:
		j.Waiting = "begint zo"
	}
	return j, nil
}

// CancelJob annuleert een wachtende of lopende vraag of scan van c.
func (s *Service) CancelJob(ctx context.Context, c assistant.Caller, id uuid.UUID) (Job, error) {
	j, err := s.Job(ctx, id)
	if err != nil {
		return Job{}, err
	}
	if !admin(c) && (j.UserID == nil || *j.UserID != c.Principal.User.ID) {
		return Job{}, ErrNotFound
	}
	if j.Status != "queued" && j.Status != "running" {
		return j, nil
	}
	if _, err := s.pool.Exec(ctx, `UPDATE ai_jobs SET status = 'canceled', error = 'geannuleerd', finished_at = now()
		WHERE id = $1 AND status IN ('queued', 'running')`, id); err != nil {
		return Job{}, err
	}
	s.mu.Lock()
	if cancel, ok := s.running[id]; ok {
		cancel()
	}
	s.mu.Unlock()
	return s.Job(ctx, id)
}

// QueueStats is het aantal wachtende en lopende vragen.
func (s *Service) QueueStats(ctx context.Context) (queued, running int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status = 'queued'), count(*) FILTER (WHERE status = 'running')
		FROM ai_jobs WHERE status IN ('queued', 'running')`).Scan(&queued, &running)
	return queued, running, err
}

// --- gesprekken ---

// Conversation is een gesprek met de assistent.
type Conversation struct {
	ID        uuid.UUID
	UserID    *uuid.UUID
	Title     string
	CreatedAt time.Time
	UpdatedAt time.Time
	Messages  []ChatMessage
	Actions   []Action
	// Job is de vraag die nog wacht of loopt.
	Job *Job
}

// ChatMessage is een vraag of antwoord.
type ChatMessage struct {
	ID        int64
	Role      string
	Content   string
	Meta      MessageMeta
	CreatedAt time.Time
}

// MessageMeta zegt bij een antwoord wat de AI deed.
type MessageMeta struct {
	Model   string     `json:"model,omitempty"`
	Rounds  int        `json:"rounds,omitempty"`
	Reads   []ReadNote `json:"reads,omitempty"`
	Actions []string   `json:"actions,omitempty"`
	Notes   []string   `json:"notes,omitempty"`
	// Seconds is hoe lang het model rekende.
	Seconds float64 `json:"seconds,omitempty"`
}

// ReadNote is een tool die de AI las.
type ReadNote struct {
	Tool  string          `json:"tool"`
	Input json.RawMessage `json:"input,omitempty"`
	OK    bool            `json:"ok"`
	Error string          `json:"error,omitempty"`
}

func title(q string) string {
	q = strings.Join(strings.Fields(q), " ")
	if utf8.RuneCountInString(q) > 80 {
		q = string([]rune(q)[:79]) + "…"
	}
	return q
}

// Conversations geeft de gesprekken van c, nieuwste eerst.
func (s *Service) Conversations(ctx context.Context, c assistant.Caller) ([]Conversation, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, user_id, title, created_at, updated_at FROM ai_conversations
		WHERE user_id IS NOT DISTINCT FROM $1 ORDER BY updated_at DESC LIMIT 50`, userOf(c))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Conversation{}
	for rows.Next() {
		var cv Conversation
		if err := rows.Scan(&cv.ID, &cv.UserID, &cv.Title, &cv.CreatedAt, &cv.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, cv)
	}
	return out, rows.Err()
}

func userOf(c assistant.Caller) *uuid.UUID {
	if c.System {
		return nil
	}
	return ptr(c.Principal.User.ID)
}

// Conversation geeft een gesprek van c met berichten, voorstellen en de
// vraag die nog loopt.
func (s *Service) Conversation(ctx context.Context, c assistant.Caller, id uuid.UUID) (Conversation, error) {
	var cv Conversation
	err := s.pool.QueryRow(ctx, `SELECT id, user_id, title, created_at, updated_at FROM ai_conversations
		WHERE id = $1 AND user_id IS NOT DISTINCT FROM $2`, id, userOf(c)).Scan(&cv.ID, &cv.UserID, &cv.Title, &cv.CreatedAt, &cv.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, ErrNotFound
	}
	if err != nil {
		return Conversation{}, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id, role, content, meta, created_at FROM ai_messages WHERE conversation_id = $1 ORDER BY id`, id)
	if err != nil {
		return Conversation{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var m ChatMessage
		var meta []byte
		if err := rows.Scan(&m.ID, &m.Role, &m.Content, &meta, &m.CreatedAt); err != nil {
			return Conversation{}, err
		}
		_ = json.Unmarshal(meta, &m.Meta)
		cv.Messages = append(cv.Messages, m)
	}
	if err := rows.Err(); err != nil {
		return Conversation{}, err
	}
	if cv.Actions, err = s.Actions(ctx, ActionFilter{ConversationID: &id, Limit: 100}); err != nil {
		return Conversation{}, err
	}
	j, err := scanJob(s.pool.QueryRow(ctx, `SELECT `+jobCols+` FROM ai_jobs WHERE conversation_id = $1 ORDER BY created_at DESC LIMIT 1`, id))
	if err == nil {
		if j, err = s.decorate(ctx, j); err == nil {
			cv.Job = &j
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return Conversation{}, err
	}
	return cv, nil
}

// DeleteConversation wist een gesprek van c.
func (s *Service) DeleteConversation(ctx context.Context, c assistant.Caller, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM ai_conversations WHERE id = $1 AND user_id IS NOT DISTINCT FROM $2`, id, userOf(c))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Ask stelt een vraag: in een bestaand gesprek (conv) of een nieuw. De
// vraag komt in de wachtrij; het antwoord komt in het gesprek.
func (s *Service) Ask(ctx context.Context, c assistant.Caller, conv *uuid.UUID, question string) (Conversation, error) {
	question = strings.TrimSpace(question)
	switch {
	case question == "":
		return Conversation{}, ValidationError{"question", "stel een vraag"}
	case utf8.RuneCountInString(question) > MaxQuestion:
		return Conversation{}, ValidationError{"question", fmt.Sprintf("een vraag heeft hoogstens %d tekens", MaxQuestion)}
	}
	if err := s.CanAsk(ctx, c); err != nil {
		return Conversation{}, err
	}
	if st, err := s.Settings(ctx); err != nil {
		return Conversation{}, err
	} else if st.Killed() {
		return Conversation{}, ErrKilled
	}
	var id uuid.UUID
	if conv == nil {
		if err := s.pool.QueryRow(ctx, `INSERT INTO ai_conversations (user_id, title) VALUES ($1, $2) RETURNING id`,
			userOf(c), title(question)).Scan(&id); err != nil {
			return Conversation{}, err
		}
	} else {
		cur, err := s.Conversation(ctx, c, *conv)
		if err != nil {
			return Conversation{}, err
		}
		if cur.Job != nil && (cur.Job.Status == "queued" || cur.Job.Status == "running") {
			return Conversation{}, ErrBusy
		}
		id = cur.ID
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO ai_messages (conversation_id, role, content) VALUES ($1, 'user', $2)`, id, question); err != nil {
		return Conversation{}, err
	}
	if _, err := s.pool.Exec(ctx, `UPDATE ai_conversations SET updated_at = now() WHERE id = $1`, id); err != nil {
		return Conversation{}, err
	}
	if _, err := s.enqueue(ctx, "ask", userOf(c), &id, question); err != nil {
		return Conversation{}, err
	}
	return s.Conversation(ctx, c, id)
}

// StartScan zet een AI-scan in de wachtrij (alleen beheerders).
func (s *Service) StartScan(ctx context.Context, c assistant.Caller) (Job, error) {
	return s.startScan(ctx, c, "scan")
}

// StartDiagnose zet een AI-diagnose van het hele systeem in de wachtrij
// (plugin ai-diagnose, alleen beheerders).
func (s *Service) StartDiagnose(ctx context.Context, c assistant.Caller) (Job, error) {
	return s.startScan(ctx, c, "diagnose")
}

func (s *Service) startScan(ctx context.Context, c assistant.Caller, kind string) (Job, error) {
	if !admin(c) {
		return Job{}, ErrForbidden
	}
	var busy bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ai_jobs WHERE kind = $1 AND status IN ('queued', 'running'))`, kind).Scan(&busy); err != nil {
		return Job{}, err
	}
	if busy {
		return Job{}, ErrBusy
	}
	return s.enqueue(ctx, kind, userOf(c), nil, "")
}

// --- voorstellen ---

// Action is een actie die de AI voorstelde.
type Action struct {
	ID             uuid.UUID
	Source         string
	Tool           string
	Title          string
	Reason         string
	Risk           string
	Args           json.RawMessage
	Method         string
	Path           string
	Body           json.RawMessage
	ConfirmFields  []string
	UserID         *uuid.UUID
	TokenID        *uuid.UUID
	TokenName      string
	ConversationID *uuid.UUID
	ScanID         *uuid.UUID
	Status         string
	DecidedBy      *uuid.UUID
	DecidedByName  string
	DecidedAt      *time.Time
	ResultStatus   *int32
	Result         json.RawMessage
	JobID          *uuid.UUID
	CreatedAt      time.Time
	ExpiresAt      time.Time
	// Backup: de snapshot vóór de fix ({"snapshot", "node"}), of
	// {"skipped": reden}; nil als er geen nodig was.
	Backup json.RawMessage
	// Disruptive en Lockout uit de catalogus, voor de webinterface.
	Disruptive bool
	Lockout    bool
}

const actionCols = `a.id, a.source, a.tool, a.title, a.reason, a.risk, a.args, a.method, a.path, a.body, a.user_id, a.token_id,
	coalesce(t.name, ''), a.conversation_id, a.scan_id, a.status, a.decided_by, coalesce(u.username, ''), a.decided_at, a.result_status, a.result, a.job_id,
	a.created_at, a.expires_at, a.backup`

func scanAction(row pgx.Row) (Action, error) {
	var a Action
	var args, body, result, backup []byte
	err := row.Scan(&a.ID, &a.Source, &a.Tool, &a.Title, &a.Reason, &a.Risk, &args, &a.Method, &a.Path, &body, &a.UserID, &a.TokenID,
		&a.TokenName, &a.ConversationID, &a.ScanID, &a.Status, &a.DecidedBy, &a.DecidedByName, &a.DecidedAt, &a.ResultStatus, &result, &a.JobID,
		&a.CreatedAt, &a.ExpiresAt, &backup)
	a.Args, a.Body, a.Result, a.Backup = args, body, result, backup
	if spec, ok := FindAction(a.Tool); ok {
		a.ConfirmFields = spec.ConfirmFields
		a.Disruptive, a.Lockout = disruptive(spec, a), spec.Lockout
	}
	return a, err
}

// ActionFilter kiest voorstellen.
type ActionFilter struct {
	Status         string
	ConversationID *uuid.UUID
	ScanID         *uuid.UUID
	// ScanIDs: de voorstellen van deze scans (de lijst van scans).
	ScanIDs []uuid.UUID
	TokenID *uuid.UUID
	Limit   int
}

func (s *Service) expire(ctx context.Context) {
	if _, err := s.pool.Exec(ctx, `UPDATE ai_actions SET status = 'expired' WHERE status = 'pending' AND expires_at < now()`); err != nil {
		s.log.WarnContext(ctx, "AI: verlopen voorstellen", "err", err)
	}
	// Een actie die nog liep toen de server stopte, blijft niet op lopend
	// staan (een aanroep duurt seconden, geen half uur).
	if _, err := s.pool.Exec(ctx, `UPDATE ai_actions SET status = 'failed', result = jsonb_build_object('message',
		'onderbroken: de server stopte tijdens het uitvoeren; kijk na of de actie toch gebeurde')
		WHERE status = 'running' AND decided_at < now() - interval '30 minutes'`); err != nil {
		s.log.WarnContext(ctx, "AI: onderbroken acties", "err", err)
	}
}

// Actions geeft voorstellen, nieuwste eerst.
func (s *Service) Actions(ctx context.Context, f ActionFilter) ([]Action, error) {
	s.expire(ctx)
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	rows, err := s.pool.Query(ctx, `SELECT `+actionCols+` FROM ai_actions a LEFT JOIN users u ON u.id = a.decided_by LEFT JOIN api_tokens t ON t.id = a.token_id
		WHERE ($1 = '' OR a.status = $1) AND ($2::uuid IS NULL OR a.conversation_id = $2) AND ($3::uuid IS NULL OR a.scan_id = $3)
		AND ($4::uuid IS NULL OR a.token_id = $4) AND ($6::uuid[] IS NULL OR a.scan_id = ANY($6))
		ORDER BY a.created_at DESC LIMIT $5`, f.Status, f.ConversationID, f.ScanID, f.TokenID, f.Limit, f.ScanIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Action{}
	for rows.Next() {
		a, err := scanAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Action geeft één voorstel.
func (s *Service) Action(ctx context.Context, id uuid.UUID) (Action, error) {
	s.expire(ctx)
	a, err := scanAction(s.pool.QueryRow(ctx, `SELECT `+actionCols+` FROM ai_actions a LEFT JOIN users u ON u.id = a.decided_by LEFT JOIN api_tokens t ON t.id = a.token_id WHERE a.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Action{}, ErrNotFound
	}
	return a, err
}

// PendingCount is het aantal voorstellen dat op een bevestiging wacht.
func (s *Service) PendingCount(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM ai_actions WHERE status = 'pending' AND expires_at >= now()`).Scan(&n)
	return n, err
}

// Proposal is een actie zoals de AI ze vraagt.
type Proposal struct {
	Tool   string
	Args   Args
	Reason string
}

// Propose maakt van een voorstel van de AI een actie die op een
// bevestiging wacht. Een gelijk voorstel dat al wacht, wordt hergebruikt.
func (s *Service) Propose(ctx context.Context, src Source, c assistant.Caller, p Proposal, conv, scan *uuid.UUID) (Action, error) {
	spec, ok := FindAction(p.Tool)
	if !ok {
		return Action{}, ArgError{"onbekende actie " + p.Tool}
	}
	avail := s.AvailableActions(ctx)
	if !slicesContainsName(avail, spec.Name) {
		if spec.Commands {
			return Action{}, ArgError{"commando's voorstellen staat uit (Instellingen, AI)"}
		}
		return Action{}, ArgError{"de actie " + spec.Name + " hoort bij een plugin die uit staat"}
	}
	if p.Args == nil {
		p.Args = Args{}
	}
	if err := spec.checkArgs(p.Args); err != nil {
		s.audit(ctx, AuditEntry{Source: src.Kind, Kind: "propose", Tool: spec.Name, Args: p.Args, Error: err.Error(), UserID: src.UserID,
			TokenID: src.TokenID, TokenName: src.TokenName, JobID: src.JobID, IP: src.IP})
		return Action{}, err
	}
	if s.Resolver == nil {
		return Action{}, errors.New("geen resolver")
	}
	call, err := spec.Build(ctx, s.Resolver, c, p.Args)
	if err != nil {
		s.audit(ctx, AuditEntry{Source: src.Kind, Kind: "propose", Tool: spec.Name, Args: p.Args, Error: err.Error(), UserID: src.UserID,
			TokenID: src.TokenID, TokenName: src.TokenName, JobID: src.JobID, IP: src.IP})
		return Action{}, err
	}
	return s.proposeCall(ctx, src, c, spec, p.Args, call, p.Reason, conv, scan)
}

// proposeCall bewaart een gebouwde aanroep als voorstel, na de vangrails
// die al bij het voorstellen gelden.
func (s *Service) proposeCall(ctx context.Context, src Source, c assistant.Caller, spec ActionSpec, args0 Args, call Call, reason0 string, conv, scan *uuid.UUID) (Action, error) {
	p := Proposal{Tool: spec.Name, Args: args0, Reason: reason0}
	_ = c
	// De vangrails die al bij het voorstellen gelden (kill-switch, firewall
	// en SSH, een storende fix op een heel cluster).
	{
		var cb []byte
		if call.Body != nil {
			cb, _ = json.Marshal(call.Body)
		}
		ca, _ := json.Marshal(p.Args)
		probe := Action{Tool: spec.Name, Method: call.Method, Path: call.Path, Body: cb, Args: ca}
		st, err := s.Settings(ctx)
		if err != nil {
			return Action{}, err
		}
		t, err := s.targets(ctx, probe)
		if err != nil {
			return Action{}, err
		}
		if err := s.guardStatic(st, spec, probe, t); err != nil {
			s.audit(ctx, AuditEntry{Source: src.Kind, Kind: "guard", Tool: spec.Name, Args: p.Args, Error: err.Error(), UserID: src.UserID,
				TokenID: src.TokenID, TokenName: src.TokenName, JobID: src.JobID, IP: src.IP})
			return Action{}, ArgError{err.Error()}
		}
	}
	reason := strings.TrimSpace(p.Reason)
	if utf8.RuneCountInString(reason) > 500 {
		reason = string([]rune(reason)[:500])
	}
	args, _ := json.Marshal(p.Args)
	var body []byte
	if call.Body != nil {
		body, _ = json.Marshal(call.Body)
	}
	// Hetzelfde voorstel dat al wacht: niet nog eens.
	var existing uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT id FROM ai_actions WHERE status = 'pending' AND expires_at >= now() AND method = $1 AND path = $2
		AND body IS NOT DISTINCT FROM $3::jsonb LIMIT 1`, call.Method, call.Path, body).Scan(&existing)
	switch {
	case err == nil:
		return s.Action(ctx, existing)
	case !errors.Is(err, pgx.ErrNoRows):
		return Action{}, err
	}
	var id uuid.UUID
	if err := s.pool.QueryRow(ctx, `INSERT INTO ai_actions (source, tool, title, reason, risk, args, method, path, body, user_id, token_id,
		conversation_id, scan_id, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
		src.Kind, spec.Name, call.Title, reason, spec.Risk, args, call.Method, call.Path, body, src.UserID, src.TokenID, conv, scan,
		s.Now().Add(ActionTTL)).Scan(&id); err != nil {
		return Action{}, err
	}
	s.audit(ctx, AuditEntry{Source: src.Kind, Kind: "propose", Tool: spec.Name, Args: p.Args, OK: true, UserID: src.UserID,
		TokenID: src.TokenID, TokenName: src.TokenName, JobID: src.JobID, ActionID: &id, IP: src.IP})
	actor := events.System()
	if src.UserID != nil && src.Kind != "api" {
		actor = events.User(*src.UserID)
	}
	payload := map[string]any{"title": call.Title, "tool": spec.Name, "risk": spec.Risk, "source": src.Kind}
	if src.TokenName != "" {
		payload["token"] = src.TokenName
	}
	s.event(ctx, actor, id.String(), "ai.action_proposed", payload)
	return s.Action(ctx, id)
}

func slicesContainsName(as []ActionSpec, name string) bool {
	for _, a := range as {
		if a.Name == name {
			return true
		}
	}
	return false
}

// ClaimAction zet een wachtend voorstel op lopend, zodat het maar één keer
// gebeurt.
func (s *Service) ClaimAction(ctx context.Context, id uuid.UUID, by uuid.UUID) (Action, error) {
	s.expire(ctx)
	tag, err := s.pool.Exec(ctx, `UPDATE ai_actions SET status = 'running', decided_by = $2, decided_at = now()
		WHERE id = $1 AND status = 'pending'`, id, by)
	if err != nil {
		return Action{}, err
	}
	if tag.RowsAffected() == 0 {
		if _, err := s.Action(ctx, id); err != nil {
			return Action{}, err
		}
		return Action{}, ErrNotPending
	}
	return s.Action(ctx, id)
}

// ReleaseAction zet een voorstel terug op wachtend (de knop vroeg nog een
// bevestiging, zoals de slug of een code).
func (s *Service) ReleaseAction(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE ai_actions SET status = 'pending', decided_by = NULL, decided_at = NULL WHERE id = $1 AND status = 'running'`, id)
	return err
}

// FinishAction legt de uitkomst vast, in het auditlog en het logboek.
func (s *Service) FinishAction(ctx context.Context, src Source, by uuid.UUID, a Action, ok bool, status int, result json.RawMessage, job *uuid.UUID, msg string, took time.Duration) (Action, error) {
	st := "done"
	if !ok {
		st = "failed"
	}
	if len(result) > 8192 || !json.Valid(result) {
		b, _ := json.Marshal(map[string]any{"message": clip(string(result), 4000)})
		result = b
	}
	if _, err := s.pool.Exec(ctx, `UPDATE ai_actions SET status = $2, result_status = $3, result = $4, job_id = $5 WHERE id = $1`,
		a.ID, st, status, []byte(result), job); err != nil {
		return Action{}, err
	}
	s.audit(ctx, AuditEntry{Source: src.Kind, Kind: "execute", Tool: a.Tool, Args: a.Args, OK: ok, Status: status, Error: msg,
		Duration: took, UserID: &by, ActionID: &a.ID, JobID: job, IP: src.IP})
	payload := map[string]any{"title": a.Title, "tool": a.Tool, "risk": a.Risk, "status": status}
	if job != nil {
		payload["job_id"] = job.String()
	}
	action := "ai.action_executed"
	if !ok {
		action = "ai.action_failed"
		payload["error"] = clip(msg, 300)
	}
	s.event(ctx, events.User(by), a.ID.String(), action, payload)
	return s.Action(ctx, a.ID)
}

// RejectAction weigert een voorstel.
func (s *Service) RejectAction(ctx context.Context, src Source, by uuid.UUID, id uuid.UUID, reason string) (Action, error) {
	s.expire(ctx)
	tag, err := s.pool.Exec(ctx, `UPDATE ai_actions SET status = 'rejected', decided_by = $2, decided_at = now(),
		result = jsonb_build_object('reason', $3::text) WHERE id = $1 AND status = 'pending'`, id, by, clip(reason, 300))
	if err != nil {
		return Action{}, err
	}
	a, err := s.Action(ctx, id)
	if err != nil {
		return Action{}, err
	}
	if tag.RowsAffected() == 0 {
		return Action{}, ErrNotPending
	}
	s.audit(ctx, AuditEntry{Source: src.Kind, Kind: "reject", Tool: a.Tool, Args: a.Args, OK: true, UserID: &by, ActionID: &a.ID, IP: src.IP})
	s.event(ctx, events.User(by), a.ID.String(), "ai.action_rejected", map[string]any{"title": a.Title, "tool": a.Tool, "reason": clip(reason, 300)})
	return a, nil
}

// --- scans ---

// Scan is het resultaat van een AI-scan.
type Scan struct {
	ID         uuid.UUID
	JobID      *uuid.UUID
	UserID     *uuid.UUID
	Model      string
	Summary    string
	Findings   []Finding
	InputChars int
	Dropped    []string
	CreatedAt  time.Time
	Actions    []Action
	// Kind: scan of diagnose.
	Kind string
}

// Finding is een bevinding van de scan.
type Finding struct {
	Title    string `json:"title"`
	Severity string `json:"severity"`
	Impact   string `json:"impact"`
	Cause    string `json:"cause"`
	Fix      string `json:"fix"`
	Link     string `json:"link,omitempty"`
	// Command: het exacte commando of de diff van de fix (diagnose), om te
	// lezen; uitvoeren gebeurt alleen via een voorstel met Ja.
	Command string   `json:"command,omitempty"`
	Actions []string `json:"actions,omitempty"`
	Notes   []string `json:"notes,omitempty"`
}

// Scans geeft de laatste scans (zonder acties).
func (s *Service) Scans(ctx context.Context, limit int) ([]Scan, error) {
	return s.ScansOf(ctx, "scan", limit)
}

// ScansOf geeft de laatste scans of diagnoses (kind scan of diagnose).
func (s *Service) ScansOf(ctx context.Context, kind string, limit int) ([]Scan, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.pool.Query(ctx, `SELECT id, job_id, user_id, model, summary, findings, input_chars, dropped, created_at, kind
		FROM ai_scans WHERE kind = $2 ORDER BY created_at DESC LIMIT $1`, limit, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Scan{}
	for rows.Next() {
		var sc Scan
		var f []byte
		if err := rows.Scan(&sc.ID, &sc.JobID, &sc.UserID, &sc.Model, &sc.Summary, &f, &sc.InputChars, &sc.Dropped, &sc.CreatedAt, &sc.Kind); err != nil {
			return nil, err
		}
		_ = json.Unmarshal(f, &sc.Findings)
		out = append(out, sc)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	if len(out) == 0 {
		return out, nil
	}
	// De voorstellen bij de bevindingen (de webinterface toont ze bij de
	// lijst).
	ids := make([]uuid.UUID, len(out))
	for i, sc := range out {
		ids[i] = sc.ID
	}
	acts, err := s.Actions(ctx, ActionFilter{ScanIDs: ids, Limit: 500})
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Actions = []Action{}
		for _, a := range acts {
			if a.ScanID != nil && *a.ScanID == out[i].ID {
				out[i].Actions = append(out[i].Actions, a)
			}
		}
	}
	return out, nil
}

// ScanByID geeft een scan met zijn voorstellen.
func (s *Service) ScanByID(ctx context.Context, id uuid.UUID) (Scan, error) {
	var sc Scan
	var f []byte
	err := s.pool.QueryRow(ctx, `SELECT id, job_id, user_id, model, summary, findings, input_chars, dropped, created_at, kind
		FROM ai_scans WHERE id = $1`, id).Scan(&sc.ID, &sc.JobID, &sc.UserID, &sc.Model, &sc.Summary, &f, &sc.InputChars, &sc.Dropped, &sc.CreatedAt, &sc.Kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return Scan{}, ErrNotFound
	}
	if err != nil {
		return Scan{}, err
	}
	_ = json.Unmarshal(f, &sc.Findings)
	sc.Actions, err = s.Actions(ctx, ActionFilter{ScanID: &id, Limit: 100})
	return sc, err
}

// ScanJob geeft de laatste scan in de wachtrij, of nil.
func (s *Service) ScanJob(ctx context.Context) (*Job, error) { return s.JobOf(ctx, "scan") }

// JobOf geeft de laatste scan of diagnose in de wachtrij, of nil.
func (s *Service) JobOf(ctx context.Context, kind string) (*Job, error) {
	j, err := scanJob(s.pool.QueryRow(ctx, `SELECT `+jobCols+` FROM ai_jobs WHERE kind = $1 ORDER BY created_at DESC LIMIT 1`, kind))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	j, err = s.decorate(ctx, j)
	return &j, err
}

// ProposeInput maakt een voorstel uit de invoer van een AI-client (de
// AI-API): de parameters van de actie, met eventueel een reden.
func (s *Service) ProposeInput(ctx context.Context, src Source, c assistant.Caller, name string, input json.RawMessage) (Action, error) {
	p := proposalJSON{Actie: name}
	if len(strings.TrimSpace(string(input))) > 0 && string(input) != "null" {
		if err := json.Unmarshal(input, &p.Parameters); err != nil {
			return Action{}, ArgError{"de invoer is geen JSON-object"}
		}
	}
	fixArgs(&p)
	return s.Propose(ctx, src, c, Proposal{Tool: name, Args: p.Parameters, Reason: p.Reden}, nil, nil)
}

// WithdrawAction trekt een wachtend voorstel van een API-token in.
func (s *Service) WithdrawAction(ctx context.Context, src Source, id uuid.UUID) (Action, error) {
	s.expire(ctx)
	tag, err := s.pool.Exec(ctx, `UPDATE ai_actions SET status = 'rejected', decided_at = now(),
		result = jsonb_build_object('reason', 'ingetrokken door het API-token') WHERE id = $1 AND status = 'pending' AND token_id = $2`, id, src.TokenID)
	if err != nil {
		return Action{}, err
	}
	a, err := s.Action(ctx, id)
	if err != nil {
		return Action{}, err
	}
	if tag.RowsAffected() == 0 {
		return Action{}, ErrNotPending
	}
	s.audit(ctx, AuditEntry{Source: src.Kind, Kind: "reject", Tool: a.Tool, Args: a.Args, OK: true, TokenID: src.TokenID, TokenName: src.TokenName,
		ActionID: &a.ID, IP: src.IP})
	s.event(ctx, events.System(), a.ID.String(), "ai.action_rejected", map[string]any{"title": a.Title, "tool": a.Tool, "token": src.TokenName,
		"reason": "ingetrokken door het API-token"})
	return a, nil
}

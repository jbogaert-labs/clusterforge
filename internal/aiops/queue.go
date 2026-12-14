package aiops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/assistant"
)

// errWindowClosed: het venster sloot terwijl het model rekende; de vraag
// gaat terug in de wachtrij.
var errWindowClosed = errors.New("het GPU-venster sloot voor het antwoord klaar was")

// errCanceled: de gebruiker annuleerde.
var errCanceled = errors.New("geannuleerd")

// Loop is de wachtrij (lus aiqueue van de plugin ai): hij neemt de oudste
// vraag of scan zodra een venster open is en Ollama klaar staat.
func (s *Service) Loop(ctx context.Context) {
	s.requeueStale(ctx)
	t := time.NewTicker(s.Poll)
	defer t.Stop()
	for {
		for i := 0; i < 50 && ctx.Err() == nil; i++ {
			if !s.Tick(ctx) {
				break
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.kick:
		}
	}
}

// requeueStale zet vragen die liepen op een gestopte server terug.
func (s *Service) requeueStale(ctx context.Context) {
	if _, err := s.pool.Exec(ctx, `UPDATE ai_jobs SET status = 'queued', attempts = attempts + 1
		WHERE status = 'running' AND (heartbeat_at IS NULL OR heartbeat_at < $1)`, s.Now().Add(-stale)); err != nil {
		s.log.WarnContext(ctx, "AI: vastgelopen vragen terugzetten", "err", err)
	}
}

// Tick is één ronde: verlopen vragen afsluiten, opruimen en zo mogelijk de
// volgende vraag doen. Hij geeft true als er een vraag gedaan is.
func (s *Service) Tick(ctx context.Context) bool {
	now := s.Now()
	if _, err := s.pool.Exec(ctx, `UPDATE ai_jobs SET status = 'timeout', finished_at = now(),
		error = 'te lang gewacht op een GPU-venster of op Ollama; probeer het later opnieuw'
		WHERE status = 'queued' AND deadline < $1`, now); err != nil {
		s.log.WarnContext(ctx, "AI: verlopen vragen", "err", err)
	}
	s.prune(ctx, now)
	if st, err := s.Settings(ctx); err == nil {
		s.cveSchedule(ctx, st)
	}
	var waiting bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ai_jobs WHERE status = 'queued')`).Scan(&waiting); err != nil || !waiting {
		return false
	}
	st, err := s.Settings(ctx)
	if err != nil {
		s.log.WarnContext(ctx, "AI: instellingen lezen", "err", err)
		return false
	}
	if st.Killed() {
		// De kill-switch: niets nemen (SetKillSwitch annuleerde al wat
		// wachtte; met CF_AI_KILL_SWITCH blijft het gewoon liggen tot de
		// wachttijd voorbij is).
		s.setGate(s.Check(ctx, st))
		return false
	}
	g := s.Check(ctx, st)
	s.setGate(g)
	if !g.OK {
		return false
	}
	j, err := scanJob(s.pool.QueryRow(ctx, `UPDATE ai_jobs SET status = 'running', started_at = coalesce(started_at, now()), heartbeat_at = now()
		WHERE id = (SELECT id FROM ai_jobs WHERE status = 'queued' ORDER BY created_at LIMIT 1 FOR UPDATE SKIP LOCKED)
		RETURNING `+jobCols))
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		s.log.WarnContext(ctx, "AI: vraag nemen", "err", err)
		return false
	}
	s.run(ctx, st, g, j)
	return true
}

func (s *Service) prune(ctx context.Context, now time.Time) {
	s.mu.Lock()
	due := now.Sub(s.lastPrune) >= time.Hour
	if due {
		s.lastPrune = now
	}
	s.mu.Unlock()
	if !due {
		return
	}
	for _, q := range []struct {
		sql string
		age time.Duration
	}{
		{`DELETE FROM ai_audit WHERE at < $1`, AuditRetention},
		{`DELETE FROM ai_jobs WHERE status NOT IN ('queued', 'running') AND created_at < $1`, JobRetention},
		{`DELETE FROM ai_actions WHERE status <> 'pending' AND created_at < $1`, AuditRetention},
		{`DELETE FROM ai_scans WHERE created_at < $1`, AuditRetention},
		{`DELETE FROM ai_conversations WHERE updated_at < $1`, 365 * 24 * time.Hour},
	} {
		if _, err := s.pool.Exec(ctx, q.sql, now.Add(-q.age)); err != nil {
			s.log.WarnContext(ctx, "AI: opruimen", "err", err)
		}
	}
}

// run doet één vraag of scan, met een hartslag en een annuleerknop.
func (s *Service) run(ctx context.Context, st Settings, g Gate, j Job) {
	jctx, cancel := context.WithCancel(ctx)
	s.mu.Lock()
	s.running[j.ID] = cancel
	s.mu.Unlock()
	defer func() {
		cancel()
		s.mu.Lock()
		delete(s.running, j.ID)
		s.mu.Unlock()
	}()
	beat := time.NewTicker(20 * time.Second)
	done := make(chan struct{})
	go func() {
		defer beat.Stop()
		for {
			select {
			case <-done:
				return
			case <-beat.C:
				var status string
				err := s.pool.QueryRow(context.WithoutCancel(jctx), `UPDATE ai_jobs SET heartbeat_at = now() WHERE id = $1 RETURNING status`, j.ID).Scan(&status)
				if err == nil && status == "canceled" {
					cancel()
				}
			}
		}
	}()
	var resultID *uuid.UUID
	var err error
	switch j.Kind {
	case "ask":
		err = s.runAsk(jctx, st, g, j)
	case "cve":
		err = s.runCVE(jctx, st, g, j)
	case "scan", "diagnose":
		var id uuid.UUID
		id, err = s.runScan(jctx, st, g, j)
		if err == nil {
			resultID = &id
		}
	default:
		err = fmt.Errorf("onbekende soort %q", j.Kind)
	}
	close(done)
	bg := context.WithoutCancel(ctx)
	switch {
	case err == nil:
		_, err = s.pool.Exec(bg, `UPDATE ai_jobs SET status = 'done', finished_at = now(), result_id = $2 WHERE id = $1 AND status = 'running'`, j.ID, resultID)
	case ctx.Err() != nil:
		// De server stopt: terug in de wachtrij (een geannuleerde blijft
		// geannuleerd).
		_, err = s.pool.Exec(bg, `UPDATE ai_jobs SET status = 'queued', state = '{}' WHERE id = $1 AND status = 'running'`, j.ID)
	case errors.Is(err, errCanceled) || (jctx.Err() != nil && s.canceled(bg, j.ID)):
		_, err = s.pool.Exec(bg, `UPDATE ai_jobs SET status = 'canceled', finished_at = coalesce(finished_at, now()) WHERE id = $1`, j.ID)
	case retryable(err) && j.Attempts+1 < MaxAttempts:
		s.log.InfoContext(ctx, "AI: vraag terug in de wachtrij", "job", j.ID, "err", err)
		_, err = s.pool.Exec(bg, `UPDATE ai_jobs SET status = 'queued', attempts = attempts + 1, error = $2, state = '{}' WHERE id = $1 AND status = 'running'`,
			j.ID, err.Error())
	default:
		msg := err.Error()
		_, err = s.pool.Exec(bg, `UPDATE ai_jobs SET status = 'failed', finished_at = now(), error = $2 WHERE id = $1 AND status = 'running'`, j.ID, msg)
		if j.Kind == "ask" && j.ConversationID != nil {
			s.addMessage(bg, *j.ConversationID, "Dat lukte niet: "+msg, MessageMeta{Notes: []string{"fout"}})
		}
	}
	if err != nil {
		s.log.WarnContext(ctx, "AI: stand van de vraag bewaren", "job", j.ID, "err", err)
	}
}

func (s *Service) canceled(ctx context.Context, id uuid.UUID) bool {
	var st string
	_ = s.pool.QueryRow(ctx, `SELECT status FROM ai_jobs WHERE id = $1`, id).Scan(&st)
	return st == "canceled"
}

// retryable: een gesloten venster of een tijdelijke fout van Ollama.
func retryable(err error) bool {
	if errors.Is(err, errWindowClosed) {
		return true
	}
	var oe *OllamaError
	if errors.As(err, &oe) {
		return oe.Status >= 500 || oe.Status == 429
	}
	var te ToolError
	var ve ValidationError
	var pe permanent
	return !errors.As(err, &te) && !errors.As(err, &ve) && !errors.As(err, &pe)
}

// permanent is een fout die bij opnieuw proberen niet weggaat.
type permanent struct{ msg string }

func (e permanent) Error() string { return e.msg }

func (s *Service) addMessage(ctx context.Context, conv uuid.UUID, content string, meta MessageMeta) {
	if _, err := s.pool.Exec(ctx, `INSERT INTO ai_messages (conversation_id, role, content, meta) VALUES ($1, 'assistant', $2, $3)`,
		conv, content, meta); err != nil {
		s.log.WarnContext(ctx, "AI: antwoord bewaren", "err", err)
	}
	_, _ = s.pool.Exec(ctx, `UPDATE ai_conversations SET updated_at = now() WHERE id = $1`, conv)
}

// --- een vraag aan het model ---

// chat stelt één vraag aan het model. Hij stopt uiterlijk als het venster
// sluit; dan is de fout errWindowClosed.
func (s *Service) chat(ctx context.Context, src Source, st Settings, g Gate, kind string, msgs []Message, format any, predict int) (ChatResponse, error) {
	if st.Cloud() {
		return s.chatCloud(ctx, src, st, kind, msgs, format)
	}
	now := s.Now()
	timeout := st.RequestTimeout
	windowCut := false
	// Het venster kan intussen veranderd zijn (een lange vraag): opnieuw
	// rekenen.
	if open, closes := st.ParsedWindows().Open(now); !open {
		return ChatResponse{}, errWindowClosed
	} else if !closes.IsZero() && closes.Sub(now) < timeout {
		timeout, windowCut = closes.Sub(now), true
	}
	if timeout < 5*time.Second {
		return ChatResponse{}, errWindowClosed
	}
	opts := map[string]any{"num_ctx": g.NumCtx, "temperature": 0.2, "num_predict": predict}
	req := ChatRequest{Model: st.Model, Messages: msgs, Format: format, Think: ptr(false), Options: opts, KeepAlive: keepAlive(st, g, now)}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	resp, err := s.ollama(st).Chat(cctx, req)
	chars := 0
	for _, m := range msgs {
		chars += len(m.Content)
	}
	entry := AuditEntry{Source: src.Kind, Kind: "model", Tool: kind, OK: err == nil, Duration: time.Since(start), UserID: src.UserID,
		JobID: src.JobID, Args: map[string]any{"model": st.Model, "num_ctx": g.NumCtx, "prompt_chars": chars, "prompt_tokens": resp.PromptTokens,
			"output_tokens": resp.OutputTokens, "done_reason": resp.DoneReason}}
	switch {
	case err != nil && ctx.Err() != nil:
		entry.Error = "geannuleerd"
		s.audit(ctx, entry)
		return resp, errCanceled
	case err != nil && cctx.Err() != nil:
		entry.Error = "time-out"
		s.audit(ctx, entry)
		if windowCut {
			return resp, errWindowClosed
		}
		return resp, permanent{fmt.Sprintf("het model antwoordde niet binnen %s (Instellingen, AI: time-out per antwoord)", st.RequestTimeout)}
	case err != nil:
		entry.Error = shortErr(err)
		s.audit(ctx, entry)
		return resp, fmt.Errorf("Ollama: %s", shortErr(err))
	}
	s.audit(ctx, entry)
	if strings.TrimSpace(resp.Message.Content) == "" {
		return resp, fmt.Errorf("het model gaf een leeg antwoord (%s)", resp.DoneReason)
	}
	return resp, nil
}

// callerFor geeft de aanroeper voor een vraag in de wachtrij: de gebruiker
// met zijn rol van nu, of ClusterForge zelf.
func (s *Service) callerFor(ctx context.Context, user *uuid.UUID) (assistant.Caller, error) {
	if user == nil || s.CallerOf == nil {
		return assistant.SystemCaller(), nil
	}
	return s.CallerOf(ctx, user)
}

// keepAlive is hoe lang het model na een vraag van ClusterForge geladen
// blijft (keep_alive van Ollama; nil = de standaard van de server).
// Nooit korter dan wat het al had: een ander (AI-verslag, het
// mediaplatform) wil het misschien langer, en opnieuw inladen kost tijd.
// Met "vrijgeven aan het eind" (ReleaseAtEnd) en vensters ook nooit langer
// dan het eigen venster, zodat upscaling en pentest de GPU op hun tijd
// vrij vinden, tenzij het al langer geladen was.
func keepAlive(st Settings, g Gate, now time.Time) any {
	want := modelName(st.Model)
	var rem time.Duration
	loaded := false
	for _, l := range g.Loaded {
		if modelName(l.Name) != want {
			continue
		}
		loaded = true
		if l.ExpiresAt.IsZero() {
			continue
		}
		left := l.ExpiresAt.Sub(now)
		// Ollama toont voor "altijd" (keep_alive -1) een datum ver weg.
		if left > 365*24*time.Hour {
			return -1
		}
		rem = max(rem, left)
	}
	base := time.Duration(0)
	if st.ReleaseAtEnd {
		if _, closes := st.ParsedWindows().Open(now); !closes.IsZero() {
			base = max(closes.Sub(now), 30*time.Second)
		}
	}
	if base == 0 {
		if !loaded {
			return nil
		}
		// De standaard van Ollama, of wat het model nog had.
		base = 5 * time.Minute
	}
	return fmt.Sprintf("%ds", int(max(base, rem).Round(time.Second)/time.Second))
}

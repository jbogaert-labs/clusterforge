// Package jobs voert taken uit die langer duren dan een HTTP-request, zoals
// een VM starten of migreren. Taken staan in PostgreSQL; een taak bestaat uit
// stappen die na een herstart van de server hervat worden.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

var (
	// ErrCanceled is de oorzaak als een gebruiker een taak annuleert.
	ErrCanceled = errors.New("geannuleerd")
	// ErrNotFound betekent dat de taak niet bestaat.
	ErrNotFound = errors.New("taak niet gevonden")
	// ErrFinished betekent dat de taak al klaar is en niet meer te annuleren.
	ErrFinished = errors.New("taak is al klaar")
	// ErrNotRetryable betekent dat dit soort taak niet opnieuw kan.
	ErrNotRetryable = errors.New("deze taak kan niet opnieuw; start een nieuwe")
	// ErrNotFailed betekent dat de taak nog loopt of gelukt is.
	ErrNotFailed = errors.New("alleen een mislukte of geannuleerde taak kan opnieuw")

	// errShutdown is de oorzaak als de server stopt; de taak wordt dan later
	// hervat in plaats van als mislukt gemarkeerd.
	errShutdown = errors.New("server stopt")
	// errLost: de taak is overgenomen door een andere poging (de heartbeat
	// van deze poging vond hem niet meer), of de database was zo lang weg
	// dat een andere server hem mag overnemen.
	errLost = errors.New("taak loopt niet meer")
)

// HandlerFunc voert een taak uit. Een fout maakt de taak mislukt; de context
// wordt geannuleerd met ErrCanceled als een gebruiker annuleert.
type HandlerFunc func(ctx context.Context, j *Job) error

// Spec beschrijft een nieuwe taak.
type Spec struct {
	Kind  string
	Title string
	// Params gaat als JSON naar de handler.
	Params    any
	ClusterID *uuid.UUID
	NodeID    *uuid.UUID
	ProxmoxID *uuid.UUID
	Actor     events.Actor
	// Clusters zijn andere clusters waarvan de taak het slot ook houdt, zoals
	// bij een rampoefening die meer clusters raakt. Alleen met
	// EnqueueForCluster.
	Clusters []uuid.UUID

	// clusterSlot zet EnqueueForCluster: de taak houdt het slot van zijn
	// cluster tot hij klaar is.
	clusterSlot bool
}

// BusyError betekent dat er in het cluster al een schrijvende taak wacht of
// loopt.
type BusyError struct {
	Cluster string
	JobID   uuid.UUID
	Title   string
}

func (e BusyError) Error() string {
	return fmt.Sprintf("in cluster %s loopt al een taak (%s); wacht tot die klaar is", e.Cluster, e.Title)
}

type Runner struct {
	pool     *pgxpool.Pool
	q        *store.Queries
	ev       *events.Writer
	log      *slog.Logger
	handlers map[string]HandlerFunc

	// Workers is het aantal taken dat tegelijk loopt.
	Workers int
	// Poll is hoe vaak een worker zonder seintje naar nieuwe taken kijkt.
	Poll time.Duration
	// Heartbeat is hoe vaak een lopende taak laat weten dat hij nog leeft en
	// kijkt of hij geannuleerd is.
	Heartbeat time.Duration
	// StaleAfter is hoe lang een heartbeat mag stilstaan voor de taak als
	// onderbroken geldt en opnieuw in de wachtrij komt.
	StaleAfter time.Duration
	// LostAfter is how long the heartbeat of a running task may fail before
	// this server stops working on it. Shorter than StaleAfter, so it has
	// stopped before another server may take the task over.
	LostAfter time.Duration
	// SaveFor is how long saving the result of a step or a task is tried
	// while the database does not answer.
	SaveFor time.Duration
	// MaxAttempts is hoe vaak een taak onderbroken mag worden.
	MaxAttempts int32
	// Paused zegt dat er nu geen taken mogen starten, bv. omdat de database
	// alleen lezen toelaat (HA 6/12, punt 2). nil: nooit.
	Paused func() bool

	retryable []string
	// retryIf zegt per soort of één taak opnieuw kan (RetryableIf).
	retryIf  map[string]func(store.Job) error
	finished map[string][]FinishedFunc

	kick    chan struct{}
	mu      sync.Mutex
	running map[uuid.UUID]context.CancelCauseFunc
	// runCtx is de context van Run; children telt de kindtaken van RunChild.
	runCtx   context.Context
	children sync.WaitGroup
}

func NewRunner(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger) *Runner {
	return &Runner{
		pool: pool, q: store.New(pool), ev: ev, log: log, handlers: map[string]HandlerFunc{},
		Workers: 4, Poll: 5 * time.Second, Heartbeat: 5 * time.Second, StaleAfter: 90 * time.Second, LostAfter: time.Minute,
		SaveFor: 15 * time.Minute, MaxAttempts: 3,
		kick: make(chan struct{}, 1), running: map[uuid.UUID]context.CancelCauseFunc{},
	}
}

// Register koppelt een soort taak aan zijn handler. Alleen voor Run.
func (r *Runner) Register(kind string, h HandlerFunc) { r.handlers[kind] = h }

// FinishedFunc hoort dat een taak klaar is, met zijn eindstatus.
type FinishedFunc func(ctx context.Context, j store.Job)

// OnFinished laat fn weten dat een taak van deze soort klaar is: gelukt,
// mislukt of geannuleerd, ook als zijn handler nooit draaide (geannuleerd in
// de wachtrij, te vaak onderbroken). Zo rondt elke module haar eigen
// gegevens af. Alleen bij het opstarten aanroepen.
func (r *Runner) OnFinished(kind string, fn FinishedFunc) {
	if r.finished == nil {
		r.finished = map[string][]FinishedFunc{}
	}
	r.finished[kind] = append(r.finished[kind], fn)
}

func (r *Runner) notifyFinished(j store.Job) {
	for _, fn := range r.finished[j.Kind] {
		func() {
			ctx, cancel := context.WithTimeout(events.WithJob(context.Background(), j.ID), 30*time.Second)
			defer cancel()
			defer func() {
				if p := recover(); p != nil {
					r.log.Error("panic after a task finished", "job", j.ID, "panic", p, "stack", string(debug.Stack()))
				}
			}()
			fn(ctx, j)
		}()
	}
}

// Kick laat een wachtende worker meteen naar nieuwe taken kijken.
func (r *Runner) Kick() {
	select {
	case r.kick <- struct{}{}:
	default:
	}
}

// Enqueue zet een taak in de wachtrij en legt vast wie hem vroeg.
func (r *Runner) Enqueue(ctx context.Context, s Spec) (store.Job, error) {
	var j store.Job
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		j, err = r.EnqueueTx(ctx, store.New(tx), s)
		return err
	})
	if err == nil {
		r.Kick()
	}
	return j, err
}

// EnqueueTx zet een taak in de wachtrij binnen een transactie van de
// aanroeper. Roep na de commit Kick aan.
func (r *Runner) EnqueueTx(ctx context.Context, q *store.Queries, s Spec) (store.Job, error) {
	params, err := json.Marshal(s.Params)
	if err != nil {
		return store.Job{}, err
	}
	var requestedBy *uuid.UUID
	if s.Actor.Type == store.ActorTypeUser {
		if id, err := uuid.Parse(s.Actor.ID); err == nil {
			requestedBy = &id
		}
	}
	slots := []uuid.UUID{}
	if s.clusterSlot {
		for _, id := range s.Clusters {
			if (s.ClusterID == nil || id != *s.ClusterID) && !slices.Contains(slots, id) {
				slots = append(slots, id)
			}
		}
	}
	j, err := q.CreateJob(ctx, store.CreateJobParams{
		Kind: s.Kind, Title: s.Title, Params: params, ClusterID: s.ClusterID, NodeID: s.NodeID,
		ProxmoxID: s.ProxmoxID, RequestedBy: requestedBy, ClusterSlot: s.clusterSlot, SlotClusters: slots,
	})
	if err != nil {
		return store.Job{}, err
	}
	return j, r.ev.Write(ctx, q, events.Event{
		Actor: s.Actor, SubjectType: "job", SubjectID: j.ID.String(), ClusterID: j.ClusterID,
		Action: "job.queued", Payload: map[string]any{"kind": j.Kind, "title": j.Title, "node_id": j.NodeID},
	})
}

// EnqueueForCluster zet een schrijvende taak in de wachtrij, maar alleen als
// er in zijn cluster geen andere wacht of loopt; anders is het een
// BusyError. Een taak op een node van het cluster telt mee. Zo valt een
// herstel nooit samen met een reboot of een VM-stop in hetzelfde cluster.
// Zonder cluster is het gewoon Enqueue.
func (r *Runner) EnqueueForCluster(ctx context.Context, s Spec) (store.Job, error) {
	var j store.Job
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		j, err = r.EnqueueForClusterTx(ctx, store.New(tx), s)
		return err
	})
	if err == nil {
		r.Kick()
	}
	return j, err
}

// EnqueueForClusterTx is EnqueueForCluster binnen een transactie van de
// aanroeper. De clusterrijen blijven vergrendeld tot de commit.
func (r *Runner) EnqueueForClusterTx(ctx context.Context, q *store.Queries, s Spec) (store.Job, error) {
	s.clusterSlot = true
	if err := lockSlots(ctx, q, slotClusters(s.ClusterID, s.Clusters), uuid.Nil); err != nil {
		return store.Job{}, err
	}
	return r.EnqueueTx(ctx, q, s)
}

// slotClusters zijn alle clusters van een taak, gesorteerd op id: zo
// vergrendelen twee aanvragen ze in dezelfde volgorde en wachten ze nooit
// op elkaar in een kring.
func slotClusters(own *uuid.UUID, more []uuid.UUID) []uuid.UUID {
	var out []uuid.UUID
	if own != nil {
		out = append(out, *own)
	}
	for _, id := range more {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return out
}

// lockSlots vergrendelt de clusterrijen tot de commit en geeft een
// BusyError als er in een van de clusters al een andere schrijvende taak dan
// self wacht of loopt.
func lockSlots(ctx context.Context, q *store.Queries, clusters []uuid.UUID, self uuid.UUID) error {
	names := make([]string, len(clusters))
	for i, id := range clusters {
		name, err := q.LockClusterForJob(ctx, id)
		if err != nil {
			return err
		}
		names[i] = name
	}
	for i, id := range clusters {
		busy, err := q.GetClusterSlotJob(ctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows) || err == nil && busy.ID == self:
			continue
		case err != nil:
			return err
		}
		return BusyError{Cluster: names[i], JobID: busy.ID, Title: busy.Title}
	}
	return nil
}

// Retryable geeft aan dat een mislukte taak van deze soort opnieuw kan
// vanaf de stap die mislukte. Alleen voor soorten waarvan elke stap
// hervatbaar is.
func (r *Runner) Retryable(kind string) { r.retryable = append(r.retryable, kind) }

// RetryableIf is Retryable voor een soort waarvan niet elke taak opnieuw
// kan: ok zegt waarom een taak niet (nil = kan wel).
func (r *Runner) RetryableIf(kind string, ok func(store.Job) error) {
	r.Retryable(kind)
	if r.retryIf == nil {
		r.retryIf = map[string]func(store.Job) error{}
	}
	r.retryIf[kind] = ok
}

// CanRetry is true als een taak van deze soort opnieuw kan.
func (r *Runner) CanRetry(kind string) bool { return slices.Contains(r.retryable, kind) }

// CanRetryJob is true als deze taak (mislukt of geannuleerd) opnieuw kan.
func (r *Runner) CanRetryJob(j store.Job) bool {
	if !r.CanRetry(j.Kind) || (j.Status != store.JobStatusFailed && j.Status != store.JobStatusCanceled) {
		return false
	}
	ok := r.retryIf[j.Kind]
	return ok == nil || ok(j) == nil
}

// ErrGatesSkipped: de gates van de taak waren al overgeslagen.
var ErrGatesSkipped = errors.New("voor deze taak koos iemand al Toch doorgaan")

// SkipGates is "Toch doorgaan" van een beheerder: de load-gate laat de rest
// van de taak door. Het auditlog krijgt job.gates_skipped. Een mislukte of
// geannuleerde taak die opnieuw kan, gaat meteen weer in de wachtrij en
// verder bij de stap die misliep.
func (r *Runner) SkipGates(ctx context.Context, id, userID uuid.UUID, actor events.Actor) (store.Job, error) {
	cur, err := r.q.GetJob(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Job{}, ErrNotFound
	}
	if err != nil {
		return store.Job{}, err
	}
	switch cur.Job.Status {
	case store.JobStatusSucceeded:
		return store.Job{}, ErrFinished
	case store.JobStatusFailed, store.JobStatusCanceled:
		if !r.CanRetryJob(cur.Job) {
			return store.Job{}, ErrNotRetryable
		}
	}
	j, err := r.q.SkipJobGates(ctx, store.SkipJobGatesParams{ID: id, UserID: &userID})
	if errors.Is(err, pgx.ErrNoRows) {
		if cur.Job.GatesSkippedAt == nil {
			return store.Job{}, ErrFinished
		}
		if cur.Job.Status != store.JobStatusFailed && cur.Job.Status != store.JobStatusCanceled {
			return store.Job{}, ErrGatesSkipped
		}
		j = cur.Job
	} else if err != nil {
		return store.Job{}, err
	} else {
		_ = r.ev.Write(ctx, nil, events.Event{
			Actor: actor, SubjectType: "job", SubjectID: id.String(), ClusterID: j.ClusterID,
			Action: "job.gates_skipped", Payload: map[string]any{"kind": j.Kind, "title": j.Title, "status": string(cur.Job.Status)},
		})
	}
	if j.Status == store.JobStatusFailed || j.Status == store.JobStatusCanceled {
		return r.Retry(ctx, id, actor)
	}
	return j, nil
}

// GatesSkipped is true als een beheerder voor deze taak Toch doorgaan koos.
func (r *Runner) GatesSkipped(ctx context.Context, id uuid.UUID) (bool, error) {
	return r.q.JobGatesSkipped(ctx, id)
}

// Retry zet een mislukte of geannuleerde taak opnieuw in de wachtrij. Stappen
// die lukten, worden overgeslagen. Een taak die het slot van zijn cluster
// hield, moet het opnieuw kunnen nemen; anders is het een BusyError.
func (r *Runner) Retry(ctx context.Context, id uuid.UUID, actor events.Actor) (store.Job, error) {
	var j store.Job
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		q := store.New(tx)
		cur, err := q.GetJob(ctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return err
		}
		if ok := r.retryIf[cur.Job.Kind]; ok != nil {
			if err := ok(cur.Job); err != nil {
				return err
			}
		}
		if cur.Job.ClusterSlot {
			if err := lockSlots(ctx, q, slotClusters(cur.Job.ClusterID, cur.Job.SlotClusters), id); err != nil {
				return err
			}
		}
		j, err = q.RetryJob(ctx, store.RetryJobParams{ID: id, Kinds: r.retryable})
		switch {
		case errors.Is(err, pgx.ErrNoRows) && !r.CanRetry(cur.Job.Kind):
			return ErrNotRetryable
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFailed
		}
		return err
	})
	if err != nil {
		return store.Job{}, err
	}
	_ = r.ev.Write(ctx, nil, events.Event{
		Actor: actor, SubjectType: "job", SubjectID: id.String(), ClusterID: j.ClusterID,
		Action: "job.retried", Payload: map[string]any{"kind": j.Kind, "title": j.Title, "node_id": j.NodeID},
	})
	r.Kick()
	return j, nil
}

// Cancel annuleert een taak. Een wachtende taak stopt meteen; een lopende
// krijgt het seintje en stopt bij de volgende gelegenheid.
func (r *Runner) Cancel(ctx context.Context, id uuid.UUID, actor events.Actor) (store.Job, error) {
	j, err := r.q.CancelQueuedJob(ctx, id)
	if err == nil {
		_ = r.ev.Write(ctx, nil, events.Event{
			Actor: actor, SubjectType: "job", SubjectID: id.String(), ClusterID: j.ClusterID,
			Action: "job.canceled", Payload: map[string]any{"kind": j.Kind, "title": j.Title},
		})
		r.notifyFinished(j)
		return j, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return store.Job{}, err
	}
	j, err = r.q.RequestJobCancel(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, err := r.q.GetJob(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return store.Job{}, ErrNotFound
		}
		return store.Job{}, ErrFinished
	}
	if err != nil {
		return store.Job{}, err
	}
	_ = r.ev.Write(ctx, nil, events.Event{
		Actor: actor, SubjectType: "job", SubjectID: id.String(), ClusterID: j.ClusterID,
		Action: "job.cancel_requested", Payload: map[string]any{"kind": j.Kind, "title": j.Title},
	})
	r.mu.Lock()
	cancel := r.running[id]
	r.mu.Unlock()
	if cancel != nil {
		cancel(ErrCanceled)
	}
	return j, nil
}

// Run voert taken uit tot ctx stopt. Lopende taken krijgen dan het seintje
// en worden bij de volgende start hervat.
func (r *Runner) Run(ctx context.Context) {
	r.mu.Lock()
	r.runCtx = ctx
	r.mu.Unlock()
	r.requeueStale(ctx)
	var wg sync.WaitGroup
	for range r.Workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r.worker(ctx)
		}()
	}
	t := time.NewTicker(r.StaleAfter / 2)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			r.children.Wait()
			return
		case <-t.C:
			r.requeueStale(ctx)
		}
	}
}

func (r *Runner) requeueStale(ctx context.Context) {
	r.mu.Lock()
	running := make([]uuid.UUID, 0, len(r.running))
	for id := range r.running {
		running = append(running, id)
	}
	r.mu.Unlock()
	ids, err := r.q.RequeueStaleJobs(ctx, store.RequeueStaleJobsParams{StaleSeconds: r.StaleAfter.Seconds(), Running: running})
	if err != nil {
		if ctx.Err() == nil {
			r.log.Error("rescheduling interrupted tasks", "err", err)
		}
		return
	}
	if len(ids) > 0 {
		r.log.Info("onderbroken taken worden hervat", "count", len(ids))
		r.Kick()
	}
}

func (r *Runner) worker(ctx context.Context) {
	poll := time.NewTimer(r.Poll)
	defer poll.Stop()
	for {
		for ctx.Err() == nil && r.runOne(ctx) {
		}
		poll.Reset(r.Poll)
		select {
		case <-ctx.Done():
			return
		case <-r.kick:
		case <-poll.C:
		}
	}
}

// runOne voert de oudste wachtende taak uit; false als er geen was.
func (r *Runner) runOne(ctx context.Context) bool {
	if r.Paused != nil && r.Paused() {
		return false
	}
	// The claim is not cut off when the server stops: a cancelled query can
	// still commit on the database, and the task would then stay "running"
	// without anyone running it until its heartbeat counts as stale.
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	j, err := r.q.ClaimJob(cctx)
	cancel()
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		if store.IsReadOnly(err) {
			return false
		}
		if ctx.Err() == nil {
			r.log.Error("fetching a task", "err", err)
		}
		return false
	}
	if ctx.Err() != nil {
		// The server stopped during the claim: give the task back at once.
		r.unclaim(j)
		return false
	}
	// Er kan meer werk liggen; een andere worker mag meekijken.
	r.Kick()
	r.execute(ctx, j)
	return true
}

// RunChild start een wachtende taak meteen, op de plaats van de taak die op
// haar wacht. Zonder dit blokkeren uitrollen elkaar (storing 22/12): vier
// tegelijk bezetten alle plaatsen, en hun databasetaken, waar ze op wachten,
// komen nooit aan de beurt. Roep het aan bij elke ronde van het wachten: een
// taak die al loopt of klaar is, blijft ongemoeid, en een onderbroken taak
// die weer in de wachtrij staat, gaat zo ook verder. Alleen vanuit een
// lopende taak; die doet intussen zelf niets, dus er loopt niet meer werk
// tegelijk dan Workers.
func (r *Runner) RunChild(id uuid.UUID) {
	r.mu.Lock()
	ctx := r.runCtx
	if ctx == nil || ctx.Err() != nil || (r.Paused != nil && r.Paused()) {
		r.mu.Unlock()
		return
	}
	// Onder het slot, zodat Run niet al klaar is met wachten.
	r.children.Add(1)
	r.mu.Unlock()
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	j, err := r.q.ClaimJobByID(cctx, id)
	cancel()
	if err != nil {
		r.children.Done()
		if !errors.Is(err, pgx.ErrNoRows) && !store.IsReadOnly(err) && ctx.Err() == nil {
			r.log.Error("fetching a child task", "job", id, "err", err)
		}
		return
	}
	if ctx.Err() != nil {
		r.children.Done()
		r.unclaim(j)
		return
	}
	go func() {
		defer r.children.Done()
		r.execute(ctx, j)
	}()
}

func (r *Runner) execute(ctx context.Context, j store.Job) {
	log := r.log.With("job", j.ID, "kind", j.Kind)
	h, ok := r.handlers[j.Kind]
	switch {
	case !ok:
		r.finish(j, store.JobStatusFailed, "onbekend soort taak: "+j.Kind)
		return
	case j.CancelRequested:
		r.finish(j, store.JobStatusCanceled, "")
		return
	case interrupted(j) > r.MaxAttempts:
		r.finish(j, store.JobStatusFailed, "de taak werd te vaak onderbroken")
		return
	}

	// Alles wat de handler doet, hoort in het logboek bij deze taak.
	jctx, cancel := context.WithCancelCause(events.WithJob(context.Background(), j.ID))
	defer cancel(nil)
	stop := context.AfterFunc(ctx, func() { cancel(errShutdown) })
	defer stop()
	r.mu.Lock()
	r.running[j.ID] = cancel
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		delete(r.running, j.ID)
		r.mu.Unlock()
	}()
	// De heartbeat loopt tot de handler terugkeert, ook na annuleren: een
	// handler die dan nog herstelt, mag niet als onderbroken gelden.
	hctx, hstop := context.WithCancel(context.Background())
	defer hstop()
	go r.heartbeat(hctx, j, cancel)

	steps, err := r.q.ListJobSteps(jctx, j.ID)
	if err != nil {
		log.Error("stappen laden", "err", err)
		r.requeue(j)
		return
	}
	job := &Job{Job: j, r: r, steps: steps}
	if j.Attempts > 1 {
		log.Info("task resumes", "attempt", j.Attempts)
	}
	err = safeRun(jctx, h, job)
	cause := context.Cause(jctx)
	switch {
	case err == nil:
		r.finish(j, store.JobStatusSucceeded, "")
	case errors.Is(cause, errShutdown):
		// Niet afronden: de taak gaat terug in de wachtrij en wordt hervat.
		r.requeue(j)
	case errors.Is(cause, errLost):
		// Een andere poging heeft de taak, of krijgt hem zodra zijn
		// heartbeat te oud is; die rondt hem af.
		log.Warn("taak loopt elders verder", "err", err)
	case errors.Is(err, ErrCanceled) || errors.Is(cause, ErrCanceled):
		r.finish(j, store.JobStatusCanceled, "")
	default:
		log.Warn("task failed", "err", err)
		r.finish(j, store.JobStatusFailed, err.Error())
	}
}

// maxResumes begrenst de nette hervattingen: een server die blijft
// herstarten, mag een taak niet eindeloos laten hervatten.
const maxResumes = 50

// interrupted is hoe vaak de taak echt onderbroken werd: pogingen min de
// nette hervattingen na een gewone stop van de server (bug 7/12: de
// homepage-update wachtte op de load-gate terwijl ClusterForge zelf een paar
// keer bijgewerkt werd, en brak af met "te vaak onderbroken").
func interrupted(j store.Job) int32 {
	if j.Resumes > maxResumes {
		return j.Attempts
	}
	return j.Attempts - j.Resumes
}

func safeRun(ctx context.Context, h HandlerFunc, j *Job) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("interne fout: %v", p)
			slog.Error("panic in taak", "job", j.ID, "panic", p, "stack", string(debug.Stack()))
		}
	}()
	return h(ctx, j)
}

func (r *Runner) heartbeat(ctx context.Context, j store.Job, cancel context.CancelCauseFunc) {
	t := time.NewTicker(r.Heartbeat)
	defer t.Stop()
	alive := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		began := time.Now()
		bctx, done := context.WithTimeout(context.Background(), saveTimeout)
		cancelRequested, err := r.q.JobHeartbeat(bctx, store.JobHeartbeatParams{ID: j.ID, Attempts: j.Attempts})
		done()
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			// Iemand anders heeft de taak overgenomen of afgerond.
			cancel(errLost)
		case err != nil:
			r.log.Warn("task heartbeat", "job", j.ID, "err", err)
			if time.Since(alive) > r.LostAfter {
				cancel(errLost)
			}
		case cancelRequested:
			alive = began
			cancel(ErrCanceled)
		default:
			alive = began
		}
	}
}

func (r *Runner) unclaim(j store.Job) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.q.UnclaimJob(ctx, store.UnclaimJobParams{ID: j.ID, Attempts: j.Attempts}); err != nil {
		r.log.Error("giving a task back to the queue", "job", j.ID, "err", err)
	}
}

func (r *Runner) requeue(j store.Job) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := r.q.RequeueJob(ctx, store.RequeueJobParams{ID: j.ID, Attempts: j.Attempts}); err != nil {
		r.log.Error("putting a task back in the queue", "job", j.ID, "err", err)
	}
}

func (r *Runner) finish(j store.Job, status store.JobStatus, msg string) {
	var done store.Job
	err := r.persist(context.Background(), j.ID, func(ctx context.Context) error {
		var err error
		done, err = r.saveFinished(ctx, j, status, msg)
		if errors.Is(err, pgx.ErrNoRows) {
			// An earlier try can have been saved while its answer got lost.
			if cur, gerr := r.q.GetJob(ctx, j.ID); gerr != nil {
				return gerr
			} else if cur.Job.Attempts == j.Attempts && cur.Job.Status == status {
				done, err = cur.Job, nil
			}
		}
		return err
	})
	if err != nil {
		r.log.Error("taak afronden", "job", j.ID, "err", err)
		return
	}
	r.notifyFinished(done)
}

func (r *Runner) saveFinished(ctx context.Context, j store.Job, status store.JobStatus, msg string) (store.Job, error) {
	// De eindstatus en zijn event in één transactie: wie de taak klaar ziet,
	// vindt ook het event in het logboek.
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return store.Job{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := store.New(tx)
	done, err := q.FinishJob(ctx, store.FinishJobParams{ID: j.ID, Attempts: j.Attempts, Status: status, Error: msg})
	if err != nil {
		return store.Job{}, err
	}
	payload := map[string]any{"kind": j.Kind, "title": j.Title, "node_id": j.NodeID}
	if msg != "" {
		payload["error"] = msg
	}
	// Het event in een savepoint: lukt het niet, dan is de taak toch klaar.
	if sp, err := tx.Begin(ctx); err == nil {
		if err := r.ev.Write(ctx, store.New(sp), events.Event{
			Actor: events.System(), SubjectType: "job", SubjectID: j.ID.String(), ClusterID: j.ClusterID,
			Action: "job." + string(status), Payload: payload,
		}); err != nil {
			_ = sp.Rollback(ctx)
		} else {
			_ = sp.Commit(ctx)
		}
	}
	return done, tx.Commit(ctx)
}

// saveTriesStopping is how many tries are left once the server stops.
const saveTriesStopping = 2

// saveTimeout is how long one try to save, or one heartbeat, may take.
var saveTimeout = 5 * time.Second

// persist runs save until it works, for as long as the database does not
// answer: what a step did must not get lost, or the step would run again.
// save has to give the same result when it runs twice. The end of ctx only
// stops it between two tries.
func (r *Runner) persist(ctx context.Context, job uuid.UUID, save func(context.Context) error) error {
	r.mu.Lock()
	run := r.runCtx
	r.mu.Unlock()
	giveUp, wait, stopping := time.Now().Add(r.SaveFor), 200*time.Millisecond, 0
	for try := 1; ; try++ {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
		err := save(sctx)
		cancel()
		if err == nil {
			if try > 1 {
				r.log.Info("task saved after all", "job", job, "tries", try)
			}
			return nil
		}
		if run != nil && run.Err() != nil {
			stopping++
		}
		if !databaseAway(err) || ctx.Err() != nil || stopping >= saveTriesStopping || time.Now().After(giveUp) {
			return err
		}
		if try == 1 {
			r.log.Warn("the database does not answer; saving the task again until it does", "job", job, "err", err)
		}
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		wait = min(wait*2, saveTimeout)
	}
}

// databaseAway says whether err can go away by itself: no connection, no
// answer in time, a restart or a takeover. An error about the data does not.
func databaseAway(err error) bool {
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, errLost) {
		return false
	}
	var pe *pgconn.PgError
	if !errors.As(err, &pe) {
		return true
	}
	if store.IsReadOnly(err) {
		return true
	}
	switch pe.Code[:2] {
	case "08", "40", "53", "55", "57":
		return true
	}
	return false
}

// Interrupted is true als ctx afliep omdat de server stopt of de taak niet
// meer van deze server is. De taak gaat later of elders verder, dus een
// handler moet dan niets terugdraaien.
func Interrupted(ctx context.Context) bool {
	cause := context.Cause(ctx)
	return errors.Is(cause, errShutdown) || errors.Is(cause, errLost)
}

// Detach geeft een context die doorloopt als een gebruiker de taak
// annuleert, maar stopt als de server stopt. Voor herstel dat altijd moet
// gebeuren; Interrupted werkt er gewoon op.
func Detach(ctx context.Context) (context.Context, context.CancelFunc) {
	d, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	stop := context.AfterFunc(ctx, func() {
		if Interrupted(ctx) {
			cancel(context.Cause(ctx))
		}
	})
	return d, func() {
		stop()
		cancel(nil)
	}
}

// Canceled is true als een gebruiker de taak annuleerde.
func Canceled(ctx context.Context) bool { return errors.Is(context.Cause(ctx), ErrCanceled) }

// Job is een lopende taak, zoals de handler hem ziet.
type Job struct {
	store.Job
	r     *Runner
	steps []store.JobStep
	next  int32
}

// Decode leest de parameters van de taak.
func (j *Job) Decode(v any) error { return json.Unmarshal(j.Params, v) }

// Done leest de state van een stap die bij een eerdere poging al lukte;
// false als er zo geen stap is. Step slaat zo'n stap over, dus een handler
// die zijn uitkomst later nodig heeft, haalt hem hier.
func (j *Job) Done(name string, v any) bool {
	for _, prev := range j.steps {
		if prev.Name == name && prev.Status == store.JobStatusSucceeded {
			return json.Unmarshal(prev.State, v) == nil
		}
	}
	return false
}

// Previous geeft de stappen van eerdere pogingen, op volgorde. Leeg bij de
// eerste poging.
func (j *Job) Previous() []store.JobStep { return slices.Clone(j.steps) }

// Keep laat de volgende stap zoals een eerdere poging hem achterliet en
// voert niets uit; voor een taak die na een herstart niet verder gaat.
func (j *Job) Keep() { j.next++ }

// Step voert één stap uit. Een stap die bij een eerdere poging al lukte,
// wordt overgeslagen; een onderbroken stap krijgt zijn bewaarde state terug.
// Stappen worden herkend aan hun volgorde, dus een handler moet ze altijd in
// dezelfde volgorde doorlopen.
func (j *Job) Step(ctx context.Context, name string, fn func(ctx context.Context, s *Step) error) error {
	seq := j.next
	j.next++
	s := &Step{job: j, seq: seq, name: name, state: []byte("{}")}
	for _, prev := range j.steps {
		if prev.Seq != seq {
			continue
		}
		if prev.Status == store.JobStatusSucceeded {
			return nil
		}
		s.state, s.log = prev.State, prev.Log
	}
	if err := s.save(ctx, store.JobStatusRunning, ""); err != nil {
		return err
	}
	err := fn(ctx, s)
	cause := context.Cause(ctx)
	switch {
	case err == nil:
		err = s.save(ctx, store.JobStatusSucceeded, "")
	case Interrupted(ctx):
		// Blijft "running" tot de taak hervat wordt.
		_ = s.save(ctx, store.JobStatusRunning, "")
	case errors.Is(err, ErrCanceled) || errors.Is(cause, ErrCanceled):
		_ = s.save(ctx, store.JobStatusCanceled, "")
	default:
		_ = s.save(ctx, store.JobStatusFailed, err.Error())
	}
	return err
}

// Step is een stap in uitvoering.
type Step struct {
	job   *Job
	seq   int32
	name  string
	state []byte
	log   []string
	mu    sync.Mutex
}

// State leest de bewaarde state van een eerdere poging in v; false als er
// geen was.
func (s *Step) State(v any) bool {
	if len(s.state) == 0 || string(s.state) == "{}" {
		return false
	}
	return json.Unmarshal(s.state, v) == nil
}

// SetState bewaart v meteen, zodat een hervatte stap verder kan waar hij was.
func (s *Step) SetState(ctx context.Context, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.state = b
	s.mu.Unlock()
	return s.save(ctx, store.JobStatusRunning, "")
}

// SetLog vervangt de uitvoer van de stap; Flush of het einde van de stap
// bewaart hem.
func (s *Step) SetLog(lines []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = lines
}

// Logf voegt een regel aan de uitvoer toe.
func (s *Step) Logf(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.log = append(s.log, fmt.Sprintf(format, args...))
}

// Flush bewaart de uitvoer tot nu toe.
func (s *Step) Flush(ctx context.Context) error { return s.save(ctx, store.JobStatusRunning, "") }

// maxLogLines houdt de uitvoer per stap binnen de perken.
const maxLogLines = 500

func (s *Step) save(ctx context.Context, status store.JobStatus, msg string) error {
	s.mu.Lock()
	log := s.log
	if len(log) > maxLogLines {
		log = append([]string{fmt.Sprintf("… %d regels weggelaten", len(log)-maxLogLines+1)}, log[len(log)-maxLogLines+1:]...)
	}
	params := store.SaveJobStepParams{
		JobID: s.job.ID, Attempts: s.job.Attempts, Seq: s.seq, Name: s.name, Status: status, State: s.state, Log: log, Error: msg,
	}
	s.mu.Unlock()
	if params.Log == nil {
		params.Log = []string{}
	}
	if status != store.JobStatusRunning {
		now := time.Now()
		params.FinishedAt = &now
	}
	// Ook na annuleren moet de stap nog bewaard worden. Het einde van een
	// stap wacht tot de database terug is; tussentijdse uitvoer alleen
	// zolang de taak loopt.
	if status != store.JobStatusRunning {
		ctx = context.WithoutCancel(ctx)
	}
	return s.job.r.persist(ctx, s.job.ID, func(ctx context.Context) error {
		n, err := s.job.r.q.SaveJobStep(ctx, params)
		if err == nil && n == 0 {
			return errLost
		}
		return err
	})
}

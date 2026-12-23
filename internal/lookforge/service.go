// Package lookforge is the fetch API for LookForge (plugin lookforge):
// LookForge pulls the static files of a website through ClusterForge, to
// build a theme from them. An administrator approves each directory once
// (on the host, or inside a container volume); LookForge then lists the
// approved apps and fetches a bundle with an API token that has only the
// scope lookforge.fetch. Every fetch is in the audit log and its bundle is
// removed after 24 hours.
package lookforge

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Plugin is the key in the plugin catalog.
const Plugin = "lookforge"

// Scope is the API token scope for the fetch API.
const Scope = "lookforge.fetch"

// Limits of the fetch API.
const (
	// PerHour is the most fetches per token and per app in an hour.
	PerHour = 10
	// Keep is how long a bundle stays.
	Keep = 24 * time.Hour
	// parallel is how many fetches run at once on the server.
	parallel = 2
)

// Bus reaches the agents.
type Bus interface {
	WebFiles(ctx context.Context, nodeID uuid.UUID, req protocol.WebFilesRequest) (protocol.WebFilesResponse, error)
}

// Errors the API turns into codes.
var (
	ErrNotFound     = errors.New("niet gevonden")
	ErrRunning      = errors.New("er loopt al een ophaling voor deze app")
	ErrRateLimited  = fmt.Errorf("hoogstens %d ophalingen per uur per sleutel en per app", PerHour)
	ErrNotReady     = errors.New("de ophaling is nog niet klaar")
	ErrAgentTooOld  = fmt.Errorf("de agent van deze node is te oud (protocol %d nodig): Nodes → Agents bijwerken", protocol.WebFilesSince)
	errBundleExpire = errors.New("het pakket is verlopen")
)

// FieldError is an input error the page shows as it is.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// Service is the plugin.
type Service struct {
	pool *pgxpool.Pool
	ev   *events.Writer
	log  *slog.Logger
	Bus  Bus
	// Enabled says whether the plugin is on; nil = on.
	Enabled func() bool
	Now     func() time.Time

	sem chan struct{}
	wg  sync.WaitGroup
}

// NewService creates the plugin.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, bus Bus) *Service {
	return &Service{pool: pool, ev: ev, log: log, Bus: bus, Now: time.Now, sem: make(chan struct{}, parallel)}
}

func (s *Service) event(ctx context.Context, actor events.Actor, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, Action: action, SubjectType: "plugin", SubjectID: Plugin, Payload: payload}); err != nil {
		s.log.Warn("lookforge: writing the audit log failed", "err", err)
	}
}

// Source is an approved directory.
type Source struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	NodeID     uuid.UUID `json:"node_id"`
	NodeName   string    `json:"node_name"`
	Container  string    `json:"container,omitempty"`
	Path       string    `json:"path"`
	PublicURL  string    `json:"public_url,omitempty"`
	ApprovedBy string    `json:"approved_by,omitempty"`
	ApprovedAt time.Time `json:"approved_at"`
	// Supported: the agent of the node knows the web files requests.
	Supported bool `json:"supported"`
}

const sourceCols = `s.id, s.name, s.node_id, n.hostname, s.container, s.path, s.public_url, coalesce(u.username, ''), s.approved_at,
	coalesce((SELECT a.protocol_version FROM agents a WHERE a.node_id = s.node_id AND a.revoked_at IS NULL ORDER BY a.protocol_version DESC LIMIT 1), 0)`

const sourceFrom = ` FROM lookforge_sources s JOIN nodes n ON n.id = s.node_id LEFT JOIN users u ON u.id = s.approved_by`

func scanSource(row pgx.Row) (Source, error) {
	var src Source
	var proto int
	err := row.Scan(&src.ID, &src.Name, &src.NodeID, &src.NodeName, &src.Container, &src.Path, &src.PublicURL, &src.ApprovedBy, &src.ApprovedAt, &proto)
	src.Supported = proto >= protocol.WebFilesSince
	return src, err
}

// Sources are the approved directories.
func (s *Service) Sources(ctx context.Context) ([]Source, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+sourceCols+sourceFrom+` ORDER BY lower(s.name), n.hostname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		src, err := scanSource(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}

func (s *Service) source(ctx context.Context, id uuid.UUID) (Source, error) {
	src, err := scanSource(s.pool.QueryRow(ctx, `SELECT `+sourceCols+sourceFrom+` WHERE s.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return src, ErrNotFound
	}
	return src, err
}

func (s *Service) nodeProtocol(ctx context.Context, node uuid.UUID) (int, error) {
	var proto int
	err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT a.protocol_version FROM agents a WHERE a.node_id = n.id AND a.revoked_at IS NULL ORDER BY a.protocol_version DESC LIMIT 1), 0) FROM nodes n WHERE n.id = $1`, node).Scan(&proto)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, &FieldError{"onbekende node"}
	}
	return proto, err
}

// SourceInput is what an administrator approves.
type SourceInput struct {
	Name      string    `json:"name"`
	NodeID    uuid.UUID `json:"node_id"`
	Container string    `json:"container"`
	Path      string    `json:"path"`
	PublicURL string    `json:"public_url"`
}

// Preview is what a fetch of a directory would contain.
type Preview struct {
	Root    string                `json:"root"`
	Files   int                   `json:"files"`
	Bytes   int64                 `json:"bytes"`
	Skipped []protocol.WebSkipped `json:"skipped"`
}

func (s *Service) check(ctx context.Context, in *SourceInput) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Container = strings.TrimSpace(in.Container)
	in.Path = strings.TrimSpace(in.Path)
	in.PublicURL = strings.TrimSpace(in.PublicURL)
	if in.Name == "" || len(in.Name) > 100 {
		return &FieldError{"geef de app een naam (hoogstens 100 tekens)"}
	}
	if in.Container != "" && !protocol.ValidContainerName(in.Container) {
		return &FieldError{fmt.Sprintf("%q is geen geldige containernaam", in.Container)}
	}
	if in.Container == "" {
		if msg := protocol.ValidWebRoot(in.Path); msg != "" {
			return &FieldError{msg}
		}
	} else if !strings.HasPrefix(in.Path, "/") || len(in.Path) > 1024 || strings.Contains(in.Path, "..") {
		return &FieldError{"geef een absoluut pad in de container"}
	}
	if in.PublicURL != "" {
		u, err := url.Parse(in.PublicURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
			return &FieldError{"de publieke URL moet met https:// of http:// beginnen"}
		}
	}
	proto, err := s.nodeProtocol(ctx, in.NodeID)
	if err != nil {
		return err
	}
	if proto < protocol.WebFilesSince {
		return &FieldError{ErrAgentTooOld.Error()}
	}
	return nil
}

// Preview lists what a directory would give, without saving anything.
func (s *Service) Preview(ctx context.Context, in SourceInput) (Preview, error) {
	if err := s.check(ctx, &in); err != nil {
		return Preview{}, err
	}
	return s.list(ctx, in.NodeID, in.Container, in.Path)
}

func (s *Service) list(ctx context.Context, node uuid.UUID, container, path string) (Preview, error) {
	res, err := s.Bus.WebFiles(ctx, node, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Container: container, Path: path})
	if err != nil {
		return Preview{}, &FieldError{"de agent antwoordt niet: " + err.Error()}
	}
	if res.Error != "" {
		return Preview{}, &FieldError{res.Error}
	}
	p := Preview{Root: res.Root, Files: len(res.Files), Skipped: res.Skipped}
	if p.Skipped == nil {
		p.Skipped = []protocol.WebSkipped{}
	}
	for _, f := range res.Files {
		p.Bytes += max(f.Size, 0)
	}
	return p, nil
}

// AddSource approves a directory after a successful listing (audit
// lookforge.source_approved).
func (s *Service) AddSource(ctx context.Context, user uuid.UUID, in SourceInput) (Source, error) {
	if err := s.check(ctx, &in); err != nil {
		return Source{}, err
	}
	p, err := s.list(ctx, in.NodeID, in.Container, in.Path)
	if err != nil {
		return Source{}, err
	}
	var id uuid.UUID
	err = s.pool.QueryRow(ctx, `INSERT INTO lookforge_sources (name, node_id, container, path, public_url, approved_by)
		VALUES ($1, $2, $3, $4, $5, $6) ON CONFLICT (node_id, container, path) DO NOTHING RETURNING id`,
		in.Name, in.NodeID, in.Container, in.Path, in.PublicURL, user).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Source{}, &FieldError{"deze map is al goedgekeurd"}
	}
	if err != nil {
		return Source{}, err
	}
	src, err := s.source(ctx, id)
	if err != nil {
		return src, err
	}
	s.event(ctx, events.User(user), "lookforge.source_approved", map[string]any{
		"name": src.Name, "node": src.NodeName, "container": src.Container, "path": src.Path, "root": p.Root, "files": p.Files,
	})
	return src, nil
}

// RemoveSource withdraws an approval; its fetches go with it.
func (s *Service) RemoveSource(ctx context.Context, user uuid.UUID, id uuid.UUID) error {
	src, err := s.source(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM lookforge_sources WHERE id = $1`, id); err != nil {
		return err
	}
	s.event(ctx, events.User(user), "lookforge.source_removed", map[string]any{
		"name": src.Name, "node": src.NodeName, "container": src.Container, "path": src.Path,
	})
	return nil
}

// Suggest asks the agent of a node for likely web roots.
func (s *Service) Suggest(ctx context.Context, node uuid.UUID) ([]protocol.WebRootSuggestion, error) {
	proto, err := s.nodeProtocol(ctx, node)
	if err != nil {
		return nil, err
	}
	if proto < protocol.WebFilesSince {
		return nil, &FieldError{ErrAgentTooOld.Error()}
	}
	res, err := s.Bus.WebFiles(ctx, node, protocol.WebFilesRequest{Op: protocol.WebFilesOpSuggest})
	if err != nil {
		return nil, &FieldError{"de agent antwoordt niet: " + err.Error()}
	}
	if res.Error != "" {
		return nil, &FieldError{res.Error}
	}
	if res.Suggestions == nil {
		res.Suggestions = []protocol.WebRootSuggestion{}
	}
	return res.Suggestions, nil
}

// App is an approved source as the fetch API shows it.
type App struct {
	AppID     uuid.UUID `json:"app_id"`
	Name      string    `json:"name"`
	NodeID    uuid.UUID `json:"node_id"`
	NodeName  string    `json:"node_name"`
	PublicURL string    `json:"public_url,omitempty"`
}

// Apps are the apps the fetch API may fetch.
func (s *Service) Apps(ctx context.Context) ([]App, error) {
	srcs, err := s.Sources(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]App, 0, len(srcs))
	for _, src := range srcs {
		out = append(out, App{AppID: src.ID, Name: src.Name, NodeID: src.NodeID, NodeName: src.NodeName, PublicURL: src.PublicURL})
	}
	return out, nil
}

// Fetch is one fetch.
type Fetch struct {
	ID         uuid.UUID  `json:"fetch_id"`
	AppID      uuid.UUID  `json:"app_id"`
	AppName    string     `json:"app_name"`
	TokenName  string     `json:"token_name,omitempty"`
	Status     string     `json:"status"`
	Error      string     `json:"error,omitempty"`
	Files      int        `json:"files"`
	Skipped    int        `json:"skipped"`
	Bytes      int64      `json:"bytes"`
	CreatedAt  time.Time  `json:"created_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	ExpiresAt  time.Time  `json:"expires_at"`

	tokenID *uuid.UUID
}

const fetchCols = `f.id, f.source_id, s.name, f.token_name, f.status, f.error, f.files, f.skipped, f.bytes, f.created_at, f.finished_at, f.expires_at, f.token_id`

const fetchFrom = ` FROM lookforge_fetches f JOIN lookforge_sources s ON s.id = f.source_id`

func scanFetch(row pgx.Row) (Fetch, error) {
	var f Fetch
	err := row.Scan(&f.ID, &f.AppID, &f.AppName, &f.TokenName, &f.Status, &f.Error, &f.Files, &f.Skipped, &f.Bytes, &f.CreatedAt, &f.FinishedAt, &f.ExpiresAt, &f.tokenID)
	return f, err
}

// Token is the API token that asks.
type Token struct {
	ID   uuid.UUID
	Name string
}

// Start queues a fetch of an app for a token.
func (s *Service) Start(ctx context.Context, tok Token, app uuid.UUID) (Fetch, error) {
	src, err := s.source(ctx, app)
	if err != nil {
		return Fetch{}, err
	}
	if !src.Supported {
		return Fetch{}, ErrAgentTooOld
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Fetch{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// One start at a time per app, so the checks below cannot race.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM lookforge_sources WHERE id = $1 FOR UPDATE`, app); err != nil {
		return Fetch{}, err
	}
	var running, perApp, perToken int
	if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE source_id = $1 AND (status IN ('queued', 'running') OR status = 'removed' AND finished_at IS NULL)),
		count(*) FILTER (WHERE source_id = $1 AND created_at > now() - interval '1 hour'),
		count(*) FILTER (WHERE token_id = $2 AND created_at > now() - interval '1 hour')
		FROM lookforge_fetches`, app, tok.ID).Scan(&running, &perApp, &perToken); err != nil {
		return Fetch{}, err
	}
	switch {
	case running > 0:
		return Fetch{}, ErrRunning
	case perApp >= PerHour || perToken >= PerHour:
		return Fetch{}, ErrRateLimited
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `INSERT INTO lookforge_fetches (source_id, token_id, token_name, expires_at)
		VALUES ($1, $2, $3, now() + $4::interval) RETURNING id`, app, tok.ID, tok.Name, fmt.Sprintf("%d seconds", int(Keep.Seconds()))).Scan(&id); err != nil {
		return Fetch{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Fetch{}, err
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.run(context.WithoutCancel(ctx), id, src)
	}()
	return s.fetch(ctx, id)
}

// Wait waits for running fetches (tests and shutdown).
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) fetch(ctx context.Context, id uuid.UUID) (Fetch, error) {
	f, err := scanFetch(s.pool.QueryRow(ctx, `SELECT `+fetchCols+fetchFrom+` WHERE f.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return f, ErrNotFound
	}
	return f, err
}

// Get gives a fetch of this token; another token's fetch does not exist.
func (s *Service) Get(ctx context.Context, tok Token, id uuid.UUID) (Fetch, error) {
	f, err := s.fetch(ctx, id)
	if err != nil {
		return f, err
	}
	if f.tokenID == nil || *f.tokenID != tok.ID || f.Status == statusRemoved {
		return Fetch{}, ErrNotFound
	}
	return f, nil
}

// Bundle gives the zip of a finished fetch of this token.
func (s *Service) Bundle(ctx context.Context, tok Token, id uuid.UUID) (Fetch, []byte, error) {
	f, err := s.Get(ctx, tok, id)
	if err != nil {
		return f, nil, err
	}
	if f.Status != "done" {
		return f, nil, ErrNotReady
	}
	var b []byte
	if err := s.pool.QueryRow(ctx, `SELECT bundle FROM lookforge_fetches WHERE id = $1`, id).Scan(&b); err != nil {
		return f, nil, err
	}
	if b == nil {
		return f, nil, errBundleExpire
	}
	return f, b, nil
}

// statusRemoved is a fetch its token deleted: gone for the API and the page,
// but it still counts for the limits of Start until they no longer look at it.
const statusRemoved = "removed"

// Delete removes a fetch of this token and its bundle.
func (s *Service) Delete(ctx context.Context, tok Token, id uuid.UUID) error {
	if _, err := s.Get(ctx, tok, id); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE lookforge_fetches SET status = $2, bundle = NULL, expires_at = least(expires_at, created_at + interval '1 hour')
		WHERE id = $1`, id, statusRemoved)
	return err
}

// manifest is the file manifest.json in every bundle.
type manifest struct {
	App       string                `json:"app"`
	AppID     uuid.UUID             `json:"app_id"`
	PublicURL string                `json:"public_url,omitempty"`
	FetchedAt time.Time             `json:"fetched_at"`
	Files     []protocol.WebFile    `json:"files"`
	Skipped   []protocol.WebSkipped `json:"skipped"`
}

// manifestName is the name of the manifest in the bundle; the files of the
// site are under site/ so they can never collide with it.
const manifestName = "clusterforge-manifest.json"

func (s *Service) run(ctx context.Context, id uuid.UUID, src Source) {
	s.sem <- struct{}{}
	defer func() { <-s.sem }()
	_, _ = s.pool.Exec(ctx, `UPDATE lookforge_fetches SET status = 'running' WHERE id = $1 AND status = 'queued'`, id)
	bundle, m, err := s.collect(ctx, src)
	// Deleted while it ran: only note that it is no longer running.
	defer func() {
		_, _ = s.pool.Exec(ctx, `UPDATE lookforge_fetches SET finished_at = now() WHERE id = $1 AND status = $2 AND finished_at IS NULL`, id, statusRemoved)
	}()
	tokenName := ""
	_ = s.pool.QueryRow(ctx, `SELECT token_name FROM lookforge_fetches WHERE id = $1`, id).Scan(&tokenName)
	if err != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE lookforge_fetches SET status = 'failed', error = $2, finished_at = now() WHERE id = $1 AND status <> $3`, id, err.Error(), statusRemoved)
		s.event(ctx, events.System(), "lookforge.fetch_failed", map[string]any{"app": src.Name, "token": tokenName, "error": err.Error()})
		return
	}
	var size int64
	for _, f := range m.Files {
		size += f.Size
	}
	res, err := s.pool.Exec(ctx, `UPDATE lookforge_fetches SET status = 'done', files = $2, skipped = $3, bytes = $4, bundle = $5, finished_at = now()
		WHERE id = $1 AND status <> $6`, id, len(m.Files), len(m.Skipped), size, bundle, statusRemoved)
	if err != nil || res.RowsAffected() == 0 {
		// Deleted while it ran (DELETE or the approval was withdrawn).
		return
	}
	s.event(ctx, events.System(), "lookforge.fetched", map[string]any{
		"app": src.Name, "token": tokenName, "files": len(m.Files), "skipped": len(m.Skipped), "bytes": size,
	})
}

// collect lists the files on the agent, reads each in chunks, checks its
// hash and writes the zip.
func (s *Service) collect(ctx context.Context, src Source) ([]byte, manifest, error) {
	m := manifest{App: src.Name, AppID: src.ID, PublicURL: src.PublicURL, FetchedAt: s.Now().UTC(), Files: []protocol.WebFile{}}
	lctx, cancel := context.WithTimeout(ctx, protocol.WebFilesTimeout+10*time.Second)
	res, err := s.Bus.WebFiles(lctx, src.NodeID, protocol.WebFilesRequest{Op: protocol.WebFilesOpList, Container: src.Container, Path: src.Path})
	cancel()
	if err != nil {
		return nil, m, fmt.Errorf("de agent antwoordt niet: %w", err)
	}
	if res.Error != "" {
		return nil, m, errors.New(res.Error)
	}
	m.Skipped = append(m.Skipped, res.Skipped...)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	var total int64
	for _, f := range res.Files {
		// The agent decides what it sends, so check it again: the size sets
		// a buffer and the path ends up in the zip.
		if why := webFileRefused(f); why != "" {
			m.Skipped = append(m.Skipped, protocol.WebSkipped{Path: f.Path, Why: why})
			continue
		}
		if len(m.Files) >= protocol.MaxWebFiles || total+f.Size > protocol.MaxWebBundle || f.Size > protocol.MaxWebFile {
			m.Skipped = append(m.Skipped, protocol.WebSkipped{Path: f.Path, Why: "bundle full"})
			continue
		}
		data, err := s.readFile(ctx, src, f)
		if err != nil {
			m.Skipped = append(m.Skipped, protocol.WebSkipped{Path: f.Path, Why: err.Error()})
			continue
		}
		w, err := zw.Create("site/" + f.Path)
		if err != nil {
			return nil, m, err
		}
		if _, err := w.Write(data); err != nil {
			return nil, m, err
		}
		m.Files = append(m.Files, f)
		total += f.Size
	}
	if m.Skipped == nil {
		m.Skipped = []protocol.WebSkipped{}
	}
	w, err := zw.Create(manifestName)
	if err != nil {
		return nil, m, err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		return nil, m, err
	}
	if err := zw.Close(); err != nil {
		return nil, m, err
	}
	return buf.Bytes(), m, nil
}

// webFileRefused says why a file of the listing cannot be fetched, or "".
func webFileRefused(f protocol.WebFile) string {
	if f.Size < 0 || f.Path == "" || path.Clean("/"+f.Path) != "/"+f.Path || strings.ContainsAny(f.Path, "\\\x00\r\n") {
		return "invalid"
	}
	return protocol.WebFileAllowed(f.Path)
}

func (s *Service) readFile(ctx context.Context, src Source, f protocol.WebFile) ([]byte, error) {
	data := make([]byte, 0, f.Size)
	for {
		rctx, cancel := context.WithTimeout(ctx, protocol.WebFilesTimeout)
		res, err := s.Bus.WebFiles(rctx, src.NodeID, protocol.WebFilesRequest{
			Op: protocol.WebFilesOpRead, Container: src.Container, Path: src.Path, File: f.Path, Offset: int64(len(data)), Length: protocol.WebChunk,
		})
		cancel()
		switch {
		case err != nil:
			return nil, errors.New("unreadable")
		case res.Error != "":
			return nil, errors.New("unreadable")
		}
		data = append(data, res.Data...)
		if int64(len(data)) > f.Size {
			return nil, errors.New("changed")
		}
		if res.EOF || len(res.Data) == 0 {
			break
		}
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != f.SHA256 {
		// The file changed between the listing and the reading.
		return nil, errors.New("changed")
	}
	return data, nil
}

// Tick removes expired fetches.
func (s *Service) Tick(ctx context.Context) {
	if _, err := s.pool.Exec(ctx, `DELETE FROM lookforge_fetches WHERE expires_at < now()`); err != nil {
		s.log.Warn("lookforge: removing expired fetches failed", "err", err)
	}
}

// Loop runs while the server runs. A fetch that was queued or running when
// the server stopped has failed.
func (s *Service) Loop(ctx context.Context) {
	_, _ = s.pool.Exec(ctx, `UPDATE lookforge_fetches SET status = 'failed', error = 'de server is herstart', finished_at = now()
		WHERE status IN ('queued', 'running')`)
	_, _ = s.pool.Exec(ctx, `UPDATE lookforge_fetches SET finished_at = now() WHERE status = $1 AND finished_at IS NULL`, statusRemoved)
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	s.Tick(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Tick(ctx)
		}
	}
}

// View is the admin page.
type View struct {
	Sources []Source `json:"sources"`
	Fetches []Fetch  `json:"fetches"`
}

// View reads the admin page.
func (s *Service) View(ctx context.Context) (View, error) {
	v := View{Fetches: []Fetch{}}
	var err error
	if v.Sources, err = s.Sources(ctx); err != nil {
		return v, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+fetchCols+fetchFrom+` WHERE f.status <> $1 ORDER BY f.created_at DESC LIMIT 50`, statusRemoved)
	if err != nil {
		return v, err
	}
	defer rows.Close()
	for rows.Next() {
		f, err := scanFetch(rows)
		if err != nil {
			return v, err
		}
		v.Fetches = append(v.Fetches, f)
	}
	return v, rows.Err()
}

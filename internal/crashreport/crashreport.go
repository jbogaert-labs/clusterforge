// Package crashreport is de crashreporter (Jonas 19/12, Instellingen →
// Crashreporter). Hij vangt fouten en panics van de server op:
//
//   - een slog.Handler rond de gewone logger bewaart elke regel vanaf het
//     ingestelde niveau (error of warn), met de stack als die er is;
//   - de recover()-plekken (taken, achtergrondlussen, HTTP) loggen al met
//     "panic" en "stack"; die worden niveau panic;
//   - een harde crash (fatal error, een panic die niemand opving) schrijft
//     de Go-runtime via debug.SetCrashOutput naar een bestand; bij de
//     volgende start komt dat als niveau fatal in de lijst.
//
// Gelijke meldingen (zelfde niveau, bron en tekst) worden één rij met een
// teller, zodat een fout in een lus de tabel niet vult. Alles staat in de
// database, dus elke server van een ClusterForge-cluster schrijft in
// dezelfde lijst; zolang de database weg is, blijft het in het geheugen.
//
// Er gaat niets vanzelf naar buiten: exporteren en melden op GitHub doet
// een beheerder zelf. Wachtwoorden, tokens en sleutels worden vóór het
// bewaren weggepoetst; adressen verbergen kan bij het exporteren.
package crashreport

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Niveaus, van zwaar naar licht.
const (
	LevelFatal = "fatal"
	LevelPanic = "panic"
	LevelError = "error"
	LevelWarn  = "warn"
)

// Grenzen.
const (
	maxMessage = 2000
	maxDetail  = 8000
	maxStack   = 64 * 1024
	memKeep    = 200
)

// Entry is één (gegroepeerde) melding.
type Entry struct {
	ID          int64     `json:"id"`
	Fingerprint string    `json:"fingerprint"`
	Level       string    `json:"level"`
	Source      string    `json:"source"`
	Message     string    `json:"message"`
	Detail      string    `json:"detail"`
	Stack       string    `json:"stack"`
	Host        string    `json:"host"`
	Version     string    `json:"version"`
	Count       int       `json:"count"`
	FirstSeen   time.Time `json:"first_seen"`
	LastSeen    time.Time `json:"last_seen"`
}

// Settings is wat de beheerder instelt.
type Settings struct {
	Enabled         bool       `json:"enabled"`
	MinLevel        string     `json:"min_level"`
	Keep            int        `json:"keep"`
	RedactAddresses bool       `json:"redact_addresses"`
	UpdatedAt       *time.Time `json:"updated_at,omitempty"`
}

// DefaultSettings: aan, vanaf error, 200 rijen, adressen verbergen.
func DefaultSettings() Settings {
	return Settings{Enabled: true, MinLevel: LevelError, Keep: 200, RedactAddresses: true}
}

// ValidationError: een instelling klopt niet.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// Validate controleert de instellingen.
func (s Settings) Validate() error {
	if s.MinLevel != LevelError && s.MinLevel != LevelWarn {
		return &ValidationError{"niveau: kies error of warn"}
	}
	if s.Keep < 20 || s.Keep > 2000 {
		return &ValidationError{"bewaren: tussen 20 en 2000 meldingen"}
	}
	return nil
}

// Recorder vangt meldingen op en bewaart ze.
type Recorder struct {
	Version string
	Host    string
	Now     func() time.Time

	started time.Time
	// own logt over de recorder zelf, buiten de handler (geen lus).
	own *slog.Logger

	enabled  atomic.Bool
	minLevel atomic.Int64 // slog.Level
	keep     atomic.Int64

	mu       sync.Mutex
	pool     *pgxpool.Pool
	mem      map[string]*Entry
	queue    chan Entry
	crashDir string
	fatalOn  bool
	nextID   int64
}

// New maakt een recorder met de standaardinstellingen. own logt over de
// recorder zelf; geef de logger zonder deze handler.
func New(version, host string, own *slog.Logger) *Recorder {
	if own == nil {
		own = slog.New(slog.DiscardHandler)
	}
	r := &Recorder{Version: version, Host: host, Now: time.Now, own: own,
		mem: map[string]*Entry{}, queue: make(chan Entry, 512)}
	r.started = r.Now()
	r.apply(DefaultSettings())
	return r
}

func (r *Recorder) apply(s Settings) {
	r.enabled.Store(s.Enabled)
	lvl := slog.LevelError
	if s.MinLevel == LevelWarn {
		lvl = slog.LevelWarn
	}
	r.minLevel.Store(int64(lvl))
	r.keep.Store(int64(s.Keep))
}

// Started is wanneer de recorder (de server) startte.
func (r *Recorder) Started() time.Time { return r.started }

// FatalCapture zegt of harde crashes naar een bestand gaan.
func (r *Recorder) FatalCapture() (bool, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.fatalOn, r.crashDir
}

// Handler zet de recorder rond een gewone slog.Handler.
func (r *Recorder) Handler(inner slog.Handler) slog.Handler {
	return &handler{r: r, inner: inner}
}

type handler struct {
	r      *Recorder
	inner  slog.Handler
	attrs  []slog.Attr
	groups []string
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l) || (h.r.enabled.Load() && int64(l) >= h.r.minLevel.Load())
}

func (h *handler) Handle(ctx context.Context, rec slog.Record) error {
	var err error
	if h.inner.Enabled(ctx, rec.Level) {
		err = h.inner.Handle(ctx, rec)
	}
	if h.r.enabled.Load() && int64(rec.Level) >= h.r.minLevel.Load() {
		h.r.fromRecord(rec, h.attrs, h.groups)
	}
	return err
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	n := *h
	n.inner = h.inner.WithAttrs(as)
	n.attrs = append(append([]slog.Attr{}, h.attrs...), as...)
	return &n
}

func (h *handler) WithGroup(name string) slog.Handler {
	n := *h
	n.inner = h.inner.WithGroup(name)
	n.groups = append(append([]string{}, h.groups...), name)
	return &n
}

// fromRecord maakt een Entry van een logregel.
func (r *Recorder) fromRecord(rec slog.Record, pre []slog.Attr, groups []string) {
	e := Entry{Level: LevelError, Message: rec.Message}
	if rec.Level < slog.LevelError {
		e.Level = LevelWarn
	}
	var detail []string
	var path string
	prefix := strings.Join(groups, ".")
	add := func(a slog.Attr) {
		flatten(prefix, a, func(k string, v string) {
			base := k
			if i := strings.LastIndexByte(k, '.'); i >= 0 {
				base = k[i+1:]
			}
			switch base {
			case "stack":
				e.Stack = v
				return
			case "panic":
				e.Level = LevelPanic
			}
			switch base {
			case "job", "loop", "component", "plugin", "kind", "module":
				if e.Source == "" {
					e.Source = base + ":" + v
				}
			case "path":
				if path == "" {
					path = v
				}
			}
			detail = append(detail, k+"="+v)
		})
	}
	for _, a := range pre {
		add(a)
	}
	rec.Attrs(func(a slog.Attr) bool {
		add(a)
		return true
	})
	switch {
	case e.Source == "" && path != "":
		e.Source = "http:" + path
	case e.Source == "component:http" && path != "":
		e.Source = "http:" + path
	case e.Source == "":
		e.Source = "server"
	}
	e.Detail = strings.Join(detail, "\n")
	r.Record(e)
}

func flatten(prefix string, a slog.Attr, fn func(k, v string)) {
	a.Value = a.Value.Resolve()
	k := a.Key
	if prefix != "" && k != "" {
		k = prefix + "." + k
	} else if k == "" {
		k = prefix
	}
	if a.Value.Kind() == slog.KindGroup {
		for _, g := range a.Value.Group() {
			flatten(k, g, fn)
		}
		return
	}
	v := a.Value.String()
	if secretKey.MatchString(a.Key) {
		v = "[hidden]"
	}
	fn(k, v)
}

// Record bewaart een melding (niveau, bron en tekst zijn genoeg). Veilig
// vanuit elke goroutine; blokkeert nooit.
func (r *Recorder) Record(e Entry) {
	now := r.Now()
	e.Message = clip(Scrub(strings.TrimSpace(e.Message)), maxMessage)
	if e.Message == "" {
		e.Message = "(geen melding)"
	}
	e.Detail = clip(Scrub(e.Detail), maxDetail)
	e.Stack = clip(Scrub(e.Stack), maxStack)
	if e.Host == "" {
		e.Host = r.Host
	}
	if e.Version == "" {
		e.Version = r.Version
	}
	if e.Count == 0 {
		e.Count = 1
	}
	if e.FirstSeen.IsZero() {
		e.FirstSeen = now
	}
	if e.LastSeen.IsZero() {
		e.LastSeen = e.FirstSeen
	}
	e.Fingerprint = Fingerprint(e.Level, e.Source, e.Message)

	r.mu.Lock()
	if m, ok := r.mem[e.Fingerprint]; ok {
		m.Count += e.Count
		m.LastSeen, m.Detail, m.Host, m.Version = e.LastSeen, e.Detail, e.Host, e.Version
		if e.Stack != "" {
			m.Stack = e.Stack
		}
	} else {
		r.nextID++
		c := e
		c.ID = -r.nextID
		r.mem[e.Fingerprint] = &c
		if len(r.mem) > memKeep {
			r.dropOldestLocked()
		}
	}
	r.mu.Unlock()

	select {
	case r.queue <- e:
	default:
		// De schrijver loopt achter: het geheugen houdt het bij.
	}
}

func (r *Recorder) dropOldestLocked() {
	var oldest string
	var at time.Time
	for k, v := range r.mem {
		if oldest == "" || v.LastSeen.Before(at) {
			oldest, at = k, v.LastSeen
		}
	}
	delete(r.mem, oldest)
}

// Fingerprint groepeert gelijke meldingen. ID's en cijfers tellen niet
// mee, zodat "poging 3" en "poging 4", of dezelfde fout in twee taken, één
// rij zijn.
func Fingerprint(level, source, msg string) string {
	norm := func(s string) string { return digits.ReplaceAllString(uuidRe.ReplaceAllString(s, "<id>"), "#") }
	h := sha1.Sum([]byte(level + "\x00" + norm(source) + "\x00" + norm(msg)))
	return hex.EncodeToString(h[:10])
}

var (
	digits = regexp.MustCompile(`[0-9]+`)
	uuidRe = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// Niet midden in een UTF-8-teken knippen.
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n] + "…"
}

var (
	secretKey = regexp.MustCompile(`(?i)(pass(word)?|secret|token|api[_-]?key|private[_-]?key|authorization|cookie|totp|otp|credential)`)
	secretVal = regexp.MustCompile(`(?i)\b(pass(word)?|secret|token|api[_-]?key|authorization|cookie)(\s*[=:]\s*|\s+)("[^"]*"|'[^']*'|[^\s,;&]+)`)
	// jsonSecret is "password":"..." en "client_secret": "..." in JSON (ook
	// met \" in een string die zelf JSON bevat).
	jsonSecret = regexp.MustCompile(`(?i)(\\?"[a-z0-9_-]*(pass(word)?|secret|token|api[_-]?key|authorization|cookie)[a-z0-9_-]*\\?"\s*:\s*)(\\?"(?:[^"\\]|\\[^"])*\\?"|[^\s,}]+)`)
	// cfToken zijn de tokens van ClusterForge zelf (cfa_, cfe_, cfi_, cfr_).
	cfToken    = regexp.MustCompile(`\bcf[aeir]_[A-Za-z0-9_-]{8,}`)
	pemKey     = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`)
	bearer     = regexp.MustCompile(`(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	urlUser    = regexp.MustCompile(`([a-z][a-z0-9+.-]*://)[^/@\s:]+:[^/@\s]+@`)
	ipv4       = regexp.MustCompile(`\b(?:25[0-5]|2[0-4]\d|1?\d?\d)(?:\.(?:25[0-5]|2[0-4]\d|1?\d?\d)){3}\b`)
	ipv6       = regexp.MustCompile(`(?i)\b[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){2,7}\b`)
	modVersion = regexp.MustCompile(`^v[0-9]`)
	email      = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)
)

// Scrub poetst wachtwoorden, tokens en wachtwoorden in URL's weg. Altijd,
// vóór het bewaren.
func Scrub(s string) string {
	if s == "" {
		return s
	}
	s = pemKey.ReplaceAllString(s, "[hidden private key]")
	s = jsonSecret.ReplaceAllString(s, `${1}"[hidden]"`)
	s = cfToken.ReplaceAllString(s, "[hidden token]")
	s = urlUser.ReplaceAllString(s, "${1}[hidden]@")
	s = bearer.ReplaceAllString(s, "${1} [hidden]")
	s = secretVal.ReplaceAllString(s, "${1}${3}[hidden]")
	return s
}

// RedactAddresses verbergt IP-adressen en e-mailadressen, voor een export
// die op GitHub komt.
func RedactAddresses(s string) string {
	s = email.ReplaceAllStringFunc(s, func(m string) string {
		// Go-modules (golang.org/toolchain@v0.0.1-go1.26.0.linux-amd64,
		// pkg@v1.2.3) zijn geen adres.
		if at := strings.IndexByte(m, '@'); at >= 0 && modVersion.MatchString(m[at+1:]) {
			return m
		}
		return "[e-mail]"
	})
	s = ipv4.ReplaceAllString(s, "[ip]")
	return ipv6.ReplaceAllStringFunc(s, func(m string) string {
		// Tijden zoals 12:30:45 zijn geen adres.
		if strings.Count(m, ":") < 3 && !strings.Contains(m, "::") {
			return m
		}
		return "[ip]"
	})
}

// --- database ---

// Attach koppelt de database; wat al in het geheugen zat, gaat erheen.
// Leest ook de instellingen. Start de schrijver tot ctx stopt.
func (r *Recorder) Attach(ctx context.Context, pool *pgxpool.Pool) {
	r.mu.Lock()
	r.pool = pool
	pending := make([]Entry, 0, len(r.mem))
	for _, e := range r.mem {
		pending = append(pending, *e)
	}
	r.mu.Unlock()
	if s, err := r.Settings(ctx); err == nil {
		r.apply(s)
	} else {
		r.own.Warn("crashreporter: instellingen lezen mislukt", "err", err)
	}
	// Wat al in de wachtrij stond, zit ook in pending: leegmaken.
drain:
	for {
		select {
		case <-r.queue:
		default:
			break drain
		}
	}
	for _, e := range pending {
		r.write(ctx, e)
	}
	go r.run(ctx)
}

func (r *Recorder) run(ctx context.Context) {
	prune := time.NewTicker(10 * time.Minute)
	defer prune.Stop()
	r.prune(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-r.queue:
			r.write(ctx, e)
		case <-prune.C:
			r.prune(ctx)
		}
	}
}

func (r *Recorder) write(ctx context.Context, e Entry) {
	r.mu.Lock()
	pool := r.pool
	r.mu.Unlock()
	if pool == nil {
		return
	}
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := pool.Exec(wctx, `INSERT INTO crash_reports (fingerprint, level, source, message, detail, stack, host, version, count, first_seen, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		ON CONFLICT (fingerprint) DO UPDATE SET count = crash_reports.count + EXCLUDED.count,
			last_seen = GREATEST(crash_reports.last_seen, EXCLUDED.last_seen), detail = EXCLUDED.detail,
			stack = CASE WHEN EXCLUDED.stack <> '' THEN EXCLUDED.stack ELSE crash_reports.stack END,
			host = EXCLUDED.host, version = EXCLUDED.version`,
		e.Fingerprint, e.Level, e.Source, e.Message, e.Detail, e.Stack, e.Host, e.Version, e.Count, e.FirstSeen, e.LastSeen)
	if err != nil {
		// Debug, niet warn: een warn kan zelf weer een melding worden.
		r.own.Debug("crashreporter: bewaren mislukt", "err", err)
	}
}

func (r *Recorder) prune(ctx context.Context) {
	r.mu.Lock()
	pool := r.pool
	r.mu.Unlock()
	if pool == nil {
		return
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, _ = pool.Exec(pctx, `DELETE FROM crash_reports WHERE id IN (
		SELECT id FROM crash_reports ORDER BY last_seen DESC OFFSET $1)`, r.keep.Load())
}

// Settings leest de instellingen (zonder rij: de standaard).
func (r *Recorder) Settings(ctx context.Context) (Settings, error) {
	s := DefaultSettings()
	r.mu.Lock()
	pool := r.pool
	r.mu.Unlock()
	if pool == nil {
		return s, nil
	}
	var at time.Time
	err := pool.QueryRow(ctx, `SELECT enabled, min_level, keep, redact_addresses, updated_at FROM crash_report_settings WHERE id`).
		Scan(&s.Enabled, &s.MinLevel, &s.Keep, &s.RedactAddresses, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.UpdatedAt = &at
	return s, nil
}

// Save bewaart de instellingen en past ze meteen toe.
func (r *Recorder) Save(ctx context.Context, by *uuid.UUID, in Settings) (Settings, error) {
	if err := in.Validate(); err != nil {
		return in, err
	}
	r.mu.Lock()
	pool := r.pool
	r.mu.Unlock()
	if pool == nil {
		return in, errors.New("crashreporter: geen database")
	}
	_, err := pool.Exec(ctx, `INSERT INTO crash_report_settings (id, enabled, min_level, keep, redact_addresses, updated_by, updated_at)
		VALUES (true, $1, $2, $3, $4, $5, now())
		ON CONFLICT (id) DO UPDATE SET enabled = $1, min_level = $2, keep = $3, redact_addresses = $4, updated_by = $5, updated_at = now()`,
		in.Enabled, in.MinLevel, in.Keep, in.RedactAddresses, by)
	if err != nil {
		return in, err
	}
	r.apply(in)
	r.prune(ctx)
	return r.Settings(ctx)
}

// Refresh leest de instellingen opnieuw (een andere server van het
// cluster kan ze gewijzigd hebben).
func (r *Recorder) Refresh(ctx context.Context) {
	if s, err := r.Settings(ctx); err == nil {
		r.apply(s)
	}
}

// List geeft de meldingen, nieuwste eerst. Zonder database (of als die
// faalt) wat in het geheugen van deze server zit; fromMemory zegt dat.
func (r *Recorder) List(ctx context.Context, limit int) (out []Entry, fromMemory bool, err error) {
	if limit <= 0 || limit > 2000 {
		limit = 2000
	}
	r.mu.Lock()
	pool := r.pool
	r.mu.Unlock()
	if pool != nil {
		rows, qerr := pool.Query(ctx, `SELECT id, fingerprint, level, source, message, detail, stack, host, version, count, first_seen, last_seen
			FROM crash_reports ORDER BY last_seen DESC LIMIT $1`, limit)
		if qerr == nil {
			defer rows.Close()
			for rows.Next() {
				var e Entry
				if err := rows.Scan(&e.ID, &e.Fingerprint, &e.Level, &e.Source, &e.Message, &e.Detail, &e.Stack,
					&e.Host, &e.Version, &e.Count, &e.FirstSeen, &e.LastSeen); err != nil {
					return nil, false, err
				}
				out = append(out, e)
			}
			if err := rows.Err(); err == nil {
				return out, false, nil
			}
			out = nil
		}
	}
	r.mu.Lock()
	for _, e := range r.mem {
		out = append(out, *e)
	}
	r.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, true, nil
}

// Clear wist alle meldingen (database en geheugen). Geeft het aantal.
func (r *Recorder) Clear(ctx context.Context) (int64, error) {
	r.mu.Lock()
	n := int64(len(r.mem))
	r.mem = map[string]*Entry{}
	pool := r.pool
	r.mu.Unlock()
	if pool == nil {
		return n, nil
	}
	tag, err := pool.Exec(ctx, `DELETE FROM crash_reports`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// --- harde crashes ---

const fatalFile = "fatal.log"

var fatalHead = regexp.MustCompile(`(?m)^(panic: .*|fatal error: .*|panic in the server: .*)$`)

// CaptureFatal laat de Go-runtime een harde crash ook naar dir/fatal.log
// schrijven, en zet een crash van de vorige keer in de lijst. dir leeg:
// $CF_CRASH_DIR of een map onder de tijdelijke map (die blijft bestaan
// als docker de container herstart).
func (r *Recorder) CaptureFatal(dir string) error {
	if dir == "" {
		dir = CrashDir()
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, fatalFile)
	if b, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(b))) > 0 {
		r.recordFatal(string(b), path)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := debug.SetCrashOutput(f, debug.CrashOptions{}); err != nil {
		_ = f.Close()
		return err
	}
	// SetCrashOutput dupliceert de descriptor; deze mag dicht.
	_ = f.Close()
	r.mu.Lock()
	r.fatalOn, r.crashDir = true, dir
	r.mu.Unlock()
	return nil
}

func (r *Recorder) recordFatal(text, path string) {
	msg := "harde crash van de server"
	if m := fatalHead.FindString(text); m != "" {
		msg = m
	}
	at := r.Now()
	if fi, err := os.Stat(path); err == nil {
		at = fi.ModTime()
	}
	r.Record(Entry{Level: LevelFatal, Source: "runtime", Message: msg, Stack: text, FirstSeen: at, LastSeen: at,
		Detail: "vorige start; gevonden in " + path})
}

// CrashDir is de map voor fatal.log.
func CrashDir() string {
	if d := os.Getenv("CF_CRASH_DIR"); d != "" {
		return d
	}
	return filepath.Join(os.TempDir(), "clusterforge-crash")
}

// WriteFatal schrijft een panic die de server deed stoppen naar
// fatal.log, voor de volgende start (serveSafe).
func WriteFatal(p any, stack []byte) {
	dir := CrashDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, fatalFile), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintf(f, "panic in the server: %v\n\n%s\n", p, stack)
}

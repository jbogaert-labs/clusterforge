// Package about is de plugin over-updates (Jonas 13/12): de pagina
// Instellingen → Over & updates. Ze toont de versie (versie, commit,
// builddatum), kijkt bij GitHub Releases (of Gitea/Forgejo) of er een
// nieuwere release is en toont de release-notes, met een link naar de
// documentatie en een bescheiden koffielink.
//
// Bijwerken gebruikt de bestaande zelfupdate (fase 45, internal/selfhost):
// op één server doet de agent op de host een back-up van de database en
// .env/compose, haalt het nieuwe image, wacht op de healthcheck en zet
// alles terug als dat mislukt. Draait ClusterForge als ClusterForge-cluster
// (template clusterforge), dan beheert ClusterForge zichzelf: de pagina
// zegt dat ("Beheerd door ClusterForge") en het bijwerken rolt node per node.
//
// Niets is hardcoded: zonder release-URL kijkt ClusterForge nergens naar
// buiten. Er is geen telemetrie; de check is een gewone GET op de
// releases-API zonder gegevens over deze installatie.
package about

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Plugin is de sleutel in de catalogus.
const Plugin = "over-updates"

// Build is wat de binary over zichzelf weet.
type Build struct {
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"build_date"`
	Image     string `json:"image"`
}

// Settings zijn de instelbare URL's.
type Settings struct {
	ReleaseURL  string     `json:"release_url"`
	ImageRepo   string     `json:"image_repo"`
	DocsURL     string     `json:"docs_url"`
	CoffeeURL   string     `json:"coffee_url"`
	Prereleases bool       `json:"prereleases"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
	notified    string
}

// Release is één release.
type Release struct {
	Tag        string    `json:"tag"`
	Name       string    `json:"name"`
	Notes      string    `json:"notes"`
	URL        string    `json:"url"`
	Published  time.Time `json:"published_at"`
	Prerelease bool      `json:"prerelease"`
	// Branch: de branch of commit waarop de release getagd is (target_commitish).
	Branch string `json:"branch"`
	// Newer: nieuwer dan deze installatie.
	Newer bool `json:"newer"`
}

// Self is wat over-updates van de zelfupdate nodig heeft.
type Self interface {
	Mode() string
	Repo() string
	CurrentImage() string
	// HostReady zegt of er een agent op de host van ClusterForge is (één
	// server), of in clustermodus of het cluster nodes heeft.
	HostReady(ctx context.Context) (bool, error)
}

// Status is alles voor de pagina.
type Status struct {
	Build    Build     `json:"build"`
	Settings Settings  `json:"settings"`
	Mode     string    `json:"mode"`
	Managed  bool      `json:"managed"`
	Releases []Release `json:"releases"`
	Latest   *Release  `json:"latest,omitempty"`
	// Update: er is een nieuwere release.
	Update    bool       `json:"update"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	CheckErr  string     `json:"check_error,omitempty"`
	// CanUpdate: de knop kan; anders zegt Blocked waarom niet.
	CanUpdate bool   `json:"can_update"`
	Blocked   string `json:"blocked,omitempty"`
	// Image waarnaar Bijwerken gaat (repo:tag van de nieuwste release).
	TargetImage string `json:"target_image,omitempty"`
}

// Service houdt de instellingen en de laatste check bij.
type Service struct {
	pool  *pgxpool.Pool
	ev    *events.Writer
	log   *slog.Logger
	Build Build
	Self  Self
	HTTP  *http.Client
	Now   func() time.Time
	// Every: hoe vaak de lus kijkt (standaard 6 uur).
	Every time.Duration

	mu       sync.Mutex
	releases []Release
	checked  *time.Time
	checkErr string
	source   string
}

// NewService maakt de dienst.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, b Build) *Service {
	return &Service{pool: pool, ev: ev, log: log, Build: b, HTTP: &http.Client{Timeout: 20 * time.Second}, Now: time.Now, Every: 6 * time.Hour}
}

// defaults: zonder rij in de tabel de omgeving (CF_RELEASES_URL, ...).
func defaults() Settings {
	return Settings{
		ReleaseURL: os.Getenv("CF_RELEASES_URL"), ImageRepo: os.Getenv("CF_RELEASES_IMAGE"),
		DocsURL: os.Getenv("CF_DOCS_URL"), CoffeeURL: os.Getenv("CF_COFFEE_URL"),
	}
}

// Settings leest de instellingen.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	st := defaults()
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT release_url, image_repo, docs_url, coffee_url, prereleases, notified_tag, updated_at
		FROM about_settings WHERE id`).Scan(&st.ReleaseURL, &st.ImageRepo, &st.DocsURL, &st.CoffeeURL, &st.Prereleases, &st.notified, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	st.UpdatedAt = &at
	return st, nil
}

// ValidationError: een instelling klopt niet.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

var repoRe = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-][a-z0-9]+)*)+$`)

func httpURL(field, v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return &ValidationError{field + ": geef een volledige http(s)-URL"}
	}
	return nil
}

// Save bewaart de instellingen.
func (s *Service) Save(ctx context.Context, actor events.Actor, by *uuid.UUID, in Settings) (Settings, error) {
	in.ReleaseURL = strings.TrimRight(strings.TrimSpace(in.ReleaseURL), "/")
	in.ImageRepo = strings.TrimSpace(in.ImageRepo)
	in.DocsURL, in.CoffeeURL = strings.TrimSpace(in.DocsURL), strings.TrimSpace(in.CoffeeURL)
	if in.ReleaseURL != "" {
		if _, err := APIURL(in.ReleaseURL); err != nil {
			return in, &ValidationError{err.Error()}
		}
	}
	if in.ImageRepo != "" && !repoRe.MatchString(in.ImageRepo) {
		return in, &ValidationError{"image: geef het image zonder tag, zoals ghcr.io/org/clusterforge-server"}
	}
	for _, f := range []struct{ n, v string }{{"documentatie", in.DocsURL}, {"koffielink", in.CoffeeURL}} {
		if err := httpURL(f.n, f.v); err != nil {
			return in, err
		}
	}
	_, err := s.pool.Exec(ctx, `INSERT INTO about_settings (id, release_url, image_repo, docs_url, coffee_url, prereleases, updated_by, updated_at)
		VALUES (true, $1, $2, $3, $4, $5, $6, now())
		ON CONFLICT (id) DO UPDATE SET release_url = $1, image_repo = $2, docs_url = $3, coffee_url = $4, prereleases = $5,
			updated_by = $6, updated_at = now()`,
		in.ReleaseURL, in.ImageRepo, in.DocsURL, in.CoffeeURL, in.Prereleases, by)
	if err != nil {
		return in, err
	}
	s.mu.Lock()
	s.releases, s.checked, s.checkErr, s.source = nil, nil, "", ""
	s.mu.Unlock()
	s.event(ctx, actor, "about.settings_changed", map[string]any{"release_url": in.ReleaseURL, "image_repo": in.ImageRepo,
		"docs_url": in.DocsURL, "coffee_url": in.CoffeeURL, "prereleases": in.Prereleases})
	return s.Settings(ctx)
}

var (
	ghURLRe  = regexp.MustCompile(`^https?://(?:www\.)?github\.com/([A-Za-z0-9-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?(?:/releases)?$`)
	ghPairRe = regexp.MustCompile(`^([A-Za-z0-9-]+)/([A-Za-z0-9_.-]+)$`)
)

// APIURL maakt van wat de beheerder invult de URL van de releases-API:
// https://github.com/org/repo en org/repo worden de GitHub-API; een
// andere http(s)-URL die op /releases eindigt (Gitea, Forgejo, GitHub
// Enterprise) blijft zoals hij is.
func APIURL(in string) (string, error) {
	in = strings.TrimRight(strings.TrimSpace(in), "/")
	if m := ghURLRe.FindStringSubmatch(in); m != nil {
		return "https://api.github.com/repos/" + m[1] + "/" + m[2] + "/releases", nil
	}
	if m := ghPairRe.FindStringSubmatch(in); m != nil {
		return "https://api.github.com/repos/" + m[1] + "/" + m[2] + "/releases", nil
	}
	u, err := url.Parse(in)
	if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && strings.HasSuffix(u.Path, "/releases") {
		return in, nil
	}
	return "", errors.New("release-URL: geef https://github.com/<org>/<repo>, <org>/<repo> of de volledige API-URL die op /releases eindigt")
}

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Target      string    `json:"target_commitish"`
}

// Check haalt de releases op (de knop Nu kijken en de lus).
func (s *Service) Check(ctx context.Context) error {
	st, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	if st.ReleaseURL == "" {
		s.mu.Lock()
		s.releases, s.checked, s.checkErr, s.source = nil, nil, "", ""
		s.mu.Unlock()
		return nil
	}
	api, err := APIURL(st.ReleaseURL)
	if err != nil {
		return err
	}
	rels, err := s.fetch(ctx, api)
	now := s.Now()
	s.mu.Lock()
	s.checked = &now
	s.source = st.ReleaseURL
	if err != nil {
		s.checkErr = err.Error()
	} else {
		s.releases, s.checkErr = rels, ""
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	s.notify(ctx, st)
	return nil
}

func (s *Service) fetch(ctx context.Context, api string) ([]Release, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"?per_page=30", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	// Een vaste, algemene naam: niets over deze installatie.
	req.Header.Set("User-Agent", "ClusterForge-release-check")
	res, err := s.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("releases niet bereikbaar: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return nil, fmt.Errorf("releases: HTTP %d %s", res.StatusCode, strings.TrimSpace(string(b)))
	}
	var raw []ghRelease
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&raw); err != nil {
		return nil, fmt.Errorf("releases lezen: %w", err)
	}
	out := make([]Release, 0, len(raw))
	for _, r := range raw {
		if r.Draft || r.TagName == "" {
			continue
		}
		out = append(out, Release{Tag: r.TagName, Name: r.Name, Notes: r.Body, URL: r.HTMLURL, Published: r.PublishedAt, Prerelease: r.Prerelease, Branch: r.Target})
	}
	slices.SortStableFunc(out, func(a, b Release) int { return b.Published.Compare(a.Published) })
	return out, nil
}

// Status is alles voor de pagina.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st, err := s.Settings(ctx)
	out := Status{Build: s.Build, Settings: st, Releases: []Release{}}
	if err != nil {
		return out, err
	}
	if s.Self != nil {
		out.Mode = s.Self.Mode()
		out.Managed = out.Mode == "cluster"
		if out.Build.Image == "" {
			out.Build.Image = s.Self.CurrentImage()
		}
	}
	s.mu.Lock()
	rels := slices.Clone(s.releases)
	out.CheckedAt, out.CheckErr = s.checked, s.checkErr
	stale := s.source != st.ReleaseURL
	s.mu.Unlock()
	if stale {
		rels, out.CheckedAt, out.CheckErr = nil, nil, ""
	}
	for _, r := range rels {
		if r.Prerelease && !st.Prereleases {
			continue
		}
		r.Newer = Newer(r, s.Build)
		out.Releases = append(out.Releases, r)
	}
	if len(out.Releases) > 0 {
		l := out.Releases[0]
		// De nieuwste naar semver als alles semver is.
		for _, r := range out.Releases[1:] {
			if a, ok := parseSemver(r.Tag); ok {
				if b, ok := parseSemver(l.Tag); ok && compareSemver(a, b) > 0 {
					l = r
				}
			}
		}
		out.Latest = &l
		out.Update = l.Newer
		out.TargetImage = s.image(st, l.Tag)
	}
	out.CanUpdate, out.Blocked = s.canUpdate(ctx, out)
	return out, nil
}

func (s *Service) image(st Settings, tag string) string {
	repo := st.ImageRepo
	if repo == "" && s.Self != nil {
		repo = s.Self.Repo()
	}
	if repo == "" {
		return ""
	}
	return repo + ":" + tag
}

// Codes in Blocked; de webinterface vertaalt ze.
const (
	BlockedLatest      = "latest"
	BlockedUnavailable = "unavailable"
	BlockedNoImage     = "no_image"
	BlockedManaged     = "managed"
	BlockedNoHost      = "no_host"
	BlockedError       = "error"
)

func (s *Service) canUpdate(ctx context.Context, out Status) (bool, string) {
	switch {
	case out.Latest == nil:
		return false, ""
	case !out.Update:
		return false, BlockedLatest
	case out.Managed:
		// Beheerd door ClusterForge: niet via hier; de pagina toont de
		// stappen in ClusterForge (Jonas 13/12).
		return false, BlockedManaged
	case s.Self == nil:
		return false, BlockedUnavailable
	case out.TargetImage == "":
		return false, BlockedNoImage
	}
	ok, err := s.Self.HostReady(ctx)
	if err != nil {
		s.log.Warn("over-updates: checking the host failed", "err", err)
		return false, BlockedError
	}
	if !ok {
		return false, BlockedNoHost
	}
	return true, ""
}

// UpdateImage geeft het image voor tag, alleen als tag een bekende release is.
func (s *Service) UpdateImage(ctx context.Context, tag string) (string, error) {
	out, err := s.Status(ctx)
	if err != nil {
		return "", err
	}
	if out.Managed {
		return "", &ValidationError{"beheerd door ClusterForge: niet via hier bijwerken, maar via Instellingen → ClusterForge zelf"}
	}
	if !slices.ContainsFunc(out.Releases, func(r Release) bool { return r.Tag == tag }) {
		return "", &ValidationError{"onbekende release " + tag + "; kijk eerst opnieuw naar releases"}
	}
	img := s.image(out.Settings, tag)
	if img == "" {
		return "", &ValidationError{"het image van de release is onbekend; vul het image in bij de instellingen"}
	}
	return img, nil
}

// notify schrijft één keer per nieuwe release een melding in het logboek.
func (s *Service) notify(ctx context.Context, st Settings) {
	out, err := s.Status(ctx)
	if err != nil || out.Latest == nil || !out.Update || out.Latest.Tag == st.notified {
		return
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO about_settings (id, release_url, image_repo, docs_url, coffee_url, prereleases, notified_tag)
		VALUES (true, $1, $2, $3, $4, $5, $6) ON CONFLICT (id) DO UPDATE SET notified_tag = $6`,
		st.ReleaseURL, st.ImageRepo, st.DocsURL, st.CoffeeURL, st.Prereleases, out.Latest.Tag); err != nil {
		s.log.Warn("over-updates: saving the notification failed", "err", err)
		return
	}
	s.event(ctx, events.System(), "about.release_available", map[string]any{"tag": out.Latest.Tag, "url": out.Latest.URL, "from_version": s.Build.Version})
}

// Loop kijkt bij de start en daarna elke Every.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTimer(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if err := s.Check(ctx); err != nil && ctx.Err() == nil {
			s.log.Info("over-updates: releases not fetched", "err", err)
		}
		t.Reset(s.Every)
	}
}

func (s *Service) event(ctx context.Context, actor events.Actor, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(context.WithoutCancel(ctx), nil, events.Event{
		Actor: actor, SubjectType: "server", SubjectID: "clusterforge", Action: action, Payload: payload,
	}); err != nil {
		s.log.Warn("writing the audit log failed", "err", err)
	}
}

// --- versies ---------------------------------------------------------------

type semver struct {
	n   [3]int
	pre string
}

var semverRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

func parseSemver(s string) (semver, bool) {
	m := semverRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return semver{}, false
	}
	var v semver
	for i := range 3 {
		v.n[i], _ = strconv.Atoi(m[i+1])
	}
	v.pre = m[4]
	return v, true
}

func compareSemver(a, b semver) int {
	for i := range 3 {
		if a.n[i] != b.n[i] {
			if a.n[i] < b.n[i] {
				return -1
			}
			return 1
		}
	}
	switch {
	case a.pre == b.pre:
		return 0
	case a.pre == "":
		return 1
	case b.pre == "":
		return -1
	}
	return comparePre(a.pre, b.pre)
}

func comparePre(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(as) && i < len(bs); i++ {
		x, ex := strconv.Atoi(as[i])
		y, ey := strconv.Atoi(bs[i])
		switch {
		case ex == nil && ey == nil:
			if x != y {
				if x < y {
					return -1
				}
				return 1
			}
		case ex == nil:
			return -1
		case ey == nil:
			return 1
		default:
			if c := strings.Compare(as[i], bs[i]); c != 0 {
				return c
			}
		}
	}
	switch {
	case len(as) < len(bs):
		return -1
	case len(as) > len(bs):
		return 1
	}
	return 0
}

// Newer zegt of release r nieuwer is dan deze build: met semver op beide
// het versienummer; anders (een build van een commit) de publicatiedatum
// tegenover de builddatum. Zonder beide: niet nieuwer (onbekend).
func Newer(r Release, b Build) bool {
	if r.Tag == b.Version || (b.Commit != "" && r.Tag == b.Commit) {
		return false
	}
	if rv, ok := parseSemver(r.Tag); ok {
		if bv, ok := parseSemver(b.Version); ok {
			return compareSemver(rv, bv) > 0
		}
	}
	if t, err := time.Parse(time.RFC3339, b.BuildDate); err == nil && !r.Published.IsZero() {
		return r.Published.After(t)
	}
	return false
}

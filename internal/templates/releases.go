package templates

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ReleaseFinder zoekt de nieuwste release van een GitHub-repo.
type ReleaseFinder interface {
	// LatestRelease geeft de tag van de nieuwste gewone release (geen
	// draft of prerelease) van repo (eigenaar/naam), zoals v0.9.3.
	LatestRelease(ctx context.Context, repo string) (string, error)
}

// Releases zet latest om in de nieuwste release (Param.Release). De server
// zet hier GitHubReleases; zonder (nil, zoals in tests) blijft latest staan.
var Releases ReleaseFinder

// CommitFinder resolves a release tag to the commit it points to now.
type CommitFinder interface {
	// TagCommit gives the full commit SHA that tag of repo (owner/name)
	// points to; an annotated tag is peeled to its commit.
	TagCommit(ctx context.Context, repo, tag string) (string, error)
}

// Commits resolves release tags for the moved-tag check (security review
// CF-31). The server sets GitHubReleases; nil (tests) skips the check.
var Commits CommitFinder

// IsReleaseTag says whether s is a plain version tag such as v1.2.3: only
// those are expected never to move.
func IsReleaseTag(s string) bool { return releaseTagRe.MatchString(s) }

// releaseTagRe is een gewone versietag, zoals v0.9.3 of 1.6.0: niets dat
// in een script of als git-ref iets anders kan betekenen.
var releaseTagRe = regexp.MustCompile(`^v?[0-9]+\.[0-9]+\.[0-9]+([-+.][0-9A-Za-z.-]+)?$`)

// releaseTimeout begrenst één opzoeking: een uitrol wacht erop.
const releaseTimeout = 15 * time.Second

// latest zet de waarde latest van een parameter met Release om in de
// nieuwste release; elke andere waarde blijft zoals ze is.
func (p *Param) latest(v any) (any, error) {
	s, ok := v.(string)
	if !ok || p.Release == "" || strings.TrimSpace(s) != LatestRelease || Releases == nil {
		return v, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	tag, err := Releases.LatestRelease(ctx, p.Release)
	if err != nil {
		return nil, fmt.Errorf("de nieuwste release van github.com/%s ophalen lukte niet (%v); vul een versie in", p.Release, err)
	}
	if p.ReleaseStripV {
		tag = strings.TrimPrefix(tag, "v")
	}
	return tag, nil
}

// GitHubReleases zoekt releases met de API van GitHub, zonder token (60
// aanvragen per uur per IP). Een antwoord blijft CacheFor bewaard, zodat
// een plan en de uitrol erna dezelfde versie zien.
type GitHubReleases struct {
	// APIURL is standaard https://api.github.com; tests zetten een andere.
	APIURL   string
	Client   *http.Client
	CacheFor time.Duration

	mu    sync.Mutex
	cache map[string]cachedRelease
}

var shaRe = regexp.MustCompile(`^[0-9a-f]{40}$`)

// TagCommit asks /repos/<repo>/commits/<tag> for the SHA of the commit. It
// is not cached: a moved tag must be seen at the next apply.
func (g *GitHubReleases) TagCommit(ctx context.Context, repo, tag string) (string, error) {
	if !releaseRepoRe.MatchString(repo) || !releaseTagRe.MatchString(tag) {
		return "", fmt.Errorf("invalid repo %q or tag %q", repo, tag)
	}
	api := cmp.Or(strings.TrimRight(g.APIURL, "/"), "https://api.github.com")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/repos/"+repo+"/commits/"+url.PathEscape(tag), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github.sha")
	req.Header.Set("User-Agent", "ClusterForge")
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: releaseTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub answered %s", resp.Status)
	}
	sha := strings.TrimSpace(string(body))
	if !shaRe.MatchString(sha) {
		return "", errors.New("unexpected answer from GitHub")
	}
	return sha, nil
}

type cachedRelease struct {
	tag string
	at  time.Time
}

// NewGitHubReleases geeft een GitHubReleases met de standaardwaarden.
func NewGitHubReleases() *GitHubReleases {
	return &GitHubReleases{APIURL: "https://api.github.com", Client: &http.Client{Timeout: releaseTimeout}, CacheFor: 5 * time.Minute}
}

// LatestRelease vraagt /repos/<repo>/releases/latest op.
func (g *GitHubReleases) LatestRelease(ctx context.Context, repo string) (string, error) {
	if !releaseRepoRe.MatchString(repo) {
		return "", fmt.Errorf("ongeldige repo %q", repo)
	}
	key := strings.ToLower(repo)
	g.mu.Lock()
	if c, ok := g.cache[key]; ok && time.Since(c.at) < g.CacheFor {
		g.mu.Unlock()
		return c.tag, nil
	}
	g.mu.Unlock()

	api := strings.TrimRight(g.APIURL, "/")
	if api == "" {
		api = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "ClusterForge")
	client := g.Client
	if client == nil {
		client = &http.Client{Timeout: releaseTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return "", errors.New("de repo heeft geen release")
	case resp.StatusCode != http.StatusOK:
		return "", fmt.Errorf("GitHub antwoordde %s", resp.Status)
	}
	var r struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return "", fmt.Errorf("antwoord van GitHub: %w", err)
	}
	if r.TagName == "" || r.Draft || r.Prerelease || !releaseTagRe.MatchString(r.TagName) {
		return "", fmt.Errorf("onverwachte release %q", r.TagName)
	}
	g.mu.Lock()
	if g.cache == nil {
		g.cache = map[string]cachedRelease{}
	}
	g.cache[key] = cachedRelease{tag: r.TagName, at: time.Now()}
	g.mu.Unlock()
	return r.TagName, nil
}

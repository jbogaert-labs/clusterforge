package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Items for the applications ClusterForge deploys: the health answer of a
// service on this node, the state keepalived is in, the age of the newest
// backup file, and the round trip through the storage of a media cluster.

func init() {
	nativeItems["cf.http.local"] = itemHTTPLocal
	nativeItems["cf.file.age"] = itemFileAge
	nativeItems["cf.keepalived.state"] = itemKeepalivedState
	nativeItems["cf.seaweed.roundtrip"] = itemSeaweedRoundTrip
}

// itemNotApplicable is why an item has no meaning on this node. The server
// does not count it as an error.
type itemNotApplicable string

func (e itemNotApplicable) Error() string { return string(e) }

// itemHTTPLocal gives the HTTP status of a page on this node:
// cf.http.local[8000,/health/ready]. Only loopback, redirects are not
// followed; 0 when nothing answers.
func itemHTTPLocal(ctx context.Context, _ *itemReader, p []string) (string, error) {
	port, err := strconv.Atoi(param(p, 0))
	if err != nil || port < 1 || port > 65535 {
		return "", errors.New("ongeldige poort")
	}
	page := param(p, 1)
	if page == "" {
		page = "/"
	}
	u, err := url.Parse("http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) + page)
	if err != nil || !strings.HasPrefix(page, "/") {
		return "", errors.New("ongeldig pad: begin met /")
	}
	c, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	cl := &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := cl.Do(req)
	if err != nil {
		return "0", nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	_ = res.Body.Close()
	return strconv.Itoa(res.StatusCode), nil
}

// itemFileAge gives the age in seconds of the newest file with content that
// matches a pattern: cf.file.age[/var/backups/app/*.dump]; -1 when there is
// none.
func itemFileAge(_ context.Context, r *itemReader, p []string) (string, error) {
	pattern, err := r.filePath(p)
	if err != nil {
		return "", err
	}
	files, err := filepath.Glob(pattern)
	if err != nil {
		return "", errors.New("ongeldig patroon")
	}
	var newest time.Time
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 && fi.ModTime().After(newest) {
			newest = fi.ModTime()
		}
	}
	if newest.IsZero() {
		return "-1", nil
	}
	return strconv.FormatInt(int64(max(r.now().Sub(newest), 0).Seconds()), 10), nil
}

// keepalivedEnter is how keepalived logs a change of state, in version 1
// ("VRRP_Instance(VI_1) Entering FAULT STATE") and 2 ("(VI_1) Entering
// FAULT STATE").
var (
	keepalivedEnter  = regexp.MustCompile(`(?i)\(([^)]+)\) entering (master|backup|fault|stop) state`)
	keepalivedInstRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

// itemKeepalivedState gives the state a VRRP instance is in: MASTER, BACKUP
// or FAULT, from what keepalived logged last; the configuration only holds
// the state it starts in.
func itemKeepalivedState(ctx context.Context, r *itemReader, p []string) (string, error) {
	name := param(p, 0)
	if !keepalivedInstRe.MatchString(name) {
		return "", errors.New("geef een VRRP-instantie: cf.keepalived.state[VI_1]")
	}
	// A lower-case pattern matches both ways of writing.
	out, err := r.exec(ctx, "journalctl", "-u", "keepalived", "-o", "cat", "--no-pager", "-n", "200", "-g", `entering (master|backup|fault|stop) state`)
	state := ""
	for line := range strings.Lines(string(out)) {
		if m := keepalivedEnter.FindStringSubmatch(line); m != nil && m[1] == name {
			state = strings.ToUpper(m[2])
		}
	}
	if state != "" {
		return state, nil
	}
	var stderr string
	if err != nil {
		stderr = strings.TrimSpace(string(out))
	}
	if stderr != "" && !strings.Contains(stderr, "No entries") {
		return "", fmt.Errorf("journalctl: %s", stderr)
	}
	return "", itemNotApplicable("het journaal kent geen toestand van deze VRRP-instantie")
}

// --- round trip through SeaweedFS -------------------------------------------------

const (
	// seaweedScript comes with the media platform template. "rondgang"
	// writes a small file to every volume server of the cluster, reads it
	// back and removes it; it ends with 0 when all of that works and gives
	// the reason per node on stderr otherwise.
	seaweedScript = "/usr/local/lib/clusterforge/platform-seaweed.sh"
	// It keeps trying for roundTripWait seconds: a node that just restarted
	// is no fault. Its own limit per request comes on top.
	roundTripWait = "CF_WACHT=20"
	// roundTripEvery is how often it runs, roundTripMax how long it may
	// take, and roundTripStale how old an outcome may be.
	roundTripEvery = 4 * time.Minute
	roundTripMax   = 150 * time.Second
	roundTripStale = 10 * time.Minute
)

// roundTrip runs the script in the background: with a node that does not
// answer it takes longer than a request for items may.
type roundTrip struct {
	mu      sync.Mutex
	running bool
	started time.Time
	at      time.Time
	value   string
}

func (t *roundTrip) read(now time.Time, run func() string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.running && now.Sub(t.started) >= roundTripEvery {
		t.running, t.started = true, now
		go func() {
			v := run()
			t.mu.Lock()
			t.running, t.value, t.at = false, v, now
			t.mu.Unlock()
		}()
	}
	if t.running && now.Sub(t.started) > roundTripMax+time.Minute {
		return "de controle loopt vast", nil
	}
	if t.at.IsZero() || now.Sub(t.at) > roundTripStale {
		return "", itemNotApplicable("de eerste controle loopt nog")
	}
	return t.value, nil
}

// itemSeaweedRoundTrip gives "ok", or why this node cannot write a file to
// the storage of its media cluster and read it back.
func itemSeaweedRoundTrip(_ context.Context, r *itemReader, _ []string) (string, error) {
	script := r.path(seaweedScript)
	if fi, err := os.Stat(script); err != nil || !fi.Mode().IsRegular() {
		return "", itemNotApplicable("geen SeaweedFS van een mediacluster op deze node")
	}
	if r.seaweed == nil {
		return "", errItemUnsupported
	}
	return r.seaweed.read(r.now(), func() string {
		ctx, cancel := context.WithTimeout(context.Background(), roundTripMax)
		defer cancel()
		out, err := r.execLong(ctx, "env", roundTripWait, script, "rondgang")
		if err == nil {
			return "ok"
		}
		if ctx.Err() != nil {
			return "geen antwoord binnen " + strconv.Itoa(int(roundTripMax.Seconds())) + " s"
		}
		msg := roundTripFaults(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return appClip(msg, 1000)
	})
}

// roundTripFaults keeps the lines about what failed; the script also names
// the nodes that work.
func roundTripFaults(out string) string {
	var bad []string
	for _, l := range strings.Split(out, "\n") {
		if f, ok := strings.CutPrefix(strings.TrimSpace(l), "FOUT: "); ok {
			bad = append(bad, f)
		}
	}
	if len(bad) == 0 {
		return strings.TrimSpace(out)
	}
	return strings.Join(bad, "; ")
}

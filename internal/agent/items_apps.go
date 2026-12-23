package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Items for the applications ClusterForge deploys: the health answer of a
// service on this node and on the VIP of its cluster, the state keepalived
// is in, the age of the newest backup file, and the round trip through the
// storage of a media cluster.

func init() {
	nativeItems["cf.http.local"] = itemHTTPLocal
	nativeItems["cf.http.local.time"] = itemHTTPLocalTime
	nativeItems["cf.http.local.body"] = itemHTTPLocalBody
	nativeItems["cf.http.vip"] = itemHTTPVIP
	nativeItems["cf.file.age"] = itemFileAge
	nativeItems["cf.keepalived.state"] = itemKeepalivedState
	nativeItems["cf.seaweed.roundtrip"] = itemSeaweedRoundTrip
}

// itemNotApplicable is why an item has no meaning on this node. The server
// does not count it as an error.
type itemNotApplicable string

func (e itemNotApplicable) Error() string { return string(e) }

// httpLocalLimit is how long a page on this node may take to answer, and
// httpVIPLimit a page on a VIP: a VIP that is on no node answers nothing,
// and every node of the cluster waits for that.
const (
	httpLocalLimit = 8 * time.Second
	httpVIPLimit   = 5 * time.Second
)

// localAnswer is what a page on this node answered.
type localAnswer struct {
	// code is the HTTP status, and 0 when nothing answers.
	code int
	// body is the start of the body, at most itemOutputMax+1 bytes: one
	// byte more than fits says that the body is too large.
	body []byte
	// whole says that the body was read to its end, or to that limit.
	whole bool
	took  time.Duration
}

// httpLocal asks a page on this node: port and path are the first two
// parameters of the cf.http.local keys. Only loopback, and redirects are
// not followed. The error is for a key that cannot be asked at all.
func httpLocal(ctx context.Context, p []string) (localAnswer, error) {
	return httpAsk(ctx, "127.0.0.1", p, httpLocalLimit, false)
}

// httpAsk asks a page on an address the caller chose: p holds the port
// and the path. Redirects are not followed, so the answer is that of this
// address and of no other. asUser leaves port 80 out of the address, as a
// browser does: a server that looks at the Host header then sees the
// same name its users send.
func httpAsk(ctx context.Context, host string, p []string, limit time.Duration, asUser bool) (localAnswer, error) {
	var a localAnswer
	port, err := strconv.Atoi(param(p, 0))
	if err != nil || port < 1 || port > 65535 {
		return a, errors.New("ongeldige poort")
	}
	page := param(p, 1)
	if page == "" {
		page = "/"
	}
	u, err := url.Parse("http://" + httpAuthority(host, port, asUser) + page)
	if err != nil || !strings.HasPrefix(page, "/") {
		return a, errors.New("ongeldig pad: begin met /")
	}
	c, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodGet, u.String(), nil)
	if err != nil {
		return a, err
	}
	cl := &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	start := time.Now()
	res, err := cl.Do(req)
	if err != nil {
		return a, nil
	}
	a.code = res.StatusCode
	a.body, err = io.ReadAll(io.LimitReader(res.Body, itemOutputMax+1))
	_ = res.Body.Close()
	a.whole, a.took = err == nil, time.Since(start)
	return a, nil
}

// noLocalAnswer is the error of the keys that need a whole answer to say
// anything.
func noLocalAnswer(p []string) error {
	return errors.New("geen antwoord op poort " + param(p, 0))
}

// httpAuthority gives the address part of the URL to ask. asUser leaves
// port 80 out, as a browser does, so the Host header is the one the users
// of the address send.
func httpAuthority(host string, port int, asUser bool) string {
	if !asUser || port != 80 {
		return net.JoinHostPort(host, strconv.Itoa(port))
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

// itemHTTPLocal gives the HTTP status of a page on this node:
// cf.http.local[8000,/health/ready]. Only loopback, redirects are not
// followed; 0 when nothing answers.
func itemHTTPLocal(ctx context.Context, _ *itemReader, p []string) (string, error) {
	a, err := httpLocal(ctx, p)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(a.code), nil
}

// itemHTTPLocalTime gives how long a page on this node took to answer, in
// milliseconds: cf.http.local.time[8000,/health/ready]. Whatever the
// status; no value when nothing answers.
func itemHTTPLocalTime(ctx context.Context, _ *itemReader, p []string) (string, error) {
	a, err := httpLocal(ctx, p)
	if err != nil {
		return "", err
	}
	if a.code == 0 || !a.whole {
		return "", noLocalAnswer(p)
	}
	return strconv.FormatInt(a.took.Milliseconds(), 10), nil
}

// itemHTTPLocalBody gives the body of a page on this node, for a status
// page in JSON that the server takes values from:
// cf.http.local.body[11434,/api/tags]. Only an answer with a status in the
// 200s counts, and a body that does not fit in a value is an error rather
// than half a document.
//
// A health page says what is wrong in the body of its 503. With any as
// the third parameter the body counts whatever the status, and a page
// that does not answer gives an empty value instead of an error: a
// service that is stopped on purpose, as on a standby node, is not an
// item that fails.
func itemHTTPLocalBody(ctx context.Context, _ *itemReader, p []string) (string, error) {
	anyStatus := false
	switch param(p, 2) {
	case "":
	case "any":
		anyStatus = true
	default:
		return "", errors.New("de derde parameter is any of leeg")
	}
	a, err := httpLocal(ctx, p)
	if err != nil {
		return "", err
	}
	if a.code == 0 || !a.whole {
		if anyStatus {
			return "", nil
		}
		return "", noLocalAnswer(p)
	}
	if !anyStatus && (a.code < 200 || a.code > 299) {
		return "", errors.New("antwoord " + strconv.Itoa(a.code) + " op poort " + param(p, 0))
	}
	if len(a.body) > itemOutputMax {
		return "", errors.New("het antwoord is groter dan " + strconv.Itoa(itemOutputMax>>10) + " KiB")
	}
	return strings.TrimRight(string(a.body), "\r\n"), nil
}

// itemHTTPVIP gives the HTTP status of a page asked on a VIP of the
// cluster of this node: cf.http.vip[192.0.2.10,80,/health/ready]. Every
// node of the cluster asks. The one that carries the VIP reaches its own
// service on that address, the others reach it over the network, as the
// users of the application do. Redirects are not followed; 0 when nothing
// answers.
//
// The address has to be a VIP in the keepalived configuration of this
// node, so that the agent asks no address but one of its own cluster. On
// a node that cannot carry the VIP the item does not apply.
func itemHTTPVIP(ctx context.Context, r *itemReader, p []string) (string, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(param(p, 0)))
	if err != nil {
		return "", errors.New("geef het adres van de VIP: cf.http.vip[192.0.2.10,80,/]")
	}
	addr = addr.Unmap()
	if !slices.Contains(r.configuredVIPs(), addr) {
		return "", itemNotApplicable("deze VIP staat niet in de configuratie van keepalived op deze node")
	}
	a, err := httpAsk(ctx, addr.String(), p[1:], httpVIPLimit, true)
	if err != nil {
		return "", err
	}
	return strconv.Itoa(a.code), nil
}

// configuredVIPs gives the addresses keepalived can put on this node: the
// VIPs of its configuration, with the files it includes.
func (r *itemReader) configuredVIPs() []netip.Addr {
	var out []netip.Addr
	for _, v := range parseKeepalivedVIPs((&Collector{Root: r.root}).keepalivedConf()) {
		if a, err := netip.ParseAddr(v); err == nil {
			out = append(out, a.Unmap())
		}
	}
	return out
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

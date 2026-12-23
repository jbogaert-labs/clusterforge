package agent

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// De stand van apps van templates (fase 29): een ctl-script zet die in
// protocol.AppStatusDir/<app>.json, de agent stuurt ze mee met de facts.
// Hij leest hoogstens een paar kleine bestanden, nooit symlinks, en kort
// teksten in.

var appNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

func (c *Collector) apps() []protocol.AppStatus {
	dir := c.path(protocol.AppStatusDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []protocol.AppStatus
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		if len(out) >= protocol.MaxAppStatusFiles {
			break
		}
		a, ok := readAppStatus(filepath.Join(dir, name))
		if !ok || a.App != strings.TrimSuffix(name, ".json") {
			continue
		}
		out = append(out, a)
	}
	slices.SortFunc(out, func(a, b protocol.AppStatus) int { return strings.Compare(a.App, b.App) })
	return out
}

func readAppStatus(path string) (protocol.AppStatus, bool) {
	var a protocol.AppStatus
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return a, false
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, protocol.MaxAppStatusBytes+1))
	if err != nil || len(data) > protocol.MaxAppStatusBytes {
		return a, false
	}
	if json.Unmarshal(data, &a) != nil || !appNameRe.MatchString(a.App) {
		return a, false
	}
	a.Title = appClip(a.Title, 80)
	a.Cluster = appClip(a.Cluster, 80)
	a.Version = appClip(a.Version, 64)
	a.Ref = appClip(a.Ref, 200)
	a.Role = appClip(a.Role, 32)
	if len(a.Checks) > protocol.MaxAppChecks {
		a.Checks = a.Checks[:protocol.MaxAppChecks]
	}
	for i := range a.Checks {
		ch := &a.Checks[i]
		ch.ID, ch.Label, ch.Detail = appClip(ch.ID, 64), appClip(ch.Label, 120), appClip(ch.Detail, 300)
		if ch.Severity != "red" {
			ch.Severity = "amber"
		}
	}
	if len(a.Values) > protocol.MaxAppValues {
		a.Values = a.Values[:protocol.MaxAppValues]
	}
	for i := range a.Values {
		v := &a.Values[i]
		v.ID, v.Label, v.Value = appClip(v.ID, 64), appClip(v.Label, 120), appClip(v.Value, 200)
	}
	return a, true
}

// clip kort s in tot n bytes, zonder een teken te breken.
func appClip(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// What an app reports about itself travels with the facts, and those go
// every protocol.FactsInterval. That is too slow for what the monitoring
// decides on: a check that turns bad, a check that is only there while
// something is wrong, a node that takes the app over. appsLoop looks more
// often and sends the facts at once when that changes.

const (
	// appsEvery is how often the agent looks. A status script writes once
	// a minute.
	appsEvery = 20 * time.Second
	// appsStale: a status older than this is no longer written. It is a
	// little over the age from which the monitoring warns by default (600
	// seconds), so that what is sent then is over that limit, also when
	// the clocks of the node and the server differ by some seconds.
	appsStale = 10*time.Minute + 30*time.Second
)

// appsWatch remembers what was last sent for this reason.
type appsWatch struct {
	// quiet is the least time between two sends, so that a check that
	// flaps does not collect the facts over and over.
	quiet time.Duration
	last  string
	sent  time.Time
}

// changed says whether the facts should go now. A change that comes within
// the quiet time waits: it is seen again at the next look.
func (w *appsWatch) changed(apps []protocol.AppStatus, now time.Time) bool {
	state := appsState(apps, now)
	if state == w.last || now.Sub(w.sent) < w.quiet {
		return false
	}
	w.last, w.sent = state, now
	return true
}

// appsState is what the monitoring decides on in the status of the apps:
// which apps and checks there are, whether each check is good, the version
// and the role, and whether the status is still written. The words and
// numbers of a status change every minute and are no reason to send.
func appsState(apps []protocol.AppStatus, now time.Time) string {
	type check struct {
		ID string
		OK bool
	}
	type app struct {
		App, Version, Role string
		Stale              bool
		Checks             []check
	}
	out := make([]app, 0, len(apps))
	for _, a := range apps {
		s := app{App: a.App, Version: a.Version, Role: a.Role, Stale: !a.UpdatedAt.IsZero() && now.Sub(a.UpdatedAt) > appsStale}
		for _, c := range a.Checks {
			s.Checks = append(s.Checks, check{c.ID, c.OK})
		}
		out = append(out, s)
	}
	b, _ := json.Marshal(out)
	return string(b)
}

func (a *Agent) appsLoop(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	// What is there at the start goes with the first facts.
	w := appsWatch{quiet: 3 * every, last: appsState(a.Collector.apps(), time.Now())}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if w.changed(a.Collector.apps(), time.Now()) {
				a.signal(a.factsNow)
			}
		}
	}
}

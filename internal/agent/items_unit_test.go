package agent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The time and the body of a page on this node: a value only for a whole
// answer, the body only with a status in the 200s and when it fits.
func TestItemHTTPLocalTimeAndBody(t *testing.T) {
	const tags = `{"models":[{"name":"a"},{"name":"b"}]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(tags + "\n"))
		case "/ready":
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("not yet"))
		case "/slow":
			time.Sleep(250 * time.Millisecond)
		case "/fits":
			_, _ = w.Write([]byte(strings.Repeat("x", itemOutputMax)))
		case "/large":
			_, _ = w.Write([]byte(strings.Repeat("x", itemOutputMax+1)))
		case "/half":
			// Promise more than is sent, then hang up.
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("half"))
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if h, ok := w.(http.Hijacker); ok {
				if c, _, err := h.Hijack(); err == nil {
					_ = c.Close()
				}
			}
		}
	}))
	u, _ := url.Parse(srv.URL)
	r := &itemReader{now: time.Now}
	key := func(kind, page string) string { return "cf.http.local" + kind + "[" + u.Port() + "," + page + "]" }

	if v := readItem(r, key(".body", "/api/tags")); v.Value != tags || v.Error != "" {
		t.Errorf("body: %+v", v)
	}
	if v := readItem(r, key(".body", "/")); v.Value != "" || v.Error != "" {
		t.Errorf("empty body: %+v", v)
	}
	if v := readItem(r, key(".body", "/fits")); len(v.Value) != itemOutputMax || v.Error != "" {
		t.Errorf("a body that just fits: %d bytes, %q", len(v.Value), v.Error)
	}
	for page, want := range map[string]string{"/ready": "antwoord 503", "/large": "groter dan 64 KiB", "/half": "geen antwoord"} {
		if v := readItem(r, key(".body", page)); v.Value != "" || !strings.Contains(v.Error, want) {
			t.Errorf("body of %s: %+v, want an error with %q", page, v, want)
		}
	}
	// The time counts for any status, and is that of the whole answer.
	for page, least := range map[string]int{"/api/tags": 0, "/ready": 0, "/slow": 250} {
		v := readItem(r, key(".time", page))
		ms, err := strconv.Atoi(v.Value)
		if err != nil || v.Error != "" || ms < least || ms > 5000 {
			t.Errorf("time of %s: %+v, want at least %d ms", page, v, least)
		}
	}
	if v := readItem(r, key(".time", "/half")); v.Value != "" || !strings.Contains(v.Error, "geen antwoord") {
		t.Errorf("time of half an answer: %+v", v)
	}
	// The status is there as soon as the page starts its answer.
	if v := readItem(r, key("", "/half")); v.Value != "200" {
		t.Errorf("status of half an answer: %+v", v)
	}
	for _, bad := range []string{"cf.http.local.time[]", "cf.http.local.body[80,@192.0.2.1/]", "cf.http.local.body[0,/]", "cf.http.local.time[70000,/]"} {
		if v := readItem(r, bad); v.Error == "" {
			t.Errorf("%s: %+v", bad, v)
		}
	}
	srv.Close()
	for _, kind := range []string{".time", ".body"} {
		if v := readItem(r, key(kind, "/")); v.Value != "" || !strings.Contains(v.Error, "geen antwoord op poort "+u.Port()) {
			t.Errorf("stopped server, %s: %+v", kind, v)
		}
	}
}

// The time since a unit reached a moment: counted on the monotonic clock
// from the stamp systemd keeps. A unit that never got there since systemd
// started gives the time since that start with a minus sign, a unit that
// is not on the machine is not applicable, and a timestamp that does not
// exist is an error.
func TestItemUnitAge(t *testing.T) {
	const boot = 5000 * time.Second
	answers := map[string]string{
		"aiverslag-run.service InactiveEnterTimestampMonotonic": "LoadState=loaded\nInactiveEnterTimestampMonotonic=4400000000\n",
		"new.service InactiveEnterTimestampMonotonic":           "LoadState=loaded\nInactiveEnterTimestampMonotonic=0\n",
		"gone.service InactiveEnterTimestampMonotonic":          "LoadState=not-found\nInactiveEnterTimestampMonotonic=0\n",
		"aiverslag-run.service InactiveExitTimestampMonotonic":  "LoadState=loaded\nInactiveExitTimestampMonotonic=4970500000\n",
		"aiverslag-run.timer ExecMainExitTimestampMonotonic":    "LoadState=loaded\n",
		"nginx.service ActiveEnterTimestampMonotonic":           "LoadState=loaded\nActiveEnterTimestampMonotonic=1000000\n",
		"future.service InactiveEnterTimestampMonotonic":        "LoadState=loaded\nInactiveEnterTimestampMonotonic=5000000001\n",
		"odd.service InactiveEnterTimestampMonotonic":           "LoadState=loaded\nInactiveEnterTimestampMonotonic=n/a\n",
	}
	// systemd itself started 2 seconds after the kernel.
	manager := "UserspaceTimestampMonotonic=2000000\n"
	var calls [][]string
	r := &itemReader{
		now:  time.Now,
		mono: func() (time.Duration, error) { return boot, nil },
		exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, append([]string{name}, args...))
			if name == "systemctl" && slices.Equal(args, []string{"show", "-p", "UserspaceTimestampMonotonic"}) {
				if manager == "" {
					return []byte("Failed to connect to bus: No such file or directory\n"), errors.New("exit status 1")
				}
				return []byte(manager), nil
			}
			if name != "systemctl" || len(args) != 6 || args[0] != "show" || args[2] != "-p" || args[3] != "LoadState" || args[4] != "-p" {
				return []byte("unexpected call"), errors.New("exit status 1")
			}
			if args[1] == "broken.service" {
				return []byte("Failed to connect to bus: No such file or directory\n"), errors.New("exit status 1")
			}
			out, ok := answers[args[1]+" "+args[5]]
			if !ok {
				return []byte("unexpected unit"), errors.New("exit status 1")
			}
			return []byte(out), nil
		},
	}
	for key, want := range map[string]string{
		"cf.unit.age[aiverslag-run.service]":                        "600",
		"cf.unit.age[aiverslag-run.service,InactiveEnterTimestamp]": "600",
		"cf.unit.age[new.service]":                                  "-4998",
		"cf.unit.age[aiverslag-run.service,InactiveExitTimestamp]":  "29",
		"cf.unit.age[nginx.service,ActiveEnterTimestamp]":           "4999",
		"cf.unit.age[future.service]":                               "0",
	} {
		if v := readItem(r, key); v.Value != want || v.Error != "" || v.NotApplicable {
			t.Errorf("%s: %+v, want %s", key, v, want)
		}
	}
	// Only a unit that never got there asks systemd when it started.
	asked := 0
	for _, c := range calls {
		if len(c) == 4 {
			asked++
		}
	}
	if asked != 1 {
		t.Errorf("systemd was asked %d times when it started, want once: %v", asked, calls)
	}
	// A unit that is not here has no age, and that is not a fault.
	if v := readItem(r, "cf.unit.age[gone.service]"); v.Value != "" || !v.NotApplicable || !strings.Contains(v.Error, "de unit gone.service is er niet") {
		t.Errorf("a unit that is not there: %+v", v)
	}
	for key, want := range map[string]string{
		"cf.unit.age[aiverslag-run.timer,ExecMainExitTimestamp]": "geen tijdstip ExecMainExitTimestamp voor aiverslag-run.timer",
		"cf.unit.age[odd.service]":                               "geen tijdstip",
		"cf.unit.age[broken.service]":                            "systemctl show: Failed to connect to bus",
	} {
		if v := readItem(r, key); v.Value != "" || v.NotApplicable || !strings.Contains(v.Error, want) {
			t.Errorf("%s: %+v, want an error with %q", key, v, want)
		}
	}
	// A machine that just started: never 0, which would be a run that just
	// ended.
	manager = "UserspaceTimestampMonotonic=4999900000\n"
	if v := readItem(r, "cf.unit.age[new.service]"); v.Value != "-1" || v.Error != "" {
		t.Errorf("just started: %+v, want -1", v)
	}
	// Without the start of systemd there is no number to give.
	for _, manager = range []string{"UserspaceTimestampMonotonic=0\n", "Version=255\n", ""} {
		if v := readItem(r, "cf.unit.age[new.service]"); v.Value != "" || v.Error == "" || v.NotApplicable {
			t.Errorf("start of systemd %q: %+v, want an error", manager, v)
		}
	}
	// A name that is not a unit or a property never reaches systemctl, and
	// neither does a property that is not a timestamp: systemctl prints
	// the monotonic side of LastTriggerUSec as a time span, not a number.
	n := len(calls)
	for _, key := range []string{
		"cf.unit.age[]", "cf.unit.age[a b.service]", "cf.unit.age[x.service,Active-Enter]", "cf.unit.age[--help]", "cf.unit.age[x.service,-p]",
		"cf.unit.age[aiverslag-run.timer,LastTriggerUSec]", "cf.unit.age[x.service,ActiveState]", "cf.unit.age[x.service,TimestampMonotonic]",
	} {
		if v := readItem(r, key); v.Error == "" || v.Value != "" {
			t.Errorf("%s: %+v", key, v)
		}
	}
	if len(calls) != n {
		t.Errorf("systemctl was called for a bad name: %v", calls[n:])
	}
	// Without a clock there is no age.
	r.mono = func() (time.Duration, error) { return 0, errors.New("no clock") }
	if v := readItem(r, "cf.unit.age[aiverslag-run.service]"); v.Value != "" || !strings.Contains(v.Error, "no clock") {
		t.Errorf("no clock: %+v", v)
	}
}

// The monotonic clock of this machine runs, and forwards.
func TestMonotonicNow(t *testing.T) {
	a, err := monotonicNow()
	if err != nil {
		t.Skipf("no monotonic clock here: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	b, err := monotonicNow()
	if err != nil || a <= 0 || b-a < 5*time.Millisecond || b-a > 5*time.Second {
		t.Errorf("monotonic clock: %v then %v (%v)", a, b, err)
	}
}

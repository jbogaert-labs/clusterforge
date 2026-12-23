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
	// With any the body of a 503 counts too: a health page says there what
	// is wrong. Half an answer is no answer, and gives nothing.
	anyKey := func(page string) string { return "cf.http.local.body[" + u.Port() + "," + page + ",any]" }
	for page, want := range map[string]string{"/ready": "not yet", "/api/tags": tags, "/": "", "/half": ""} {
		if v := readItem(r, anyKey(page)); v.Value != want || v.Error != "" || v.NotApplicable {
			t.Errorf("body of %s with any: %+v, want %q", page, v, want)
		}
	}
	if v := readItem(r, anyKey("/large")); v.Value != "" || !strings.Contains(v.Error, "groter dan 64 KiB") {
		t.Errorf("a large body with any: %+v", v)
	}
	if v := readItem(r, "cf.http.local.body["+u.Port()+",/ready,all]"); v.Value != "" || !strings.Contains(v.Error, "derde parameter") {
		t.Errorf("an unknown third parameter: %+v", v)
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
	// With any a service that is stopped is an empty value and no error: on
	// a standby node that is how it should be.
	if v := readItem(r, anyKey("/")); v.Value != "" || v.Error != "" || v.NotApplicable {
		t.Errorf("stopped server with any: %+v", v)
	}
}

// cf.http.vip asks a page on a VIP of the cluster, and only on an address
// that keepalived on this node is configured for.
func TestItemHTTPVIP(t *testing.T) {
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		switch r.URL.Path {
		case "/health/ready":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/move":
			http.Redirect(w, r, "/elsewhere", http.StatusMovedPermanently)
		}
	}))
	u, _ := url.Parse(srv.URL)
	root := t.TempDir()
	// The test server listens on loopback, so that is the VIP here, next
	// to one that nothing answers on and one in an included file.
	writeFile(t, root, "/etc/keepalived/keepalived.conf", `global_defs { router_id n1 }
vrrp_instance VI_1 {
    state BACKUP
    interface eth0
    virtual_router_id 51
    virtual_ipaddress {
        127.0.0.1/8 dev lo
        192.0.2.10/24
    }
}
include /etc/keepalived/conf.d/*.conf
`)
	writeFile(t, root, "/etc/keepalived/conf.d/db.conf", "vrrp_instance DB {\n    virtual_ipaddress {\n        192.0.2.20\n    }\n}\n")
	r := &itemReader{root: root, now: time.Now}
	key := func(vip, page string) string { return "cf.http.vip[" + vip + "," + u.Port() + "," + page + "]" }

	for page, want := range map[string]string{"/": "200", "/health/ready": "503", "/move": "301"} {
		path = ""
		if v := readItem(r, key("127.0.0.1", page)); v.Value != want || v.Error != "" || v.NotApplicable {
			t.Errorf("%s: %+v, want %s", page, v, want)
		}
		if path != page {
			t.Errorf("%s: the server was asked %q", page, path)
		}
	}
	// The written form of the address does not matter.
	if v := readItem(r, key("::ffff:127.0.0.1", "/")); v.Value != "200" {
		t.Errorf("mapped address: %+v", v)
	}
	// An address that is not a VIP of this node is never asked: not the
	// address of the node itself, and not a name.
	path = ""
	for _, other := range []string{"127.0.0.2", "192.0.2.99", "::1"} {
		if v := readItem(r, key(other, "/")); !v.NotApplicable || v.Value != "" || !strings.Contains(v.Error, "configuratie van keepalived") {
			t.Errorf("%s is no VIP here: %+v", other, v)
		}
	}
	for _, bad := range []string{"cf.http.vip[]", key("localhost", "/"), key("{CLUSTER.VIP}", "/"), key("127.0.0.1:80", "/")} {
		if v := readItem(r, bad); v.Error == "" || v.NotApplicable || v.Value != "" {
			t.Errorf("%s: %+v, want an error", bad, v)
		}
	}
	if path != "" {
		t.Errorf("the server was asked %q for an address that is no VIP", path)
	}
	for _, bad := range []string{"cf.http.vip[127.0.0.1]", "cf.http.vip[127.0.0.1,0,/]", "cf.http.vip[127.0.0.1," + u.Port() + ",@192.0.2.1/]"} {
		if v := readItem(r, bad); v.Error == "" || v.NotApplicable {
			t.Errorf("%s: %+v, want an error", bad, v)
		}
	}
	// A VIP that does not answer is 0 and no error.
	srv.Close()
	if v := readItem(r, key("127.0.0.1", "/")); v.Value != "0" || v.Error != "" {
		t.Errorf("a VIP that does not answer: %+v", v)
	}
	// A node without keepalived carries no VIP.
	if v := readItem(&itemReader{root: t.TempDir(), now: time.Now}, key("127.0.0.1", "/")); !v.NotApplicable {
		t.Errorf("no keepalived: %+v", v)
	}
	// The VIP of an included file counts as well.
	if got := (&itemReader{root: root}).configuredVIPs(); len(got) != 3 || got[2].String() != "192.0.2.20" {
		t.Errorf("configured VIPs: %v", got)
	}
	// On port 80 the VIP is asked as a user asks it: without the port in
	// the Host header. A page on the node itself always names its port.
	for _, c := range []struct {
		host   string
		port   int
		asUser bool
		want   string
	}{
		{"192.0.2.10", 80, true, "192.0.2.10"},
		{"192.0.2.10", 8080, true, "192.0.2.10:8080"},
		{"2001:db8::10", 80, true, "[2001:db8::10]"},
		{"2001:db8::10", 8080, true, "[2001:db8::10]:8080"},
		{"127.0.0.1", 80, false, "127.0.0.1:80"},
	} {
		if got := httpAuthority(c.host, c.port, c.asUser); got != c.want {
			t.Errorf("address of %s port %d (as a user: %v) = %q, want %q", c.host, c.port, c.asUser, got, c.want)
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

package agent

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func readItem(r *itemReader, key string) protocol.ItemValue {
	return r.readAll(context.Background(), []protocol.ItemQuery{{Key: key}})[0]
}

func TestItemHTTPLocal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ready":
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/move":
			http.Redirect(w, r, "http://192.0.2.1/", http.StatusFound)
		}
	}))
	u, _ := url.Parse(srv.URL)
	r := &itemReader{now: time.Now}
	for page, want := range map[string]string{"/": "200", "/ready": "503", "/move": "302"} {
		if v := readItem(r, "cf.http.local["+u.Port()+","+page+"]"); v.Value != want || v.Error != "" {
			t.Errorf("%s: %+v, want %s", page, v, want)
		}
	}
	for _, bad := range []string{"cf.http.local[]", "cf.http.local[80,@192.0.2.1/]"} {
		if v := readItem(r, bad); v.Error == "" {
			t.Errorf("%s: %+v", bad, v)
		}
	}
	srv.Close()
	if v := readItem(r, "cf.http.local["+u.Port()+",/]"); v.Value != "0" {
		t.Errorf("stopped server: %+v", v)
	}
}

func TestItemFileAge(t *testing.T) {
	root, now := t.TempDir(), time.Now()
	r := &itemReader{root: root, now: func() time.Time { return now }}
	const key = "cf.file.age[/var/backups/app/app-*.dump]"
	if v := readItem(r, key); v.Value != "-1" {
		t.Errorf("no folder: %+v", v)
	}
	for name, age := range map[string]time.Duration{"app-1.dump": 48 * time.Hour, "app-2.dump": time.Hour, "app-3.dump": 0, "other.txt": 0} {
		body := "x"
		if name == "app-3.dump" {
			body = "" // an empty file is no backup
		}
		writeFile(t, root, "/var/backups/app/"+name, body)
		at := now.Add(-age)
		if err := os.Chtimes(filepath.Join(root, "/var/backups/app", name), at, at); err != nil {
			t.Fatal(err)
		}
	}
	if v := readItem(r, key); v.Value != "3600" {
		t.Errorf("newest file: %+v", v)
	}
}

func TestItemKeepalivedState(t *testing.T) {
	log, fail := "", error(nil)
	r := &itemReader{now: time.Now, exec: func(context.Context, string, ...string) ([]byte, error) { return []byte(log), fail }}
	for _, c := range []struct {
		log, want string
		err       error
		na        bool
	}{
		{"(VI_1) Entering BACKUP STATE (init)\n(DB) Entering MASTER STATE\n(VI_1) Entering FAULT STATE\n", "FAULT", nil, false},
		{"(VI_1) entering FAULT state (no IPv4 address)\n(VI_1) Entering BACKUP STATE\n", "BACKUP", nil, false},
		{"VRRP_Instance(VI_1) Entering MASTER STATE\n", "MASTER", nil, false},
		{"(DB) Entering FAULT STATE\n", "", nil, true},
		{"-- No entries --\n", "", errors.New("exit status 1"), true},
		{"Failed to open files", "", errors.New("exit status 1"), false},
	} {
		log, fail = c.log, c.err
		v := readItem(r, "cf.keepalived.state[VI_1]")
		if v.Value != c.want || v.NotApplicable != c.na || (c.want == "") != (v.Error != "") {
			t.Errorf("%q: %+v", c.log, v)
		}
	}
	if v := readItem(r, "cf.keepalived.state[$(id)]"); v.Error == "" {
		t.Errorf("bad name: %+v", v)
	}
}

// The round trip runs in the background, at most once per interval, and
// gives its reason when a node cannot write or read.
func TestItemSeaweedRoundTrip(t *testing.T) {
	root := t.TempDir()
	now := time.Now()
	runs, out, fail := make(chan string, 10), "", error(nil)
	r := &itemReader{root: root, now: func() time.Time { return now }, seaweed: &roundTrip{},
		execLong: func(_ context.Context, name string, args ...string) ([]byte, error) {
			runs <- strings.Join(args, " ")
			return []byte(out), fail
		}}
	const key = "cf.seaweed.roundtrip"
	if v := readItem(r, key); !v.NotApplicable {
		t.Errorf("node without storage: %+v", v)
	}
	writeFile(t, root, seaweedScript, "#!/bin/sh\n")
	if v := readItem(r, key); !v.NotApplicable {
		t.Errorf("first read: %+v", v)
	}
	wait := func() {
		t.Helper()
		if a := <-runs; a != roundTripWait+" "+filepath.Join(root, seaweedScript)+" rondgang" {
			t.Errorf("argument %q", a)
		}
		for i := 0; ; i++ {
			r.seaweed.mu.Lock()
			busy := r.seaweed.running
			r.seaweed.mu.Unlock()
			if !busy {
				return
			}
			if i > 1000 {
				t.Fatal("round trip does not end")
			}
			time.Sleep(time.Millisecond)
		}
	}
	wait()
	if v := readItem(r, key); v.Value != "ok" || v.Error != "" {
		t.Errorf("after the first run: %+v", v)
	}
	out, fail = "a -> a: gelukt\nFOUT: node-b: 401 wrong jwt\nFOUT: node-c: uit\n", errors.New("exit status 1")
	now = now.Add(5 * time.Minute)
	if v := readItem(r, key); v.Value != "ok" {
		t.Errorf("during the second run: %+v", v)
	}
	wait()
	if v := readItem(r, key); v.Value != "node-b: 401 wrong jwt; node-c: uit" {
		t.Errorf("a refused write: %+v", v)
	}
	if len(runs) != 0 {
		t.Errorf("%d extra runs", len(runs))
	}
	hang := &roundTrip{running: true, started: now.Add(-10 * time.Minute), at: now.Add(-10 * time.Minute), value: "ok"}
	if v, err := hang.read(now, nil); err != nil || v == "ok" {
		t.Errorf("a run that hangs: %q, %v", v, err)
	}
}

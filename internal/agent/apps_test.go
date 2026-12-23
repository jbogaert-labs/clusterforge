package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestApps(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root, "/var/lib/clusterforge/app-status/media-platform.json",
		`{"app":"media-platform","title":"Mediaplatform","version":"aa6fa8b","role":"actief","updated_at":"2026-11-17T01:00:00Z",
		"checks":[{"id":"mount","label":"Bestanden","ok":false,"severity":"rood","detail":"`+strings.Repeat("x", 500)+`"}],
		"values":[{"id":"volume_bytes","label":"Media","value":"170G","bytes":182536110080}]}`)
	// Andere naam dan het bestand, een verborgen bestand en een symlink: weg.
	writeFile(t, root, "/var/lib/clusterforge/app-status/x.json", `{"app":"y"}`)
	writeFile(t, root, "/var/lib/clusterforge/app-status/.tmp.json", `{"app":".tmp"}`)
	if err := os.Symlink(filepath.Join(root, "/var/lib/clusterforge/app-status/media-platform.json"),
		filepath.Join(root, "/var/lib/clusterforge/app-status/link.json")); err != nil {
		t.Fatal(err)
	}
	c := &Collector{Root: root}
	apps := c.apps()
	if len(apps) != 1 {
		t.Fatalf("apps: %+v", apps)
	}
	a := apps[0]
	if a.App != "media-platform" || a.Role != "actief" || a.Version != "aa6fa8b" || a.UpdatedAt.IsZero() {
		t.Errorf("app: %+v", a)
	}
	if len(a.Checks) != 1 || a.Checks[0].OK || a.Checks[0].Severity != "amber" || len(a.Checks[0].Detail) != 300 {
		t.Errorf("checks: %+v", a.Checks)
	}
	if len(a.Values) != 1 || a.Values[0].Bytes == nil || *a.Values[0].Bytes != 182536110080 {
		t.Errorf("values: %+v", a.Values)
	}
}

// The facts go at once when what the monitoring decides on changes in the
// status of an app, and not for the words and numbers that change with
// every run of a status script.
func TestAppsWatch(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	size := uint64(1 << 30)
	base := func() []protocol.AppStatus {
		return []protocol.AppStatus{{App: "media-platform", Title: "Mediaplatform", Version: "aa6fa8b", Role: "actief", UpdatedAt: now,
			Checks: []protocol.AppCheck{{ID: "mount", Label: "Bestanden", OK: true, Severity: "red", Detail: "gemount"},
				{ID: "disk", Label: "Schijf", OK: true, Severity: "amber", Detail: "41% vol"}},
			Values: []protocol.AppValue{{ID: "volume_bytes", Label: "Media", Value: "1G", Bytes: &size}}}}
	}
	w := appsWatch{quiet: time.Minute, last: appsState(base(), now)}
	step := func(d time.Duration, change func(a []protocol.AppStatus) []protocol.AppStatus) bool {
		t.Helper()
		now = now.Add(d)
		apps := base()
		apps[0].UpdatedAt = now
		if change != nil {
			apps = change(apps)
		}
		return w.changed(apps, now)
	}
	same := func(a []protocol.AppStatus) []protocol.AppStatus { return a }
	// Every minute a new time, other words and other numbers: no reason.
	if step(time.Minute, func(a []protocol.AppStatus) []protocol.AppStatus {
		bigger := uint64(2 << 30)
		a[0].Checks[1].Detail, a[0].Checks[1].Label, a[0].Checks[1].Severity = "42% vol", "Schijfruimte", "red"
		a[0].Values[0].Value, a[0].Values[0].Bytes, a[0].Title = "2G", &bigger, "Media"
		return a
	}) {
		t.Fatal("other words and numbers sent the facts")
	}
	failing := func(a []protocol.AppStatus) []protocol.AppStatus { a[0].Checks[0].OK = false; return a }
	if !step(time.Minute, failing) {
		t.Fatal("a check that turns bad did not send the facts")
	}
	if step(20*time.Second, failing) {
		t.Fatal("the same state was sent twice")
	}
	// Good again within the quiet time: it waits, and goes when that is over.
	if step(20*time.Second, same) {
		t.Fatal("a change within the quiet time was sent")
	}
	if !step(20*time.Second, same) {
		t.Fatal("the change that waited was not sent after the quiet time")
	}
	for name, change := range map[string]func(a []protocol.AppStatus) []protocol.AppStatus{
		"a check that is only there while something is wrong": func(a []protocol.AppStatus) []protocol.AppStatus {
			a[0].Checks = append(a[0].Checks, protocol.AppCheck{ID: "waakhond", OK: false})
			return a
		},
		"a check that is gone":   func(a []protocol.AppStatus) []protocol.AppStatus { a[0].Checks = a[0].Checks[:1]; return a },
		"a node that takes over": func(a []protocol.AppStatus) []protocol.AppStatus { a[0].Role = "stand-by"; return a },
		"another version":        func(a []protocol.AppStatus) []protocol.AppStatus { a[0].Version = "bb7fb9c"; return a },
		"an app that is gone":    func([]protocol.AppStatus) []protocol.AppStatus { return nil },
		"a second app": func(a []protocol.AppStatus) []protocol.AppStatus {
			return append(a, protocol.AppStatus{App: "other-app", UpdatedAt: now})
		},
	} {
		if !step(2*time.Minute, change) {
			t.Errorf("%s did not send the facts", name)
		}
		if !step(2*time.Minute, same) {
			t.Errorf("back after %s did not send the facts", name)
		}
	}
	// A status that is no longer written: once when it turns too old, once
	// when it is written again. A status without a time never counts as old.
	old := now
	stopped := func(a []protocol.AppStatus) []protocol.AppStatus { a[0].UpdatedAt = old; return a }
	if step(10*time.Minute+20*time.Second, stopped) {
		t.Fatal("a status of ten minutes old counted as no longer written")
	}
	if !step(20*time.Second, stopped) {
		t.Fatal("a status of more than ten and a half minutes old did not send the facts")
	}
	if step(30*time.Minute, stopped) {
		t.Fatal("a status that stays old was sent again")
	}
	if !step(time.Minute, same) {
		t.Fatal("a status that is written again did not send the facts")
	}
	if step(2*time.Minute, func(a []protocol.AppStatus) []protocol.AppStatus { a[0].UpdatedAt = time.Time{}; return a }) {
		t.Fatal("a status without a time counted as a change")
	}
}

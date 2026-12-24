package meldcontext

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/journal"
	"github.com/Jonasz1996/clusterforge/internal/notify"
	"github.com/Jonasz1996/clusterforge/internal/whatbroke"
)

func TestAlert(t *testing.T) {
	for _, c := range []struct {
		name string
		m    notify.Message
		want bool
	}{
		{"a problem", notify.Message{Key: "unit:n:nginx", Level: "warning"}, true},
		{"a critical problem", notify.Message{Key: "cluster:c", Level: "critical"}, true},
		{"its end", notify.Message{Key: "unit:n:nginx", Level: "warning", Resolve: true}, false},
		{"an acknowledgement", notify.Message{Key: "monitor:p", Level: "info", Again: true}, false},
		{"a failed task has no problem of its own", notify.Message{Level: "warning", Event: "job.failed"}, false},
		{"the daily overview", notify.Message{Level: "info", Event: "daily"}, false},
	} {
		if got := alert(c.m); got != c.want {
			t.Errorf("%s: alert = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRunbook(t *testing.T) {
	for _, c := range []struct {
		link, slug, lang, want string
	}{
		{"https://cf.example.com", "web", "nl", "Draaiboek: https://cf.example.com/documentatie?cluster=web&hoofdstuk=draaiboek"},
		{"https://cf.example.com/ ", "web", "en", "Runbook: https://cf.example.com/documentatie?cluster=web&hoofdstuk=draaiboek"},
		{"https://cf.example.com", "a b&c", "nl", "Draaiboek: https://cf.example.com/documentatie?cluster=a+b%26c&hoofdstuk=draaiboek"},
		{"", "web", "nl", ""},
		{"https://cf.example.com", "", "nl", ""},
	} {
		if got := runbook(c.link, c.slug, c.lang); got != c.want {
			t.Errorf("runbook(%q, %q, %s) = %q, want %q", c.link, c.slug, c.lang, got, c.want)
		}
	}
}

// at is a moment on the day of the tests, in UTC.
func at(clock string) time.Time {
	ts, err := time.Parse("2006-01-02 15:04:05", "2026-03-10 "+clock)
	if err != nil {
		panic(err)
	}
	return ts
}

func TestLine(t *testing.T) {
	brussels, err := time.LoadLocation("Europe/Brussels")
	if err != nil {
		t.Fatal(err)
	}
	pkg := whatbroke.Cause{EntryID: "c12", Ts: at("13:02:40"), Kind: journal.KindPackage, Run: journal.KindPackage, Hostname: "web-01",
		Summary: "nginx bijgewerkt van 1.24.0 naar 1.26.0", Also: 2}
	for _, c := range []struct {
		name string
		c    whatbroke.Cause
		loc  *time.Location
		lang string
		want string
	}{
		{"packages of one update are one line", pkg, time.UTC, "nl",
			"13:02 web-01: nginx bijgewerkt van 1.24.0 naar 1.26.0 (en 2 andere pakketten)"},
		{"in the time zone of the server", pkg, brussels, "nl",
			"14:02 web-01: nginx bijgewerkt van 1.24.0 naar 1.26.0 (en 2 andere pakketten)"},
		{"in English", pkg, time.UTC, "en",
			"13:02 web-01: nginx updated from 1.24.0 to 1.26.0 (and 2 other packages)"},
		{"one other package", whatbroke.Cause{EntryID: "c1", Ts: at("09:00:00"), Kind: journal.KindPackage, Run: journal.KindPackage, Hostname: "web-01",
			Summary: "curl 8.5 geïnstalleerd", Also: 1}, time.UTC, "nl", "09:00 web-01: curl 8.5 geïnstalleerd (en 1 ander pakket)"},
		{"files", whatbroke.Cause{EntryID: "c2", Ts: at("09:00:00"), Kind: journal.KindFile, Run: journal.KindFile, Hostname: "web-01",
			Summary: "/etc/nginx/nginx.conf aangepast", Also: 3}, time.UTC, "nl",
			"09:00 web-01: /etc/nginx/nginx.conf aangepast (en 3 andere bestanden)"},
		{"one other file, in English", whatbroke.Cause{EntryID: "c2", Ts: at("09:00:00"), Kind: journal.KindFile, Run: journal.KindFile, Hostname: "web-01",
			Summary: "/etc/nginx/nginx.conf aangepast", Also: 1}, time.UTC, "en",
			"09:00 web-01: /etc/nginx/nginx.conf changed (and 1 other file)"},
		{"the other lines of a task are not counted", whatbroke.Cause{EntryID: "e7", Ts: at("09:00:00"), Kind: "job", Run: "job",
			Summary: "Toepassen: Web", Also: 1}, time.UTC, "nl", "09:00 Toepassen: Web"},
		{"also when a package stands for the task", whatbroke.Cause{EntryID: "c3", Ts: at("09:00:00"), Kind: journal.KindPackage, Run: "job",
			Hostname: "web-01", Summary: "nginx 1.26.0 geïnstalleerd door ClusterForge", Also: 4}, time.UTC, "nl",
			"09:00 web-01: nginx 1.26.0 geïnstalleerd door ClusterForge"},
		{"a text that names the node gets no node in front", whatbroke.Cause{EntryID: "e8", Ts: at("09:00:00"), Hostname: "web-01",
			Summary: "web-01 van actief naar onderhoud"}, time.UTC, "nl", "09:00 web-01 van actief naar onderhoud"},
		{"a text of several lines is one line", whatbroke.Cause{EntryID: "e9", Ts: at("09:00:00"),
			Summary: "Toepassen: Web: stap 3 mislukt\n  exit status 1\r\n"}, time.UTC, "nl", "09:00 Toepassen: Web: stap 3 mislukt exit status 1"},
	} {
		if got := line(c.c, c.loc, c.lang); got != c.want {
			t.Errorf("%s:\n got  %q\n want %q", c.name, got, c.want)
		}
	}
	long := whatbroke.Cause{EntryID: "e9", Ts: at("09:00:00"), Summary: strings.Repeat("é", 400)}
	if got := []rune(line(long, time.UTC, "nl")); len(got) != len("09:00 ")+maxText || got[len(got)-1] != '…' {
		t.Errorf("a long text is cut to %d characters with a mark, got %d ending in %q", maxText, len(got)-len("09:00 "), string(got[len(got)-1]))
	}
}

func TestLines(t *testing.T) {
	first := whatbroke.Moment{Ts: at("12:00:00"), From: at("11:59:40"), To: at("12:00:00")}
	cause := func(clock, text string) whatbroke.Cause {
		return whatbroke.Cause{EntryID: "e1", Ts: at(clock), Summary: text}
	}
	a := whatbroke.Analysis{FirstSymptom: first, Causes: []whatbroke.Cause{
		cause("11:58:00", "eerste"), cause("11:20:00", "te oud"), cause("11:29:40", "op de rand"),
		cause("11:50:00", "derde"), cause("11:55:00", "vierde"),
	}}
	got := lines(a, time.UTC, "nl")
	want := []string{"Kort voor het probleem veranderd:", "11:58 eerste", "11:29 op de rand", "11:50 derde"}
	if !slices.Equal(got, want) {
		t.Errorf("the three most likely within half an hour before the first sign, in the order of the analysis:\n got  %q\n want %q", got, want)
	}
	if got := lines(a, time.UTC, "en"); got[0] != "Changed shortly before the problem:" {
		t.Errorf("the heading in English: %q", got[0])
	}
	old := whatbroke.Analysis{FirstSymptom: first, Causes: []whatbroke.Cause{cause("11:20:00", "te oud")}}
	if got := lines(old, time.UTC, "nl"); !slices.Equal(got, []string{"Geen wijziging gezien in het half uur voor het probleem."}) {
		t.Errorf("only older changes: %q", got)
	}
	if got := lines(whatbroke.Analysis{FirstSymptom: first}, time.UTC, "en"); !slices.Equal(got, []string{"No change seen in the half hour before the problem."}) {
		t.Errorf("no changes, in English: %q", got)
	}
}

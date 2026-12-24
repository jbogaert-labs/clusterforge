package meldknoppen

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// fakeMonitor answers only what Buttons asks: the remedy of a problem.
type fakeMonitor struct {
	Monitor
	remedy monitor.Remedy
	err    error
}

func (f *fakeMonitor) ProblemRemedy(context.Context, uuid.UUID) (monitor.Remedy, error) {
	return f.remedy, f.err
}

// signed gives a key with a good signature around any content.
func signed(s *Service, content []byte) string {
	data := version + "." + base64.RawURLEncoding.EncodeToString(content)
	return data + "." + s.sign(data)
}

// TestKeys: only a key that this ClusterForge made, unchanged, is read.
func TestKeys(t *testing.T) {
	s := New(nil, testKey, nil, quiet())
	id := uuid.NewString()
	want := claim{Op: opSnooze, Problem: id, Channel: "phone", Expires: 1234}
	tok, err := s.token(want)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.parse(tok)
	if err != nil || got.ID == "" {
		t.Fatalf("own key: %+v %v", got, err)
	}
	want.ID = got.ID
	if got != want {
		t.Fatalf("read %+v, want %+v", got, want)
	}
	if len(tok) > MaxKey || strings.ContainsAny(tok, " \n+/=") {
		t.Fatalf("key %q: too long or not plain text", tok)
	}
	// Every key is its own button.
	again, err := s.token(want)
	if err != nil || again == tok {
		t.Fatalf("two keys for one button are the same (%v)", err)
	}

	// Made with another master key.
	other := New(nil, []byte("another master key, same length!"), nil, quiet())
	foreign, err := other.token(want)
	if err != nil {
		t.Fatal(err)
	}
	// The content changed, the signature kept: acknowledge became remedy.
	parts := strings.Split(tok, ".")
	changed := want
	changed.Op = opRemedy
	raw, _ := json.Marshal(changed)
	forged := parts[0] + "." + base64.RawURLEncoding.EncodeToString(raw) + "." + parts[2]
	mustJSON := func(v any) []byte {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	long := want
	long.Channel = strings.Repeat("x", 2*MaxKey)
	bad := map[string]string{
		"empty":                    "",
		"no signature":             parts[0] + "." + parts[1],
		"empty signature":          parts[0] + "." + parts[1] + ".",
		"four parts":               tok + ".x",
		"another version":          "cf2." + parts[1] + "." + parts[2],
		"another master key":       foreign,
		"content changed":          forged,
		"signature cut":            tok[:len(tok)-1],
		"not base64":               version + ".###." + s.sign(version+".###"),
		"not JSON":                 signed(s, []byte("nope")),
		"problem and key":          signed(s, mustJSON(claim{Op: opAck, Problem: id, Key: "k", ID: "i", Expires: 1})),
		"no problem and no key":    signed(s, mustJSON(claim{Op: opAck, ID: "i", Expires: 1})),
		"unknown action":           signed(s, mustJSON(claim{Op: "delete", Problem: id, ID: "i", Expires: 1})),
		"no id":                    signed(s, mustJSON(claim{Op: opAck, Problem: id, Expires: 1})),
		"longer than a key can be": signed(s, mustJSON(long)),
	}
	for name, k := range bad {
		if c, err := s.parse(k); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: read as %+v (%v)", name, c, err)
		}
	}
}

// TestButtons: which messages get buttons, and what each button carries.
func TestButtons(t *testing.T) {
	ctx := context.Background()
	mon := &fakeMonitor{err: monitor.ErrNotFound}
	s := New(nil, testKey, mon, quiet())
	on, core, link := true, false, "https://cf.example.com/"
	s.On = func() bool { return on }
	s.Core = func() bool { return core }
	s.Link = func(context.Context) string { return link }
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	s.Now = func() time.Time { return at }
	phone := notify.Channel{Name: "phone", Kind: "ntfy"}
	id := uuid.New()
	opened := notify.Message{Event: monitor.EventProblemOpened, Ref: id.String(), Title: "db-1: down"}

	// check reads the buttons back: their texts, and what each key says.
	check := func(name string, got []notify.Action, labels []string, want claim) {
		t.Helper()
		if len(got) != len(labels) {
			t.Fatalf("%s: %d buttons, want %d: %+v", name, len(got), len(labels), got)
		}
		ops := []string{opAck, opSnooze, opRemedy}
		ids := map[string]bool{}
		for i, a := range got {
			if a.Label != labels[i] || a.URL != "https://cf.example.com/api/v1/notify/button" {
				t.Errorf("%s: button %d is %q to %s", name, i, a.Label, a.URL)
			}
			// Done is done for the first two; a remedy leaves the alert.
			if a.Clear != (ops[i] != opRemedy) {
				t.Errorf("%s: button %q clears the notification: %v", name, a.Label, a.Clear)
			}
			c, err := s.parse(a.Body)
			if err != nil {
				t.Fatalf("%s: the key of %q: %v", name, a.Label, err)
			}
			ids[c.ID] = true
			w := want
			w.Op, w.ID, w.Expires = ops[i], c.ID, at.Add(Valid).Unix()
			if c != w {
				t.Errorf("%s: the key of %q says %+v, want %+v", name, a.Label, c, w)
			}
		}
		if len(ids) != len(got) {
			t.Errorf("%s: two buttons share an id", name)
		}
	}
	two := []string{"Bevestigen", "1 uur stil"}
	byID := claim{Problem: id.String(), Channel: "phone"}

	// A problem of the monitoring: acknowledge and quiet.
	check("first alert", s.Buttons(ctx, phone, opened), two, byID)
	escalated := opened
	escalated.Event = monitor.EventProblemEscalated
	check("reminder", s.Buttons(ctx, phone, escalated), two, byID)
	// A remedy shows its button only when it allows that.
	mon.err, mon.remedy = nil, monitor.Remedy{ID: uuid.New()}
	check("remedy without the choice", s.Buttons(ctx, phone, opened), two, byID)
	mon.remedy.Button = true
	check("remedy that allows it", s.Buttons(ctx, phone, opened), []string{"Bevestigen", "1 uur stil", "Herstellen"}, byID)

	// No buttons: the problem is over or acknowledged, the alert is about
	// a group, or it is not about a problem at all.
	none := map[string]notify.Message{
		"resolved":         {Event: monitor.EventProblemResolved, Ref: id.String()},
		"acknowledged":     {Event: monitor.EventProblemAcked, Ref: id.String()},
		"a resolve":        {Event: monitor.EventProblemOpened, Ref: id.String(), Resolve: true},
		"group alert":      {Event: "monitor.problem_grouped", Ref: "group:disk"},
		"group reminder":   {Event: monitor.EventProblemEscalated, Ref: "group:disk"},
		"no reference":     {Event: monitor.EventProblemOpened},
		"a failed job":     {Event: "job.failed", Key: "job.failed|x"},
		"service down":     {Event: "service.down", Key: "cluster:web"},
		"an alert of core": {Event: "node.service_failed_long", Key: "unit|web-1|nginx"},
	}
	for name, m := range none {
		if got := s.Buttons(ctx, phone, m); len(got) != 0 {
			t.Errorf("%s: %d buttons", name, len(got))
		}
	}

	// With the alerts of ClusterForge itself in the list, those get the
	// buttons too, by the key of the alert. Never a remedy: such a
	// problem has no trigger.
	core = true
	byKey := claim{Key: "unit|web-1|nginx", Channel: "phone"}
	check("an alert of ClusterForge", s.Buttons(ctx, phone, notify.Message{Event: "node.service_failed_long", Key: "unit|web-1|nginx"}), two, byKey)
	check("service down", s.Buttons(ctx, phone, notify.Message{Event: "service.down", Key: "cluster:web"}), two, claim{Key: "cluster:web", Channel: "phone"})
	for name, m := range map[string]notify.Message{
		"works again":            {Event: "service.up", Key: "cluster:web", Resolve: true},
		"the end of an alert":    {Event: "node.service_failed_recovered", Key: "unit|web-1|nginx", Resolve: true},
		"an alert without a key": {Event: "node.service_failed_long"},
		"a failed job":           {Event: "job.failed", Key: "job.failed|x"},
		// Longer than a key may be: no button rather than one that fails.
		"a very long key": {Event: "service.down", Key: strings.Repeat("k", MaxKey)},
	} {
		if got := s.Buttons(ctx, phone, m); len(got) != 0 {
			t.Errorf("%s: %d buttons", name, len(got))
		}
	}

	// The name of the channel is cut, not the key refused.
	wide := notify.Channel{Name: strings.Repeat("é", 200), Kind: "ntfy"}
	check("long channel name", s.Buttons(ctx, wide, opened), []string{"Bevestigen", "1 uur stil", "Herstellen"},
		claim{Problem: id.String(), Channel: strings.Repeat("é", maxChannel)})

	// Off, or nowhere to send a button to.
	for name, set := range map[string]func(){
		"plugin off":                func() { on = false },
		"no address":                func() { link = "" },
		"an address of only spaces": func() { link = "  " },
		"no address at all":         func() { s.Link = nil },
	} {
		on, link = true, "https://cf.example.com/"
		s.Link = func(context.Context) string { return link }
		set()
		if got := s.Buttons(ctx, phone, opened); len(got) != 0 {
			t.Errorf("%s: %d buttons", name, len(got))
		}
	}
	// Without a master key nothing can be signed.
	bare := New(nil, nil, mon, quiet())
	bare.On, bare.Link = func() bool { return true }, func(context.Context) string { return "https://cf.example.com" }
	if got := bare.Buttons(ctx, phone, opened); len(got) != 0 {
		t.Errorf("no master key: %d buttons", len(got))
	}
	if _, err := bare.Press(ctx, "cf1.a.b"); !errors.Is(err, ErrInvalid) {
		t.Errorf("no master key, pressed: %v", err)
	}
}

// TestLabels: the buttons speak the language of the server, and their
// words do not translate the same words elsewhere.
func TestLabels(t *testing.T) {
	for op, want := range map[string][2]string{
		opAck:    {"Bevestigen", "Acknowledge"},
		opSnooze: {"1 uur stil", "Quiet for 1 hour"},
		opRemedy: {"Herstellen", "Remedy"},
	} {
		if got := labelIn("nl", op); got != want[0] {
			t.Errorf("%s in Dutch: %q", op, got)
		}
		if got := labelIn("en", op); got != want[1] {
			t.Errorf("%s in English: %q", op, got)
		}
		// A language without the text gets the Dutch word, not the prefix.
		if got := labelIn("xx", op); got != want[0] {
			t.Errorf("%s in an unknown language: %q", op, got)
		}
	}
}

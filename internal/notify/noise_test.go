package notify

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/secrets"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

// kritiek gaat eerst en los; veel andere meldingen in
// één ronde worden één bericht; dezelfde binnen het uur niet opnieuw; een
// gedempte soort komt niet; Noise toont het.
func TestNoise(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	h := &hook{}
	srv := httptest.NewServer(h)
	defer srv.Close()
	clock := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, srv.Client()
	s.Now = func() time.Time { return clock }
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{{Kind: "webhook", Name: "hook", URL: srv.URL}}, nil); err != nil {
		t.Fatal(err)
	}
	cluster := func(name string) *uuid.UUID {
		var id uuid.UUID
		if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ($1, $2, 'generic', 'prod') RETURNING id`, strings.ToLower(name), name).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return &id
	}
	write := func(action string, c *uuid.UUID, p map[string]any) {
		t.Helper()
		if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "job", SubjectID: uuid.NewString(), ClusterID: c, Action: action, Payload: p}); err != nil {
			t.Fatal(err)
		}
	}
	var cs []*uuid.UUID
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		cs = append(cs, cluster(n))
	}
	for _, c := range cs {
		write("job.failed", c, map[string]any{"name": "x"})
	}
	write("incident.opened", cs[0], map[string]any{"number": 1, "title": "A ligt plat", "severity": "critical"})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got := h.take()
	if len(got) != 2 || got[0]["level"] != "critical" || got[1]["event"] != "bundle" || got[1]["title"] != "5 meldingen" ||
		!strings.Contains(got[1]["message"].(string), "• Mislukt: A") || !strings.Contains(got[1]["message"].(string), "Kritieke meldingen komen altijd apart") {
		t.Fatalf("kritiek eerst, dan één bundel: %+v", got)
	}

	// Binnen het uur dezelfde twee mislukkingen: niets; een nieuwe wel, los.
	clock = clock.Add(10 * time.Minute)
	write("job.failed", cs[0], map[string]any{"name": "x"})
	write("job.failed", cs[1], map[string]any{"name": "x"})
	write("vip.flapping", cs[2], map[string]any{"address": "10.0.0.5", "changes": 4, "minutes": 10})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got = h.take()
	if len(got) != 1 || got[0]["event"] != "vip.flapping" {
		t.Fatalf("herhaling binnen het uur: %+v", got)
	}

	// Dempen: vip.flapping komt niet meer; kritiek dempen kan niet.
	if err := s.SetMuted(ctx, events.System(), "vip.flapping", true, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMuted(ctx, events.System(), "service.down", true, 0); err == nil {
		t.Fatal("dienst plat dempen aanvaard")
	}
	// De gewone instellingen bewaren houdt de gedempte soort.
	if st, err := s.Update(ctx, events.System(), nil, DefaultRules, []ChannelInput{{Kind: "webhook", Name: "hook", URL: srv.URL}}, nil); err != nil || len(st.Rules.Muted) != 1 {
		t.Fatalf("gedempt na bewaren: %v %+v", err, st.Rules)
	}
	clock = clock.Add(2 * time.Hour)
	write("vip.flapping", cs[3], map[string]any{"address": "10.0.0.6", "changes": 4, "minutes": 10})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.take(); len(got) != 0 {
		t.Fatalf("gedempt: %+v", got)
	}

	n, err := s.Noise(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if n.Outcomes[OutcomeSent] != 2 || n.Outcomes[OutcomeBundled] != 5 || n.Outcomes[OutcomeRepeat] != 2 || n.Outcomes[OutcomeMuted] != 1 {
		t.Errorf("uitkomsten: %+v", n.Outcomes)
	}
	if len(n.Sources) == 0 || n.Sources[0].Event != "job.failed" || n.Sources[0].Total != 7 || n.Sources[0].Label == "job.failed" {
		t.Errorf("luidste soort: %+v", n.Sources)
	}
	// Backlog 219: hoogstens 5 titels, de luidste eerst (A en B twee keer).
	if ts := n.Sources[0].Titles; len(ts) != 5 || ts[0].Count != 2 || ts[1].Count != 2 || ts[2].Count != 1 ||
		!strings.HasPrefix(ts[0].Title, "Mislukt: ") {
		t.Errorf("titels: %+v", ts)
	}
	if len(n.Muted) != 1 || n.Muted[0].Event != "vip.flapping" || !n.Muted[0].Muted {
		t.Errorf("gedempt: %+v", n.Muted)
	}
	if err := s.SetMuted(ctx, events.System(), "vip.flapping", false, 0); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Settings(ctx); len(st.Rules.Muted) != 0 {
		t.Errorf("weer aan: %+v", st.Rules.Muted)
	}

	// Backlog 199: voor 24 uur dempen; daarna komt de soort weer.
	if err := s.SetMuted(ctx, events.System(), "vip.flapping", true, 5); err == nil {
		t.Fatal("5 uur aanvaard")
	}
	if err := s.SetMuted(ctx, events.System(), "vip.flapping", true, 24); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Noise(ctx, 7); len(n.Muted) != 1 || n.Muted[0].Until == nil || !n.Muted[0].Until.Equal(clock.Add(24*time.Hour).Truncate(time.Second)) {
		t.Fatalf("tijdelijk gedempt: %+v", n.Muted)
	}
	clock = clock.Add(2 * time.Hour)
	write("vip.flapping", cs[3], map[string]any{"address": "10.0.0.7", "changes": 4, "minutes": 10})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.take(); len(got) != 0 {
		t.Fatalf("binnen de 24 uur: %+v", got)
	}
	clock = clock.Add(23 * time.Hour)
	if n, _ := s.Noise(ctx, 7); len(n.Muted) != 0 || n.Sources[0].Muted {
		t.Fatalf("na de 24 uur nog gedempt: %+v", n.Muted)
	}
	write("vip.flapping", cs[3], map[string]any{"address": "10.0.0.8", "changes": 4, "minutes": 10})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.take(); len(got) != 1 {
		t.Fatalf("na de 24 uur: %+v", got)
	}
	// Opnieuw dempen ruimt de verlopen demping op.
	if err := s.SetMuted(ctx, events.System(), "job.failed", true, 0); err != nil {
		t.Fatal(err)
	}
	if st, _ := s.Settings(ctx); len(st.Rules.Muted) != 1 || st.Rules.Muted[0] != "job.failed" || len(st.Rules.MutedUntil) != 0 {
		t.Errorf("opgeruimd: %+v", st.Rules)
	}

	// Backlog 221: één titel dempen; dezelfde soort met een andere titel komt.
	if err := s.SetMuted(ctx, events.System(), "job.failed", false, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMuted(ctx, events.System(), "service.down|x", true, 0); err == nil {
		t.Fatal("een titel van dienst plat dempen aanvaard")
	}
	if err := s.SetMuted(ctx, events.System(), "job.failed| ", true, 0); err == nil {
		t.Fatal("lege titel aanvaard")
	}
	clock = clock.Add(2 * time.Hour)
	n, _ = s.Noise(ctx, 7)
	var muteTitle string
	for _, ti := range n.Sources[0].Titles {
		if strings.Contains(ti.Title, "A") {
			muteTitle = ti.Title
		}
	}
	if muteTitle == "" {
		t.Fatalf("geen titel met A: %+v", n.Sources[0].Titles)
	}
	if err := s.SetMuted(ctx, events.System(), "job.failed|"+muteTitle, true, 24); err != nil {
		t.Fatal(err)
	}
	write("job.failed", cs[0], map[string]any{"name": "x"})
	write("job.failed", cs[1], map[string]any{"name": "x"})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.take(); len(got) != 1 || got[0]["title"] == muteTitle {
		t.Fatalf("één titel gedempt: %+v", got)
	}
	n, _ = s.Noise(ctx, 7)
	if len(n.Muted) != 1 || n.Muted[0].Event != "job.failed|"+muteTitle || n.Muted[0].Held != 1 || n.Muted[0].Until == nil ||
		!strings.HasSuffix(n.Muted[0].Label, ": "+muteTitle) || n.Sources[0].Muted {
		t.Errorf("gedempte titel: %+v", n.Muted)
	}

	// Backlog 236: een cluster dempen; een ander cluster komt nog.
	if err := s.SetMuted(ctx, events.System(), ClusterMuteKey(uuid.NewString()), true, 0); err == nil {
		t.Fatal("onbekend cluster aanvaard")
	}
	if err := s.SetMuted(ctx, events.System(), ClusterMuteKey(cs[3].String()), true, 168); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(2 * time.Hour)
	write("job.failed", cs[3], map[string]any{"name": "x"})
	write("job.failed", cs[4], map[string]any{"name": "x"})
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if got := h.take(); len(got) != 1 || strings.Contains(got[0]["title"].(string), "D") {
		t.Fatalf("cluster D gedempt: %+v", got)
	}
	n, _ = s.Noise(ctx, 7)
	found := false
	for _, m := range n.Muted {
		if m.Event == ClusterMuteKey(cs[3].String()) && m.Label == "Cluster D" && m.Until != nil {
			found = true
		}
	}
	if !found {
		t.Errorf("gedempt cluster: %+v", n.Muted)
	}
}

func TestBundleMessage(t *testing.T) {
	var ms []Message
	for i := range 15 {
		lvl := "info"
		if i == 14 {
			lvl = "warning"
		}
		ms = append(ms, Message{Title: "m" + string(rune('a'+i)), Level: lvl})
	}
	b := bundleMessage(ms, "https://cf", time.Now())
	if b.Level != "warning" || !strings.HasPrefix(b.Body, "• mo\n") || !strings.Contains(b.Body, "… en nog 3.") || b.Link != "https://cf/#attention-list" {
		t.Errorf("bundel: %+v", b)
	}
}

func TestMarkCritical(t *testing.T) {
	if mark(Message{Level: "critical"}) == "" || mark(Message{Level: "warning"}) != "" {
		t.Error("alleen kritiek krijgt een teken")
	}
}

// Backlog 198: het overzicht noemt de ruis, en alleen als er ruis was.
func TestNoiseSummary(t *testing.T) {
	if got := noiseSummary(map[string]int{OutcomeSent: 4}, 1); got != "" {
		t.Errorf("zonder ruis: %q", got)
	}
	got := noiseSummary(map[string]int{OutcomeSent: 1, OutcomeBundled: 5, OutcomeRepeat: 3, OutcomeQuiet: 2}, 1)
	want := "Voorbije 24 uur, meldingen: 1 melding los, 5 gebundeld, 5 tegengehouden (3 herhaling, 2 stille uren). Zie Instellingen → Meldingen."
	if got != want {
		t.Errorf("dag:\n%q\n%q", got, want)
	}
	if got := noiseSummary(map[string]int{OutcomeMuted: 2}, 7); !strings.HasPrefix(got, "Voorbije 7 dagen, meldingen: 0 meldingen los, 2 tegengehouden (2 gedempt)") {
		t.Errorf("week: %q", got)
	}
}

// Backlog 201: tijdens de stille uren krijgt alleen een kanaal dat ze niet
// volgt nog meldingen die niet kritiek zijn.
func TestQuietPerChannel(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ev := events.NewWriter(store.New(pool), log)
	box, err := secrets.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	gsm, discord := &hook{}, &hook{}
	s1, s2 := httptest.NewServer(gsm), httptest.NewServer(discord)
	defer s1.Close()
	defer s2.Close()
	clock := time.Date(2026, 12, 1, 23, 0, 0, 0, time.UTC)
	s := NewService(pool, ev, log)
	s.Box, s.Loc, s.HTTP = box, time.UTC, s1.Client()
	s.Now = func() time.Time { return clock }
	if err := s.start(ctx); err != nil {
		t.Fatal(err)
	}
	rules := DefaultRules
	rules.QuietFrom, rules.QuietTo = 22, 7
	if _, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{{Kind: "webhook", Name: "gsm", URL: s1.URL, Quiet: "nachtelijk"}}, nil); err == nil {
		t.Fatal("onbekende keuze aanvaard")
	}
	st, err := s.Update(ctx, events.System(), nil, rules, []ChannelInput{
		{Kind: "webhook", Name: "gsm", URL: s1.URL, Quiet: "follow"},
		{Kind: "webhook", Name: "discord", URL: s2.URL, Quiet: "off"}}, nil)
	if err != nil || st.Channels[0].Quiet != "" || st.Channels[1].Quiet != "off" {
		t.Fatalf("bewaren: %v %+v", err, st.Channels)
	}
	var c uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO clusters (slug, name, type, environment) VALUES ('a', 'A', 'generic', 'prod') RETURNING id`).Scan(&c); err != nil {
		t.Fatal(err)
	}
	if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "job", SubjectID: uuid.NewString(), ClusterID: &c,
		Action: "job.failed", Payload: map[string]any{"kind": "apply"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if g, d := gsm.take(), discord.take(); len(g) != 0 || len(d) != 1 {
		t.Fatalf("stille uren: gsm %+v, discord %+v", g, d)
	}
	if n, _ := s.Noise(ctx, 1); n.Outcomes[OutcomeSent] != 1 || n.Outcomes[OutcomeQuiet] != 0 {
		t.Errorf("uitkomsten: %+v", n.Outcomes)
	}
}

// Backlog 223: de luidste titel, zonder overzichten en onder de drempel niets.
func TestLoudestTitle(t *testing.T) {
	n := Noise{Sources: []NoiseSource{
		{Event: "daily", Label: "Dagoverzicht", Titles: []NoiseTitle{{Title: "Dagoverzicht", Count: 9}}},
		{Event: "job.failed", Label: "Taak mislukt", Titles: []NoiseTitle{{Title: "Mislukt: back-up vm-x", Count: 6}, {Title: "Mislukt: y", Count: 2}}},
		{Event: "vip.flapping", Label: "VIP wisselt", Titles: []NoiseTitle{{Title: "VIP 10.0.0.5", Count: 5}}},
	}}
	if got, want := loudestTitle(n), `Luidste: "Mislukt: back-up vm-x" (Taak mislukt, 6 keer).`; got != want {
		t.Errorf("luidste:\n%q\n%q", got, want)
	}
	n.Sources = n.Sources[:1]
	if got := loudestTitle(n); got != "" {
		t.Errorf("alleen overzichten: %q", got)
	}
}

// Backlog 246: het overzicht noemt wat gedempt is.
func TestMutedSummary(t *testing.T) {
	if got := mutedSummary(nil); got != "" {
		t.Errorf("niets gedempt: %q", got)
	}
	var ms []NoiseSource
	for _, l := range []string{"Taak mislukt", "Cluster Lab", "VIP wisselt", "a", "b", "c", "d"} {
		ms = append(ms, NoiseSource{Label: l})
	}
	if got, want := mutedSummary(ms[:2]), "Gedempt (kritiek komt toch): Taak mislukt, Cluster Lab."; got != want {
		t.Errorf("twee:\n%q\n%q", got, want)
	}
	if got := mutedSummary(ms); !strings.HasSuffix(got, "a, b, en nog 2.") {
		t.Errorf("zeven: %q", got)
	}
}

// A long title that is cut in the middle of a character is still logged, so
// the same message does not go out twice.
func TestNoiseLongTitle(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	s := NewService(pool, nil, slog.New(slog.DiscardHandler))
	m := Message{Event: "job.failed", Level: "warning", Title: strings.Repeat("a", 299) + "é"}
	s.logOutcome(ctx, m, OutcomeSent, 1)
	if !s.sentRecently(ctx, msgKey(m)) {
		t.Error("the sent message is not in the log")
	}
}

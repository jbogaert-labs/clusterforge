package syslogfwd

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestFormat(t *testing.T) {
	ip := "10.0.0.9"
	e := audit.Entry{ID: 42, Ts: time.Date(2026, 11, 30, 20, 1, 2, 3000, time.UTC), Action: "auth.login_failed", Category: "security",
		Summary: `Mislukte inlogpoging voor "morgan"`, Actor: audit.Actor{Type: "user", Name: `ja]n"\x`}, IP: &ip,
		Cluster: &audit.Ref{Name: "Web"}}
	got := Format(e, 16, "cf 01")
	want := `<132>1 2026-11-30T20:01:02.000003Z cf01 clusterforge - auth.login_failed [clusterforge@32473 id="42" category="security" actor_type="user" actor="ja\]n\"\\x" cluster="Web" ip="10.0.0.9"] ` +
		"\ufeff" + `Mislukte inlogpoging voor "morgan"`
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	if f := string(Frame("abc")); f != "3 abc" {
		t.Fatalf("frame %q", f)
	}
	if severity(audit.Entry{Action: "node.created", Actor: audit.Actor{Type: "system"}}) != sevInfo {
		t.Fatal("systeem is info")
	}
	if _, err := normalize(Settings{Enabled: true}); err == nil {
		t.Fatal("aan zonder adres")
	}
	if s, _ := normalize(Settings{Address: "siem.thuis", TLS: true}); s.Address != "siem.thuis:6514" {
		t.Fatalf("standaardpoort TLS: %q", s.Address)
	}
	if s, _ := normalize(Settings{Address: "10.0.0.5"}); s.Address != "10.0.0.5:514" {
		t.Fatalf("standaardpoort TCP: %q", s.Address)
	}
	if _, err := normalize(Settings{Address: "x:1", CAPEM: "geen pem", TLS: true}); err == nil {
		t.Fatal("ongeldige CA aanvaard")
	}
}

// fakeSyslog leest berichten met octet counting.
type fakeSyslog struct {
	ln   net.Listener
	mu   sync.Mutex
	msgs []string
}

func newFakeSyslog(t *testing.T) *fakeSyslog {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSyslog{ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				r := bufio.NewReader(c)
				for {
					n, err := r.ReadString(' ')
					if err != nil {
						return
					}
					size, _ := strconv.Atoi(strings.TrimSpace(n))
					buf := make([]byte, size)
					if _, err := io.ReadFull(r, buf); err != nil {
						return
					}
					f.mu.Lock()
					f.msgs = append(f.msgs, string(buf))
					f.mu.Unlock()
				}
			}()
		}
	}()
	return f
}

func (f *fakeSyslog) wait(t *testing.T, n int) []string {
	t.Helper()
	for i := 0; i < 200; i++ {
		f.mu.Lock()
		got := append([]string(nil), f.msgs...)
		f.mu.Unlock()
		if len(got) >= n {
			return got
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("niet genoeg berichten")
	return nil
}

func TestForward(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	q := store.New(pool)
	ev := events.NewWriter(q, log)
	s := NewService(pool, audit.NewService(q), ev, log)
	f := newFakeSyslog(t)
	write := func(action string) {
		if err := ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: "x", Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	// Van voor het aanzetten: gaat niet mee.
	write("node.created")
	if _, err := s.Update(ctx, events.System(), Settings{Enabled: true, Address: f.ln.Addr().String(), Facility: 16}); err != nil {
		t.Fatal(err)
	}
	write("node.updated")
	write("node.deleted")
	n, err := s.Tick(ctx)
	// Het event van Update (audit.syslog_updated) gaat ook mee.
	if err != nil || n != 3 {
		t.Fatalf("verstuurd %d %v", n, err)
	}
	msgs := f.wait(t, 3)
	if !strings.Contains(msgs[0], " audit.syslog_updated ") || !strings.Contains(msgs[1], " node.updated ") || !strings.Contains(msgs[2], " node.deleted ") {
		t.Fatalf("berichten: %q", msgs)
	}
	// Niets nieuws: niets dubbel.
	if n, _ := s.Tick(ctx); n != 0 {
		t.Fatalf("dubbel: %d", n)
	}
	st, err := s.Get(ctx)
	if err != nil || st.SentTotal != 3 || st.Behind != 0 || st.LastError != "" {
		t.Fatalf("stand %+v %v", st, err)
	}
	// Server weg: fout bewaard, cursor blijft staan.
	_ = f.ln.Close()
	s.closeConn()
	write("node.created")
	if _, err := s.Tick(ctx); err == nil {
		t.Fatal("fout verwacht")
	}
	if st, _ := s.Get(ctx); st.LastError == "" || st.Behind != 1 || st.FailingSince == nil {
		t.Fatalf("na fout %+v", st)
	}
	// Backlog 31: pas na 10 minuten in Wat moet ik doen, rood na een uur.
	if _, _, _, ok := s.Attention(ctx); ok {
		t.Fatal("meteen al aandacht")
	}
	base := s.Now()
	s.Now = func() time.Time { return base.Add(11 * time.Minute) }
	if title, detail, red, ok := s.Attention(ctx); !ok || red || !strings.Contains(title, "11 minuten") || !strings.Contains(detail, "1 regels wachten") {
		t.Fatalf("na 11 minuten: %q %q %v %v", title, detail, red, ok)
	}
	s.Now = func() time.Time { return base.Add(2 * time.Hour) }
	if _, _, red, _ := s.Attention(ctx); !red {
		t.Fatal("na 2 uur rood verwacht")
	}
	// Testbericht naar een nieuwe server.
	g := newFakeSyslog(t)
	if err := s.Test(ctx, Settings{Address: g.ln.Addr().String(), Facility: 16}, "morgan"); err != nil {
		t.Fatal(err)
	}
	if m := g.wait(t, 1); !strings.Contains(m[0], "Testbericht van ClusterForge") || !strings.Contains(m[0], `actor="morgan"`) {
		t.Fatalf("test: %q", m)
	}
	// Naar de nieuwe server: wat wachtte, gaat mee, en de fout is weg.
	if _, err := s.Update(ctx, events.System(), Settings{Enabled: true, Address: g.ln.Addr().String(), Facility: 16}); err != nil {
		t.Fatal(err)
	}
	s.Now = func() time.Time { return time.Now().Add(time.Minute) }
	if n, err := s.Tick(ctx); err != nil || n < 1 {
		t.Fatalf("na herstel: %d %v", n, err)
	}
	if st, _ := s.Get(ctx); st.LastError != "" || st.FailingSince != nil {
		t.Fatalf("fout niet gewist: %+v", st)
	}
	if _, _, _, ok := s.Attention(ctx); ok {
		t.Fatal("aandacht na herstel")
	}
}

// Een event uit een transactie die lang loopt, krijgt zijn nummer voor het
// zichtbaar is. Het gaat toch mee, ook als er intussen latere vertrokken.
func TestForwardLateCommit(t *testing.T) {
	pool := storetest.DB(t)
	ctx := context.Background()
	q := store.New(pool)
	log := slog.New(slog.DiscardHandler)
	ev := events.NewWriter(q, log)
	s := NewService(pool, audit.NewService(q), ev, log)
	f := newFakeSyslog(t)
	if _, err := s.Update(ctx, events.System(), Settings{Enabled: true, Address: f.ln.Addr().String(), Facility: 16}); err != nil {
		t.Fatal(err)
	}
	write := func(q *store.Queries, action string) {
		t.Helper()
		if err := ev.Write(ctx, q, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: "x", Action: action}); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	write(store.New(tx), "node.deleted")
	write(nil, "node.updated")
	s.Now = func() time.Time { return time.Now().Add(time.Minute) }
	if _, err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Tick(ctx); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(f.wait(t, 3), "\n")
	for _, a := range []string{"node.deleted", "node.updated"} {
		if strings.Count(got, " "+a+" ") != 1 {
			t.Errorf("%s: %q", a, got)
		}
	}
}

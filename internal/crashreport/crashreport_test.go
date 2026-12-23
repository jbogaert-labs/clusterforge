package crashreport

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTest(t *testing.T) (*Recorder, *slog.Logger, *bytes.Buffer) {
	t.Helper()
	var buf bytes.Buffer
	inner := slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})
	r := New("v1.2.3", "node-a", nil)
	return r, slog.New(r.Handler(inner)), &buf
}

func list(t *testing.T, r *Recorder) []Entry {
	t.Helper()
	out, mem, err := r.List(context.Background(), 0)
	if err != nil || !mem {
		t.Fatalf("List: %v (mem %v)", err, mem)
	}
	return out
}

func TestHandlerRecordsErrorsNotInfo(t *testing.T) {
	r, log, buf := newTest(t)
	log.Info("gewoon")
	log.Warn("waarschuwing")
	log.Error("database weg", "err", "connection refused")
	if !strings.Contains(buf.String(), "gewoon") || !strings.Contains(buf.String(), "database weg") {
		t.Fatalf("de gewone logger kreeg niet alles: %s", buf.String())
	}
	got := list(t, r)
	if len(got) != 1 || got[0].Message != "database weg" || got[0].Level != LevelError || got[0].Source != "server" {
		t.Fatalf("got %+v", got)
	}
	if got[0].Host != "node-a" || got[0].Version != "v1.2.3" || !strings.Contains(got[0].Detail, "err=connection refused") {
		t.Fatalf("velden: %+v", got[0])
	}
}

func TestWarnLevelAndDisabled(t *testing.T) {
	r, log, _ := newTest(t)
	r.apply(Settings{Enabled: true, MinLevel: LevelWarn, Keep: 50})
	log.Warn("let op")
	if n := len(list(t, r)); n != 1 {
		t.Fatalf("warn niet bewaard: %d", n)
	}
	r.apply(Settings{Enabled: false, MinLevel: LevelError, Keep: 50})
	log.Error("uit")
	if n := len(list(t, r)); n != 1 {
		t.Fatalf("uitgezet maar toch bewaard: %d", n)
	}
}

func TestPanicStackAndSource(t *testing.T) {
	r, log, _ := newTest(t)
	log.Error("panic in taak", "job", "0b9f6c1e-2d6a-4a51-9b1e-7d3f0a2b4c5d", "panic", "nil map", "stack", "goroutine 1 [running]:\nmain.go:12")
	log.Error("panic in taak", "job", "11111111-2222-4333-8444-555555555555", "panic", "nil map", "stack", "goroutine 9")
	got := list(t, r)
	if len(got) != 1 {
		t.Fatalf("zelfde panic in twee taken moet één rij zijn: %+v", got)
	}
	e := got[0]
	if e.Level != LevelPanic || e.Count != 2 || e.Stack != "goroutine 9" || !strings.HasPrefix(e.Source, "job:") {
		t.Fatalf("got %+v", e)
	}
	if strings.Contains(e.Detail, "stack=") {
		t.Fatalf("stack hoort niet in detail: %q", e.Detail)
	}
}

func TestHTTPSourceFromPath(t *testing.T) {
	r, log, _ := newTest(t)
	log.With("component", "http").Error("panic in HTTP-verzoek", "path", "/api/v1/nodes", "panic", "x")
	log.Error("interne fout", "path", "/api/v1/jobs", "err", "boom")
	got := list(t, r)
	srcs := map[string]bool{}
	for _, e := range got {
		srcs[e.Source] = true
	}
	if !srcs["http:/api/v1/nodes"] || !srcs["http:/api/v1/jobs"] {
		t.Fatalf("bronnen: %v", srcs)
	}
}

func TestSecretsScrubbed(t *testing.T) {
	r, log, _ := newTest(t)
	log.Error("inloggen mislukt password=hunter2 voor postgres://cf:geheim@db:5432/x",
		"token", "abc123", "authorization", "Bearer abcdefghijklmnop", "detail", "api_key: sk-123456")
	e := list(t, r)[0]
	all := e.Message + e.Detail
	for _, bad := range []string{"hunter2", "geheim", "abc123", "abcdefghijklmnop", "sk-123456"} {
		if strings.Contains(all, bad) {
			t.Errorf("%q niet weggepoetst: %s", bad, all)
		}
	}
}

func TestScrubJSONAndTokens(t *testing.T) {
	in := `body {"user":"morgan","password":"hunter2","client_secret": "s3cr3t","nested":"{\"api_key\":\"k-999\"}"} ` +
		`token cfa_AbCdEfGh12345678 en cfi_ZZZZyyyy0000 ` + "-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaA\n-----END OPENSSH PRIVATE KEY-----"
	out := Scrub(in)
	for _, bad := range []string{"hunter2", "s3cr3t", "k-999", "AbCdEfGh12345678", "ZZZZyyyy0000", "b3BlbnNzaA"} {
		if strings.Contains(out, bad) {
			t.Errorf("%q niet weggepoetst: %s", bad, out)
		}
	}
	if !strings.Contains(out, `"user":"morgan"`) {
		t.Errorf("gewone velden moeten blijven: %s", out)
	}
}

func TestRedactAddresses(t *testing.T) {
	in := "verbinding met 192.168.10.50:8006 en fe80::1:2:3 mislukt, mail jan@voorbeeld.be om 12:30:45"
	out := RedactAddresses(in)
	if strings.Contains(out, "192.168") || strings.Contains(out, "fe80") || strings.Contains(out, "jan@") {
		t.Fatalf("adressen niet verborgen: %s", out)
	}
	if mod := "/root/go/pkg/mod/golang.org/toolchain@v0.0.1-go1.26.0.linux-amd64/src"; RedactAddresses(mod) != mod {
		t.Fatalf("module-pad aangepast: %s", RedactAddresses(mod))
	}
	if !strings.Contains(out, "12:30:45") {
		t.Fatalf("tijd mag blijven: %s", out)
	}
}

func TestFingerprintIgnoresNumbers(t *testing.T) {
	if Fingerprint("error", "server", "poging 3 mislukt") != Fingerprint("error", "server", "poging 14 mislukt") {
		t.Fatal("cijfers tellen mee")
	}
	if Fingerprint("error", "server", "a") == Fingerprint("warn", "server", "a") {
		t.Fatal("niveau telt niet mee")
	}
}

func TestMemoryBounded(t *testing.T) {
	r, _, _ := newTest(t)
	for i := 0; i < memKeep+50; i++ {
		r.Record(Entry{Level: LevelError, Source: "s", Message: "melding " + strings.Repeat("x", i%7) + string(rune('a'+i%26)) + string(rune('A'+i/26))})
	}
	if n := len(list(t, r)); n > memKeep {
		t.Fatalf("%d in het geheugen, max %d", n, memKeep)
	}
}

func TestFatalFileImported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, fatalFile), []byte("fatal error: concurrent map writes\n\ngoroutine 7 [running]:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := New("v1", "h", nil)
	if err := r.CaptureFatal(dir); err != nil {
		t.Fatal(err)
	}
	got := list(t, r)
	if len(got) != 1 || got[0].Level != LevelFatal || got[0].Message != "fatal error: concurrent map writes" {
		t.Fatalf("got %+v", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, fatalFile)); len(b) != 0 {
		t.Fatalf("fatal.log niet leeggemaakt: %q", b)
	}
	if on, d := r.FatalCapture(); !on || d != dir {
		t.Fatalf("FatalCapture = %v %q", on, d)
	}
}

func TestReportMarkdownRedacts(t *testing.T) {
	r, log, _ := newTest(t)
	log.Error("kan 10.0.0.5 niet bereiken", "stack", "a ``` b")
	rep, err := r.Build(context.Background(), Meta{Commit: "abc", Mode: "compose"})
	if err != nil {
		t.Fatal(err)
	}
	md := rep.Markdown()
	if strings.Contains(md, "10.0.0.5") || strings.Contains(md, "node-a") {
		t.Fatalf("adres of hostnaam in de export: %s", md)
	}
	if !strings.Contains(md, "# ClusterForge crash report") || !strings.Contains(md, "v1.2.3") || strings.Contains(md, "a ``` b") {
		t.Fatalf("markdown: %s", md)
	}
	if _, err := rep.JSON(); err != nil {
		t.Fatal(err)
	}
}

func TestValidate(t *testing.T) {
	if DefaultSettings().Validate() != nil {
		t.Fatal("standaard ongeldig")
	}
	for _, s := range []Settings{{MinLevel: "info", Keep: 100}, {MinLevel: "error", Keep: 5}, {MinLevel: "warn", Keep: 5000}} {
		if s.Validate() == nil {
			t.Errorf("%+v zou ongeldig moeten zijn", s)
		}
	}
}

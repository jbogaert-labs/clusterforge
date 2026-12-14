package agent

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Incident 6/12: Patroni (pid 900) draait opnieuw, maar de postmaster (pid
// 500) is nog die van de vorige Patroni, met init als ouder.
func TestPGOrphanInspectAndStop(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("/etc/patroni/clusterforge.yml", "scope: cf\nname: cf-02\npostgresql:\n  data_dir: /var/lib/postgresql/17/clusterforge\n")
	write("/var/lib/postgresql/17/clusterforge/postmaster.pid", "500\n/var/lib/postgresql/17/clusterforge\n")
	write("/proc/uptime", "10000.00 1.00\n")
	write("/proc/500/comm", "postgres\n")
	write("/proc/500/stat", "500 (postgres) S 1 500 500 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500000 0 0\n")
	write("/proc/501/comm", "postgres\n")
	write("/proc/501/cmdline", "postgres: clusterforge: checkpointer \x00")
	write("/proc/501/stat", "501 (postgres) S 500 500 500 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500100 0 0\n")
	patroni := `{"state":"starting","role":"replica"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, patroni)
	}))
	defer srv.Close()
	a := &Agent{Root: root, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), PatroniURL: srv.URL}
	a.Exec = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return []byte("Id=patroni.service\nLoadState=loaded\nActiveState=active\nMainPID=900\n" +
			"ExecStart={ path=/usr/bin/patroni ; argv[]=/usr/bin/patroni /etc/patroni/clusterforge.yml ; }\nEnvironment=\n"), nil
	}
	res := a.dbPGOrphan(context.Background(), &protocol.DBPGOrphanRequest{Action: protocol.PGOrphanInspect})
	st := res.PGOrphan
	if res.Error != "" || st == nil {
		t.Fatalf("inspect: %+v", res)
	}
	if !st.Orphan || st.PostmasterPID != 500 || st.PostmasterPPID != 1 || st.PatroniPID != 900 || st.PatroniState != "starting" {
		t.Fatalf("inspect: %+v", st)
	}
	if st.AgeSeconds != 5000 {
		t.Errorf("leeftijd %d, want 5000", st.AgeSeconds)
	}
	if len(st.Processes) != 1 || st.Processes[0] != "postgres: clusterforge: checkpointer" {
		t.Errorf("processen %q", st.Processes)
	}

	// Een andere pid stopt niets.
	if res := a.dbPGOrphan(context.Background(), &protocol.DBPGOrphanRequest{Action: protocol.PGOrphanStop, PID: 501}); res.Error == "" {
		t.Fatal("stop van een verkeerde pid lukte")
	}
	var sent []int
	old := pgSignal
	defer func() { pgSignal = old }()
	pgSignal = func(pid int, sig syscall.Signal) error {
		if sig != syscall.SIGQUIT {
			t.Errorf("signaal %v, want SIGQUIT", sig)
		}
		sent = append(sent, pid)
		_ = os.RemoveAll(filepath.Join(root, "/proc/500"))
		return nil
	}
	res = a.dbPGOrphan(context.Background(), &protocol.DBPGOrphanRequest{Action: protocol.PGOrphanStop, PID: 500})
	if res.Error != "" || len(sent) != 1 || sent[0] != 500 || res.PGOrphan.Done == "" || res.PGOrphan.Orphan {
		t.Fatalf("stop: %+v %+v %v", res, res.PGOrphan, sent)
	}

	// Bug 8/12: Patroni nam de draaiende postmaster over na een herstart
	// (KillMode=process): ouder PID 1, maar Patroni meldt running als
	// primary. Geen wees, en stoppen weigert.
	write("/proc/500/comm", "postgres\n")
	write("/proc/500/stat", "500 (postgres) S 1 500 500 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500000 0 0\n")
	sent = nil
	for _, body := range []string{`{"state":"running","role":"primary"}`, `{"state":"running","role":"replica"}`, `not json`} {
		patroni = body
		res = a.dbPGOrphan(context.Background(), &protocol.DBPGOrphanRequest{Action: protocol.PGOrphanInspect})
		if res.PGOrphan.Orphan {
			t.Fatalf("%s: overgenomen postmaster als wees gezien: %+v", body, res.PGOrphan)
		}
		if res := a.dbPGOrphan(context.Background(), &protocol.DBPGOrphanRequest{Action: protocol.PGOrphanStop, PID: 500}); res.Error == "" || len(sent) != 0 {
			t.Fatalf("%s: stop van de postmaster van Patroni lukte: %+v %v", body, res, sent)
		}
	}
	patroni = `{"state":"starting","role":"replica"}`

	// Patroni is zelf de ouder: geen wees.
	write("/proc/500/comm", "postgres\n")
	write("/proc/500/stat", "500 (postgres) S 900 500 500 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500000 0 0\n")
	res = a.dbPGOrphan(context.Background(), &protocol.DBPGOrphanRequest{Action: protocol.PGOrphanInspect})
	if res.PGOrphan.Orphan {
		t.Fatalf("postmaster van Patroni zelf als wees gezien: %+v", res.PGOrphan)
	}
}

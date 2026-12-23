package monagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func approved(interp, content string, args ...string) *protocol.ItemScript {
	sum := sha256.Sum256([]byte(content))
	// The first start of an interpreter (PowerShell, Node.js) on a busy CI
	// machine can take longer than 5 s; the tests are about the runner, not
	// about that start. The timeout test sets its own limit.
	timeout := 30
	return &protocol.ItemScript{Name: "t", Interpreter: interp, Content: content, SHA256: hex.EncodeToString(sum[:]), Args: args, Timeout: timeout}
}

func TestConfigValidate(t *testing.T) {
	for _, c := range []Config{
		{Server: "ftp://x", Key: "cfm_0123456789abcdefghij"},
		{Server: "http://cf.example", Key: "cfm_0123456789abcdefghij"},
		{Server: "https://cf.example", Key: "cfa_0123456789abcdefghij"},
		{Server: "https://cf.example", Key: "cfm_x"},
	} {
		if err := c.Validate(); err == nil {
			t.Errorf("accepted %+v", c)
		}
	}
	c := Config{Server: " https://cf.example/ ", Key: "cfm_0123456789abcdefghij"}
	if err := c.Validate(); err != nil || c.Server != "https://cf.example" {
		t.Fatalf("%+v %v", c, err)
	}
	dir := t.TempDir()
	if err := SaveConfig(dir, c); err != nil {
		t.Fatal(err)
	}
	got, err := LoadConfig(dir)
	if err != nil || got != c {
		t.Fatalf("load: %+v %v", got, err)
	}
	if st, _ := os.Stat(ConfigPath(dir)); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
}

// native picks the interpreter of this system and the script for it.
func native(sh, powershell string, args ...string) *protocol.ItemScript {
	if runtime.GOOS == "windows" {
		return approved("powershell", powershell, args...)
	}
	return approved("sh", sh, args...)
}

func TestScriptRunner(t *testing.T) {
	r := newScriptRunner()
	ctx := context.Background()
	v, err := r.run(ctx, native(`echo "$1-$2"`, `"$($args[0])-$($args[1])"`, "a b", "c"))
	if err != nil || v != "a b-c" {
		t.Fatalf("sh: %q %v", v, err)
	}
	bad := native("echo hi", "'hi'")
	bad.Content = "echo evil"
	if _, err := r.run(ctx, bad); err == nil || !strings.Contains(err.Error(), "approved hash") {
		t.Fatalf("changed content ran: %v", err)
	}
	if _, err := r.run(ctx, native("echo oops >&2; exit 3", "[Console]::Error.WriteLine('oops'); exit 3")); err == nil || !strings.Contains(err.Error(), "code 3: oops") {
		t.Fatalf("exit code: %v", err)
	}
	slow := native("sleep 30 & sleep 30", "Start-Sleep 30")
	slow.Timeout = 1
	start := time.Now()
	if _, err := r.run(ctx, slow); err == nil || !strings.Contains(err.Error(), "within 1 s") || time.Since(start) > 10*time.Second {
		t.Fatalf("timeout: %v after %v", err, time.Since(start))
	}
	// Only where the runner itself finds the interpreter (on Windows only at
	// fixed paths, not from PATH).
	if _, err := r.interpreter("python3"); err == nil {
		v, err := r.run(ctx, approved("python3", "import sys, json\nprint(json.dumps({'arg': sys.argv[1], 'é': 1}))", "x"))
		if err != nil || v != `{"arg": "x", "\u00e9": 1}` {
			t.Fatalf("python: %q %v", v, err)
		}
	}
	if _, err := r.interpreter("node"); err == nil {
		v, err := r.run(ctx, approved("node", "console.log(process.argv.slice(2).join('+'))", "1", "2"))
		if err != nil || v != "1+2" {
			t.Fatalf("node: %q %v", v, err)
		}
	}
	r.look = func(string) (string, error) { return "", errors.New("not found") }
	if _, err := r.run(ctx, approved("powershell", "Get-Date")); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("powershell: %v", err)
	}
}

type fakeReader struct {
	mu    sync.Mutex
	reads map[string]int
}

func (f *fakeReader) Read(_ context.Context, it protocol.MonAgentItem) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads[it.ID]++
	if it.Key == "windows.broken" {
		return "", errors.New("broken")
	}
	return "v-" + it.Key, nil
}

// TestAgentRun runs the agent against a fake ClusterForge: it fetches the
// keys with its key, reads each and sends the values.
func TestAgentRun(t *testing.T) {
	var mu sync.Mutex
	var got []protocol.MonAgentValue
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth = append(auth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/api/v1" + protocol.MonAgentConfigPath:
			_ = json.NewEncoder(w).Encode(protocol.MonAgentConfig{Host: "pc", Refresh: 60, Items: []protocol.MonAgentItem{
				{ID: "windows.cpu.util", Key: "windows.cpu.util", Interval: 60},
				{ID: "lld:x", Key: "windows.broken", Interval: 3600},
			}})
		case "/api/v1" + protocol.MonAgentValuesPath:
			var in protocol.MonAgentValues
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Version == "" {
				http.Error(w, "bad", http.StatusBadRequest)
				return
			}
			got = append(got, in.Values...)
			_ = json.NewEncoder(w).Encode(protocol.MonAgentResult{Accepted: len(in.Values)})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &fakeReader{reads: map[string]int{}}
	a := newAgent(Config{Server: srv.URL, Key: "cfm_test"}, f, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := a.Run(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 {
		t.Fatalf("values: %+v", got)
	}
	for _, v := range got {
		switch v.ID {
		case "windows.cpu.util":
			if v.Value != "v-windows.cpu.util" || v.Error != "" || v.Clock == 0 {
				t.Errorf("cpu: %+v", v)
			}
		case "lld:x":
			if v.Error != "broken" {
				t.Errorf("rule: %+v", v)
			}
		}
	}
	for _, h := range auth {
		if h != "Bearer cfm_test" {
			t.Fatalf("auth header %q", h)
		}
	}
	if f.reads["windows.cpu.util"] != 1 {
		t.Fatalf("reads: %v", f.reads)
	}
}

// TestAgentKeepsValues keeps values while ClusterForge is down and drops a
// batch the server refuses.
func TestAgentKeepsValues(t *testing.T) {
	status := http.StatusServiceUnavailable
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"message":"down"}`))
	}))
	defer srv.Close()
	a := newAgent(Config{Server: srv.URL, Key: "cfm_test"}, &fakeReader{reads: map[string]int{}}, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError})))
	a.readOne(context.Background(), protocol.MonAgentItem{ID: "a", Key: "a"})
	a.flush(context.Background())
	if a.queued() != 1 {
		t.Fatalf("value dropped while the server is down: %d", a.queued())
	}
	status = http.StatusBadRequest
	a.flush(context.Background())
	if a.queued() != 0 {
		t.Fatalf("refused batch kept: %d", a.queued())
	}
}

func TestReaderKeys(t *testing.T) {
	r := newSystemReader(slog.Default())
	r.native = func(_ context.Context, name string, p []string) (string, error) {
		return name + ":" + strings.Join(p, "|"), nil
	}
	ctx := context.Background()
	if v, err := r.Read(ctx, protocol.MonAgentItem{Key: `windows.fs.size[C:,pused]`}); err != nil || v != "windows.fs.size:C:|pused" {
		t.Fatalf("native: %q %v", v, err)
	}
	if _, err := r.Read(ctx, protocol.MonAgentItem{Key: "system.run[whoami]"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("system.run: %v", err)
	}
	if _, err := r.Read(ctx, protocol.MonAgentItem{Key: "cf.script[t]"}); err == nil {
		t.Fatal("script without approval ran")
	}
	if _, err := r.Read(ctx, protocol.MonAgentItem{Key: "cf.script[other]", Script: approved("sh", "echo 1")}); err == nil {
		t.Fatal("script under another name ran")
	}
	if v, err := r.Read(ctx, protocol.MonAgentItem{Key: `cf.script[t,"x y"]`, Script: native(`echo "$1"`, `$args[0]`)}); err != nil || v != "x y" {
		t.Fatalf("script: %q %v", v, err)
	}
	if v, _ := r.Read(ctx, protocol.MonAgentItem{Key: "agent.ping"}); v != "1" {
		t.Fatalf("ping %q", v)
	}
}

// A script runs in its own directory, which is also its temporary directory.
func TestScriptWorkDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("covered by the Windows smoke test")
	}
	dir := t.TempDir()
	r := newScriptRunner()
	r.workDir = func() (string, error) { return dir, nil }
	v, err := r.run(context.Background(), approved("sh", `echo "$(pwd) $TMPDIR $TEMP"`))
	if want := dir + " " + dir + " " + dir; err != nil || v != want {
		t.Fatalf("work dir: %q %v", v, err)
	}
	r.workDir = func() (string, error) { return "", errors.New("no rights") }
	if _, err := r.run(context.Background(), approved("sh", "true")); err == nil || !strings.Contains(err.Error(), "script directory") {
		t.Fatalf("without a directory: %v", err)
	}
}

// lookFixed takes the newest version for a pattern.
func TestLookFixed(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"Python39", "Python313", "Python312"} {
		if err := os.MkdirAll(filepath.Join(dir, v), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, v, "python.exe"), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "Python314", "python.exe"), 0o755); err != nil { // a directory, not a file
		t.Fatal(err)
	}
	got, err := lookFixed(filepath.Join(dir, "Python3*", "python.exe"))
	if err != nil || got != filepath.Join(dir, "Python313", "python.exe") {
		t.Fatalf("newest: %q %v", got, err)
	}
	if _, err := lookFixed(filepath.Join(dir, "nodejs", "node.exe")); err == nil {
		t.Fatal("found a missing file")
	}
	if got, err := lookFixed(filepath.Join(dir, "Python39", "python.exe")); err != nil || got == "" {
		t.Fatalf("plain path: %q %v", got, err)
	}
}

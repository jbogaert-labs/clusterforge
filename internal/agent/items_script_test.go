//go:build linux

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func script(interp, content string, args ...string) *protocol.ItemScript {
	sum := sha256.Sum256([]byte(content))
	// Privileged runs as the test user, which needs no root.
	return &protocol.ItemScript{Name: "t", Interpreter: interp, Content: content, SHA256: hex.EncodeToString(sum[:]), Args: args, Timeout: 5, Privileged: true}
}

// TestScriptItems runs approved scripts with their arguments, refuses a
// changed script, and stops at the timeout.
func TestScriptItems(t *testing.T) {
	root := t.TempDir()
	r := &itemReader{root: root}
	ctx := context.Background()
	read := func(sc *protocol.ItemScript) (string, error) {
		return r.read(ctx, protocol.ItemQuery{Key: "cf.script[t]", Script: sc})
	}
	if v, err := read(script("sh", "echo \"$1-$2\"\n", "a", "b c")); err != nil || v != "a-b c" {
		t.Fatalf("sh: %q %v", v, err)
	}
	if _, err := exec.LookPath("python3"); err == nil {
		if v, err := read(script("python3", "import sys, json\nprint(json.dumps({'n': len(sys.argv)}))\n", "x")); err != nil || v != `{"n": 2}` {
			t.Fatalf("python3: %q %v", v, err)
		}
	}
	sc := script("sh", "echo hi\n")
	sc.Content = "echo changed\n"
	if _, err := read(sc); err == nil || !strings.Contains(err.Error(), "hash") {
		t.Fatalf("changed script ran: %v", err)
	}
	if _, err := read(script("perl", "print 1")); err == nil {
		t.Fatal("unknown interpreter ran")
	}
	if _, err := read(nil); err == nil {
		t.Fatal("cf.script without a script")
	}
	if _, err := read(script("sh", "echo boom >&2; exit 3\n")); err == nil || !strings.Contains(err.Error(), "code 3: boom") {
		t.Fatalf("exit code: %v", err)
	}
	slow := script("sh", "sleep 5\n")
	slow.Timeout = 1
	if _, err := read(slow); err == nil || !strings.Contains(err.Error(), "binnen 1 s") {
		t.Fatalf("timeout: %v", err)
	}
	// The node owner switches scripts off.
	if err := os.MkdirAll(filepath.Join(root, "etc/clusterforge"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, scriptsOffFile), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := read(script("sh", "echo hi\n")); err == nil || !strings.Contains(err.Error(), "staan uit") {
		t.Fatalf("switched off: %v", err)
	}
}

// A normal script runs as nobody with limits; node gets no memory limit.
func TestScriptArgv(t *testing.T) {
	look := func(n string) (string, error) { return "/usr/bin/" + n, nil }
	argv, err := scriptArgv("python3", 10, []string{"a"}, look)
	if err != nil || strings.Join(argv, " ") != `/bin/sh -c ulimit -t 11 && ulimit -f 10240 && ulimit -v 1048576 && exec "$@" cf-script /usr/bin/python3 -I - a` {
		t.Fatalf("python3: %q %v", argv, err)
	}
	argv, _ = scriptArgv("node", 10, nil, look)
	if strings.Contains(strings.Join(argv, " "), "ulimit -v") {
		t.Fatalf("node with a memory limit: %q", argv)
	}
	var user string
	r := &itemReader{root: t.TempDir(), lookPath: look, runIn: func(_ context.Context, u string, _, _ []string, _ io.Reader, _ io.Writer) (int, error) {
		user = u
		return 0, nil
	}}
	sc := script("sh", "true\n")
	sc.Privileged = false
	if _, err := r.read(context.Background(), protocol.ItemQuery{Key: "cf.script[t]", Script: sc}); err != nil || user != "nobody" {
		t.Fatalf("user %q %v", user, err)
	}
}

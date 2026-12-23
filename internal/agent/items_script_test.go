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

// A normal script runs as its own user with limits; node gets no memory
// limit; the arguments are not on the command line.
func TestScriptArgv(t *testing.T) {
	look := func(n string) (string, error) { return "/usr/bin/" + n, nil }
	argv, err := scriptArgv("python3", 10, 64, look)
	if err != nil || strings.Join(argv, " ") != `/bin/sh -c ulimit -t 11 && ulimit -f 10240 && ulimit -u 64 && ulimit -v 1048576 && exec "$@" cf-script /usr/bin/python3 -I -` {
		t.Fatalf("python3: %q %v", argv, err)
	}
	argv, _ = scriptArgv("node", 10, 0, look)
	if j := strings.Join(argv, " "); strings.Contains(j, "ulimit -v") || strings.Contains(j, "ulimit -u") {
		t.Fatalf("node: %q", argv)
	}
	var user, stdin string
	var gotArgv []string
	r := &itemReader{root: t.TempDir(), lookPath: look, ensureUser: func() bool { return true },
		runIn: func(_ context.Context, u string, a, _ []string, in io.Reader, _ io.Writer) (int, error) {
			b, _ := io.ReadAll(in)
			user, gotArgv, stdin = u, a, string(b)
			return 0, nil
		}}
	sc := script("sh", "#!/bin/sh\necho \"$1\"\n", "secret-arg")
	sc.Privileged = false
	if _, err := r.read(context.Background(), protocol.ItemQuery{Key: "cf.script[t]", Script: sc}); err != nil || user != scriptUser {
		t.Fatalf("user %q %v", user, err)
	}
	if strings.Contains(strings.Join(gotArgv, " "), "secret-arg") || !strings.Contains(strings.Join(gotArgv, " "), "ulimit -u 64") {
		t.Fatalf("argv: %q", gotArgv)
	}
	if stdin != "set -- 'secret-arg'\necho \"$1\"\n" {
		t.Fatalf("stdin: %q", stdin)
	}
	// Without the own user: nobody, and no process limit (other services
	// share that user).
	r.ensureUser = func() bool { return false }
	if _, err := r.read(context.Background(), protocol.ItemQuery{Key: "cf.script[t]", Script: sc}); err != nil || user != "nobody" ||
		strings.Contains(strings.Join(gotArgv, " "), "ulimit -u") {
		t.Fatalf("fallback: %q %q %v", user, gotArgv, err)
	}
}

// TestScriptStdin checks the argument line per interpreter.
func TestScriptStdin(t *testing.T) {
	for _, c := range []struct{ interp, content, want string }{
		{"sh", "echo $1\n", "set -- 'it'\\''s' 'b'\necho $1\n"},
		{"bash", "#!/bin/bash\necho $1\n", "set -- 'it'\\''s' 'b'\necho $1\n"},
		{"python3", "print(1)\n", `import sys as _cf_sys; _cf_sys.argv[1:] = ["it's","b"]; del _cf_sys` + "\nprint(1)\n"},
		{"node", "#!/usr/bin/env node", `process.argv.splice(2, process.argv.length, ...["it's","b"]);` + "\n"},
	} {
		if got := scriptStdin(c.interp, c.content, []string{"it's", "b"}); got != c.want {
			t.Errorf("%s: %q", c.interp, got)
		}
	}
	if got := scriptStdin("sh", "echo\n", nil); got != "echo\n" {
		t.Errorf("no args: %q", got)
	}
}

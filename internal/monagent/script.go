package monagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Scripts: an approved script runs only when the SHA-256 of its content is
// the approved one. The content goes in on standard input and is never
// written to disk; arguments go in as arguments (Python, Node.js) or as the
// JSON list CF_SCRIPT_ARGS (PowerShell). A script stops at its time-out,
// with everything it started. On Windows a script runs in a job with a memory
// limit, as the account of the service, in its own protected directory, and
// with interpreters from fixed paths only. When the agent was installed as
// SYSTEM, it runs as LOCAL SERVICE instead, unless the administrator approved
// it with the rights of SYSTEM.

// psWrapper reads the script from standard input as UTF-8, runs it as a
// script block with the arguments and writes the output as UTF-8, so the
// code page of the machine does not matter and no script file is needed
// (the execution policy only applies to files). ConvertFrom-Json of Windows
// PowerShell gives a list as one object, so it goes through a variable first.
const psWrapper = `$ProgressPreference='SilentlyContinue';` +
	`$ms=New-Object IO.MemoryStream;[Console]::OpenStandardInput().CopyTo($ms);` +
	`$s=[Text.Encoding]::UTF8.GetString($ms.ToArray());` +
	`$a=@();if($env:CF_SCRIPT_ARGS){$j=ConvertFrom-Json $env:CF_SCRIPT_ARGS;$a=@($j|Where-Object{$null -ne $_})};` +
	`try{$o=(& ([ScriptBlock]::Create($s)) @a | Out-String)}catch{[Console]::Error.WriteLine($_.ToString());exit 1};` +
	`$b=[Text.Encoding]::UTF8.GetBytes($o);$so=[Console]::OpenStandardOutput();$so.Write($b,0,$b.Length);$so.Flush()`

// scriptMemoryLimit bounds the memory of a script and what it starts.
const scriptMemoryLimit = 1 << 30

type scriptRunner struct {
	look func(string) (string, error)
	// guard limits and stops the process (proc_*.go).
	guard func(privileged bool) (procGuard, error)
	// workDir is the working and temporary directory of a script.
	workDir func() (string, error)
}

// procGuard runs a script process with the limits of the system.
type procGuard interface {
	prepare(cmd *exec.Cmd) error
	started(p *os.Process) error
	kill(p *os.Process)
	close()
}

func newScriptRunner() *scriptRunner {
	return &scriptRunner{look: lookInterpreter, guard: newGuard, workDir: scriptWorkDir}
}

// interpreter gives the command line that reads a script of interp from
// standard input.
func (r *scriptRunner) interpreter(interp string) ([]string, error) {
	try := func(names ...string) (string, error) {
		for _, n := range names {
			if p, err := r.look(n); err == nil {
				return p, nil
			}
		}
		return "", fmt.Errorf("%s is not installed on this machine", interp)
	}
	switch interp {
	case "powershell":
		p, err := try(powershellNames...)
		if err != nil {
			return nil, err
		}
		return []string{p, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", psWrapper}, nil
	case "python3":
		p, err := try(pythonNames...)
		if err != nil {
			return nil, err
		}
		return []string{p, "-I", "-"}, nil
	case "node":
		p, err := try(nodeNames...)
		if err != nil {
			return nil, err
		}
		return []string{p, "--max-old-space-size=256", "-"}, nil
	case "sh", "bash":
		if !shellScripts {
			return nil, fmt.Errorf("%s scripts run on Linux nodes with the ClusterForge agent, not on Windows", interp)
		}
		p, err := try(interp)
		if err != nil {
			return nil, err
		}
		return []string{p, "-s", "--"}, nil
	}
	return nil, fmt.Errorf("unknown interpreter %q", interp)
}

func (r *scriptRunner) run(ctx context.Context, sc *protocol.ItemScript) (string, error) {
	if len(sc.Content) > protocol.MaxScriptBytes || len(sc.Args) > protocol.MaxScriptArgs {
		return "", errors.New("script or arguments too large")
	}
	sum := sha256.Sum256([]byte(sc.Content))
	if sc.SHA256 == "" || !strings.EqualFold(hex.EncodeToString(sum[:]), sc.SHA256) {
		return "", errors.New("script does not match the approved hash; not run")
	}
	if !slices.Contains(protocol.ScriptInterpreters, sc.Interpreter) {
		return "", fmt.Errorf("unknown interpreter %q", sc.Interpreter)
	}
	for _, a := range sc.Args {
		if strings.ContainsRune(a, 0) {
			return "", errors.New("argument with a NUL character")
		}
	}
	timeout := sc.Timeout
	if timeout <= 0 {
		timeout = 10
	}
	timeout = min(timeout, protocol.MaxScriptTimeout)
	argv, err := r.interpreter(sc.Interpreter)
	if err != nil {
		return "", err
	}
	env := append(os.Environ(), "CF_SCRIPT="+sc.Name, "PYTHONIOENCODING=utf-8", "PYTHONUTF8=1")
	if sc.Interpreter == "powershell" {
		raw, _ := json.Marshal(sc.Args)
		if sc.Args == nil {
			raw = []byte("[]")
		}
		env = append(env, "CF_SCRIPT_ARGS="+string(raw))
	} else {
		argv = append(argv, sc.Args...)
	}
	g, err := r.guard(sc.Privileged)
	if err != nil {
		return "", err
	}
	defer g.close()
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec // approved script, hash checked above
	dir := os.TempDir()
	if r.workDir != nil {
		if dir, err = r.workDir(); err != nil {
			return "", fmt.Errorf("script directory: %w", err)
		}
	}
	cmd.Env = append(env, "TEMP="+dir, "TMP="+dir, "TMPDIR="+dir)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(sc.Content)
	var out, errOut limited
	out.max, errOut.max = outputMax, 4<<10
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := g.prepare(cmd); err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("starting %s: %w", sc.Interpreter, err)
	}
	if err := g.started(cmd.Process); err != nil {
		g.kill(cmd.Process)
		_ = cmd.Wait()
		return "", err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(time.Duration(timeout) * time.Second)
	defer timer.Stop()
	var waitErr error
	select {
	case waitErr = <-done:
	case <-timer.C:
		g.kill(cmd.Process)
		<-done
		return "", fmt.Errorf("script %s gave no answer within %d s", sc.Name, timeout)
	case <-ctx.Done():
		g.kill(cmd.Process)
		<-done
		return "", ctx.Err()
	}
	v := strings.TrimRight(out.String(), " \t\r\n")
	var ee *exec.ExitError
	if errors.As(waitErr, &ee) {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = v
		}
		if msg == "" {
			return "", fmt.Errorf("script stopped with code %d", ee.ExitCode())
		}
		return "", fmt.Errorf("script stopped with code %d: %s", ee.ExitCode(), shortLine(msg))
	}
	if waitErr != nil {
		return "", waitErr
	}
	return v, nil
}

// shortLine is the first line of s, at most 200 bytes.
func shortLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = strings.TrimRight(s, "\r")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// limited keeps the first max bytes written to it.
type limited struct {
	mu  sync.Mutex
	buf bytes.Buffer
	max int
}

func (l *limited) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := l.max - l.buf.Len(); room > 0 {
		l.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (l *limited) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

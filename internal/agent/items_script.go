package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Script items (cf.script): a script that an administrator wrote and
// approved in ClusterForge runs on the node and its output is the item
// value. The agent checks the SHA-256 of what it got against the approved
// hash, runs it as nobody (as the agent user only when the script is
// marked privileged), feeds the program on stdin so nothing is written to
// disk, and limits CPU time, file size and (except for node) memory. A
// node owner can switch script items off with the file scriptsOffFile.

// scriptsOffFile switches script items off on this node when it exists.
const scriptsOffFile = "/etc/clusterforge/scripts.disabled"

// scriptMemoryKB is the address space a script may use (ulimit -v).
const scriptMemoryKB = 1 << 20

// scriptFileKB bounds the files a script writes (ulimit -f, 1 KiB blocks).
const scriptFileKB = 10 << 10

// scriptArgv gives the command line for a script on stdin: the limits are
// set by the shell, which then becomes the interpreter.
func scriptArgv(interp string, timeout int, args []string, lookPath func(string) (string, error)) ([]string, error) {
	var prog []string
	switch interp {
	case "sh":
		prog = []string{"/bin/sh", "-s", "--"}
	case "bash", "python3", "node":
		p, err := lookPath(interp)
		if err != nil {
			return nil, fmt.Errorf("%s staat niet op deze node", interp)
		}
		switch interp {
		case "bash":
			prog = []string{p, "-s", "--"}
		case "python3":
			prog = []string{p, "-I", "-"}
		default:
			prog = []string{p, "--max-old-space-size=256", "-"}
		}
	case "powershell":
		return nil, errors.New("PowerShell-scripts draaien op de Windows-monitoringagent, niet op een Linux-node")
	default:
		return nil, fmt.Errorf("onbekende interpreter %q", interp)
	}
	limits := "ulimit -t " + strconv.Itoa(timeout+1) + " && ulimit -f " + strconv.Itoa(scriptFileKB)
	if interp != "node" {
		// V8 reserves far more address space than it uses.
		limits += " && ulimit -v " + strconv.Itoa(scriptMemoryKB)
	}
	argv := []string{"/bin/sh", "-c", limits + ` && exec "$@"`, "cf-script"}
	argv = append(argv, prog...)
	return append(argv, args...), nil
}

func (r *itemReader) runScript(ctx context.Context, sc *protocol.ItemScript) (string, error) {
	if sc == nil {
		return "", errors.New("cf.script zonder script; de server stuurt het goedgekeurde script mee")
	}
	if runtime.GOOS != "linux" {
		return "", errors.New("script-items draaien alleen op Linux")
	}
	if _, err := os.Stat(r.path(scriptsOffFile)); err == nil {
		return "", fmt.Errorf("script-items staan uit op deze node (%s)", scriptsOffFile)
	}
	if len(sc.Content) > protocol.MaxScriptBytes || len(sc.Args) > protocol.MaxScriptArgs {
		return "", errors.New("script of argumenten te groot")
	}
	sum := sha256.Sum256([]byte(sc.Content))
	if sc.SHA256 == "" || !strings.EqualFold(hex.EncodeToString(sum[:]), sc.SHA256) {
		return "", errors.New("script klopt niet met de goedgekeurde hash; niet uitgevoerd")
	}
	if !slices.Contains(protocol.ScriptInterpreters, sc.Interpreter) {
		return "", fmt.Errorf("onbekende interpreter %q", sc.Interpreter)
	}
	for _, a := range sc.Args {
		if strings.ContainsRune(a, 0) {
			return "", errors.New("argument met een nulteken")
		}
	}
	timeout := sc.Timeout
	if timeout <= 0 {
		timeout = 10
	}
	timeout = min(timeout, protocol.MaxScriptTimeout)
	look := r.lookPath
	if look == nil {
		look = exec.LookPath
	}
	argv, err := scriptArgv(sc.Interpreter, timeout, sc.Args, look)
	if err != nil {
		return "", err
	}
	user := "nobody"
	if sc.Privileged {
		user = ""
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	var out limitedBuffer
	out.max = itemOutputMax
	run := r.runIn
	if run == nil {
		run = runArgvEnvIn
	}
	code, err := run(ctx, user, argv, []string{"CF_SCRIPT=" + sc.Name}, strings.NewReader(sc.Content), &out)
	if ctx.Err() != nil {
		return "", fmt.Errorf("script %s gaf geen antwoord binnen %d s", sc.Name, timeout)
	}
	if err != nil {
		return "", err
	}
	v := strings.TrimRight(out.String(), " \t\r\n")
	if code != 0 {
		if v == "" {
			return "", fmt.Errorf("script stopte met code %d", code)
		}
		return "", fmt.Errorf("script stopte met code %d: %s", code, scriptError(v))
	}
	return v, nil
}

// scriptError is the first line of the output of a failed script, short.
func scriptError(s string) string {
	s = firstLine(s)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	osuser "os/user"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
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

// scriptUser is the system user scripts run as; nothing else uses it, so a
// process limit counts only scripts.
const scriptUser = "cf-script"

// scriptProcs bounds the processes of scriptUser (ulimit -u).
const scriptProcs = 64

// scriptArgv gives the command line for a script on stdin: the limits are
// set by the shell, which then becomes the interpreter.
// The arguments are not on the command line (the process list shows it to
// every user): scriptStdin puts them in front of the program. nproc > 0
// also limits the processes of the user.
func scriptArgv(interp string, timeout, nproc int, lookPath func(string) (string, error)) ([]string, error) {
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
	if nproc > 0 {
		limits += " && ulimit -u " + strconv.Itoa(nproc)
	}
	if interp != "node" {
		// V8 reserves far more address space than it uses.
		limits += " && ulimit -v " + strconv.Itoa(scriptMemoryKB)
	}
	argv := []string{"/bin/sh", "-c", limits + ` && exec "$@"`, "cf-script"}
	return append(argv, prog...), nil
}

// scriptStdin is the program as the interpreter reads it: a first line
// that sets the arguments, then the approved script. A shebang line is
// replaced by that line, so line numbers in errors stay right; otherwise
// they are one higher.
func scriptStdin(interp, content string, args []string) string {
	if len(args) == 0 {
		return content
	}
	var pre string
	switch interp {
	case "sh", "bash":
		q := make([]string, len(args))
		for i, a := range args {
			q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
		pre = "set -- " + strings.Join(q, " ")
	case "python3":
		pre = "import sys as _cf_sys; _cf_sys.argv[1:] = " + jsonList(args) + "; del _cf_sys"
	case "node":
		pre = "process.argv.splice(2, process.argv.length, ..." + jsonList(args) + ");"
	default:
		return content
	}
	if strings.HasPrefix(content, "#!") {
		if i := strings.IndexByte(content, '\n'); i >= 0 {
			return pre + content[i:]
		}
		return pre + "\n"
	}
	return pre + "\n" + content
}

// jsonList writes strings as a JSON array, which Python and JavaScript
// both read as a list of strings.
func jsonList(args []string) string {
	b, _ := json.Marshal(args)
	return string(b)
}

// scriptRunAs is the user a script runs as: "" (the agent user) for a
// privileged script, else scriptUser, made once when it is missing, and
// nobody when it cannot be made.
func (r *itemReader) scriptRunAs(privileged bool) (user string, nproc int) {
	if privileged {
		return "", 0
	}
	ensure := r.ensureUser
	if ensure == nil {
		ensure = ensureScriptUser
	}
	if ensure() {
		return scriptUser, scriptProcs
	}
	return "nobody", 0
}

var scriptUserOnce = sync.OnceValue(func() bool {
	if _, err := osuser.Lookup(scriptUser); err == nil {
		return true
	}
	if os.Getuid() != 0 {
		return false
	}
	for _, argv := range [][]string{
		{"useradd", "--system", "--user-group", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", scriptUser},
		{"adduser", "-S", "-D", "-H", "-h", "/nonexistent", "-s", "/sbin/nologin", scriptUser},
	} {
		if p, err := exec.LookPath(argv[0]); err == nil {
			if exec.Command(p, argv[1:]...).Run() == nil {
				break
			}
		}
	}
	_, err := osuser.Lookup(scriptUser)
	return err == nil
})

func ensureScriptUser() bool { return scriptUserOnce() }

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
	user, nproc := r.scriptRunAs(sc.Privileged)
	argv, err := scriptArgv(sc.Interpreter, timeout, nproc, look)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	var out limitedBuffer
	out.max = itemOutputMax
	run := r.runIn
	if run == nil {
		run = runArgvEnvIn
	}
	code, err := run(ctx, user, argv, []string{"CF_SCRIPT=" + sc.Name}, strings.NewReader(scriptStdin(sc.Interpreter, sc.Content, sc.Args)), &out)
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

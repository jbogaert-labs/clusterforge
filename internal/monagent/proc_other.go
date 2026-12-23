//go:build !windows

package monagent

import (
	"os"
	"os/exec"
	"syscall"
)

// On other systems the monitoring agent is mainly for development: scripts
// run as the agent's own user, in their own process group.

var (
	powershellNames = []string{"pwsh"}
	pythonNames     = []string{"python3"}
	nodeNames       = []string{"node"}
)

func lookInterpreter(name string) (string, error) { return exec.LookPath(name) }

// scriptWorkDir is the working directory of scripts.
func scriptWorkDir() (string, error) { return os.TempDir(), nil }

const shellScripts = true

type groupGuard struct{}

func newGuard(bool) (procGuard, error) { return groupGuard{}, nil }

func (groupGuard) prepare(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return nil
}

func (groupGuard) started(*os.Process) error { return nil }

func (groupGuard) kill(p *os.Process) {
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	_ = p.Kill()
}

func (groupGuard) close() {}

func defaultDir() string { return "/etc/clusterforge/monagent" }

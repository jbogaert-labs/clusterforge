package monagent

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	powershellNames = []string{"powershell.exe", "pwsh.exe"}
	pythonNames     = []string{"python.exe", "python3.exe"}
)

const shellScripts = false

var procLogonUserW = windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")

const (
	logon32LogonService    = 5
	logon32ProviderDefault = 0
)

// jobGuard runs a script in a job object: a memory limit for the script and
// everything it starts, at most 32 processes, and all of them stop with the
// job. A script runs as the agent's own account; when the agent runs as
// SYSTEM, it runs as LOCAL SERVICE unless it is privileged.
type jobGuard struct {
	job   windows.Handle
	token windows.Token
}

func newGuard(privileged bool) (procGuard, error) {
	if privileged && !windows.GetCurrentProcessToken().IsElevated() {
		return nil, errors.New("this script was approved with the rights of SYSTEM, but the agent runs without them; reinstall it with -account system")
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("job object: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
		windows.JOB_OBJECT_LIMIT_JOB_MEMORY | windows.JOB_OBJECT_LIMIT_ACTIVE_PROCESS
	info.BasicLimitInformation.ActiveProcessLimit = 32
	info.JobMemoryLimit = scriptMemoryLimit
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("job limits: %w", err)
	}
	g := &jobGuard{job: job}
	if !privileged && runningAsSystem() {
		tok, err := logonLocalService()
		if err != nil {
			g.close()
			return nil, fmt.Errorf("signing in as LOCAL SERVICE for the script: %w", err)
		}
		g.token = tok
	}
	return g, nil
}

func (g *jobGuard) prepare(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if g.token != 0 {
		cmd.SysProcAttr.Token = syscall.Token(g.token)
	}
	return nil
}

func (g *jobGuard) started(p *os.Process) error {
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		return fmt.Errorf("opening the script process: %w", err)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	if err := windows.AssignProcessToJobObject(g.job, h); err != nil {
		return fmt.Errorf("limits for the script: %w", err)
	}
	return nil
}

func (g *jobGuard) kill(p *os.Process) {
	_ = windows.TerminateJobObject(g.job, 1)
	_ = p.Kill()
}

func (g *jobGuard) close() {
	if g.job != 0 {
		_ = windows.CloseHandle(g.job)
		g.job = 0
	}
	if g.token != 0 {
		_ = g.token.Close()
		g.token = 0
	}
}

func runningAsSystem() bool {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	return err == nil && u.User.Sid.IsWellKnown(windows.WinLocalSystemSid)
}

func logonLocalService() (windows.Token, error) {
	user, err := windows.UTF16PtrFromString("LocalService")
	if err != nil {
		return 0, err
	}
	domain, err := windows.UTF16PtrFromString("NT AUTHORITY")
	if err != nil {
		return 0, err
	}
	var tok windows.Token
	r, _, e := procLogonUserW.Call(uintptr(unsafe.Pointer(user)), uintptr(unsafe.Pointer(domain)), 0,
		logon32LogonService, logon32ProviderDefault, uintptr(unsafe.Pointer(&tok)))
	if r == 0 {
		if e == nil {
			e = errors.New("LogonUser failed")
		}
		return 0, e
	}
	return tok, nil
}

func defaultDir() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "ClusterForge", "monagent")
}

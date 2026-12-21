package monagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// ServiceName is the name of the Windows service.
const ServiceName = "cf-monagent"

const serviceDisplay = "ClusterForge Monitoring Agent"

// IsService says whether the service manager started this process.
func IsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

// RunService runs run as the Windows service until it is stopped.
func RunService(run func(ctx context.Context) error) error {
	return svc.Run(ServiceName, &handler{run: run})
}

type handler struct {
	run func(ctx context.Context) error
}

func (h *handler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.run(ctx) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case err := <-done:
			cancel()
			if err != nil {
				return true, 1
			}
			return false, 0
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case <-done:
				case <-time.After(15 * time.Second):
				}
				return false, 0
			}
		}
	}
}

// Install writes the configuration and installs and starts the service; an
// existing service is updated and restarted.
func Install(dir string, cfg Config) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := SaveConfig(dir, cfg); err != nil {
		return err
	}
	// Only SYSTEM and administrators may read the key.
	if out, err := exec.Command("icacls", dir, "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F").CombinedOutput(); err != nil {
		return fmt.Errorf("protecting %s: %v: %s", dir, err, out)
	}
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("service manager (run as administrator): %w", err)
	}
	defer func() { _ = m.Disconnect() }()
	conf := mgr.Config{DisplayName: serviceDisplay, StartType: mgr.StartAutomatic, DelayedAutoStart: true,
		Description: "Reads the monitoring items of this machine for ClusterForge and sends them over HTTPS."}
	s, err := m.OpenService(ServiceName)
	if err == nil {
		_, _ = s.Control(svc.Stop)
		waitState(s, svc.Stopped)
		old, err := s.Config()
		if err == nil {
			old.BinaryPathName = `"` + exe + `" service`
			old.DisplayName, old.StartType, old.DelayedAutoStart, old.Description = conf.DisplayName, conf.StartType, conf.DelayedAutoStart, conf.Description
			err = s.UpdateConfig(old)
		}
		if err != nil {
			_ = s.Close()
			return err
		}
	} else {
		if s, err = m.CreateService(ServiceName, exe, conf, "service"); err != nil {
			return err
		}
	}
	defer func() { _ = s.Close() }()
	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: time.Minute},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Minute},
	}, 86400)
	return s.Start()
}

// Uninstall stops and removes the service and the configuration.
func Uninstall(dir string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("service manager (run as administrator): %w", err)
	}
	defer func() { _ = m.Disconnect() }()
	s, err := m.OpenService(ServiceName)
	if err == nil {
		_, _ = s.Control(svc.Stop)
		waitState(s, svc.Stopped)
		err = s.Delete()
		_ = s.Close()
		if err != nil {
			return err
		}
	} else if !errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return err
	}
	return os.RemoveAll(dir)
}

func waitState(s *mgr.Service, want svc.State) {
	for range 30 {
		st, err := s.Query()
		if err != nil || st.State == want {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

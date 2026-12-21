package agent

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// cronLock neemt het slot van een job, zonder te wachten.
func cronLock(p string) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() { _ = f.Close() }, nil
}

// runCronCommand draait command met /bin/sh als name, met stdout en stderr
// naar out. Afloop van ctx stopt de hele procesgroep.
func runCronCommand(ctx context.Context, name, command string, out io.Writer) (int, error) {
	return runCronArgv(ctx, name, []string{"/bin/sh", "-c", command}, out)
}

// runCronArgv draait argv als name, zoals runCronCommand.
func runCronArgv(ctx context.Context, name string, argv []string, out io.Writer) (int, error) {
	return runArgvEnv(ctx, name, argv, nil, out)
}

// chownTo geeft een bestand aan een gebruiker en diens groep.
func chownTo(p, name string) error {
	u, err := user.Lookup(name)
	if err != nil {
		return err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	return os.Chown(p, uid, gid)
}

// runArgvEnv draait argv als name (leeg is de eigen gebruiker), met extra
// omgevingsvariabelen; afloop van ctx stopt de hele procesgroep.
func runArgvEnv(ctx context.Context, name string, argv, extra []string, out io.Writer) (int, error) {
	return runArgvEnvIn(ctx, name, argv, extra, nil, out)
}

// runArgvEnvIn is runArgvEnv with stdin: a script item reads its program
// from stdin, so no file has to be written for the user it runs as.
func runArgvEnvIn(ctx context.Context, name string, argv, extra []string, stdin io.Reader, out io.Writer) (int, error) {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.Stdin = stdin
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	env := []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}
	env = append(env, extra...)
	// Zonder naam draait het als de gebruiker van cf-agent zelf.
	var u *user.User
	var err error
	if name == "" {
		u, err = user.Current()
	} else {
		u, err = user.Lookup(name)
	}
	if err != nil {
		return -1, err
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	if uid != os.Getuid() {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
	}
	env = append(env, "HOME="+u.HomeDir, "USER="+u.Username, "LOGNAME="+u.Username, "SHELL=/bin/sh")
	cmd.Env = env
	cmd.Dir = "/"
	if fi, err := os.Stat(u.HomeDir); err == nil && fi.IsDir() {
		cmd.Dir = u.HomeDir
	}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exitErr):
		if code := exitErr.ExitCode(); code >= 0 {
			return code, nil
		}
		return -1, nil
	}
	return -1, err
}

// keepOwner geeft een herschreven bestand de eigenaar en groep van fi terug.
func keepOwner(p string, fi os.FileInfo) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && os.Getuid() == 0 {
		_ = os.Chown(p, int(st.Uid), int(st.Gid))
	}
}

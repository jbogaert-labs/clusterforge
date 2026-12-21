//go:build !linux

package agent

import (
	"context"
	"errors"
	"io"
	"os"
)

var errCronLinux = errors.New("beheerde cronjobs draaien alleen op Linux")

func cronLock(string) (func(), error) { return nil, errCronLinux }

func runCronCommand(context.Context, string, string, io.Writer) (int, error) { return -1, errCronLinux }

func runCronArgv(context.Context, string, []string, io.Writer) (int, error) { return -1, errCronLinux }

func runArgvEnv(context.Context, string, []string, []string, io.Writer) (int, error) {
	return -1, errCronLinux
}

func runArgvEnvIn(context.Context, string, []string, []string, io.Reader, io.Writer) (int, error) {
	return -1, errCronLinux
}

func chownTo(string, string) error { return errCronLinux }

func keepOwner(string, os.FileInfo) {}

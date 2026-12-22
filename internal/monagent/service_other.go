//go:build !windows

package monagent

import (
	"context"
	"errors"
)

// ServiceName is the name of the Windows service.
const ServiceName = "cf-monagent"

var errNoService = errors.New("installing as a service is only supported on Windows; use run")

// IsService is false outside Windows.
func IsService() bool { return false }

// RunService is not supported outside Windows.
func RunService(func(ctx context.Context) error) error { return errNoService }

// Install is not supported outside Windows.
func Install(string, Config, string) error { return errNoService }

// Uninstall is not supported outside Windows.
func Uninstall(string) error { return errNoService }

//go:build !linux && !freebsd

package agent

import (
	"errors"
	"time"
)

// monotonicNow is only implemented where cf-agent runs.
func monotonicNow() (time.Duration, error) {
	return 0, errors.New("geen monotone klok op dit systeem")
}

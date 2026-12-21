//go:build !windows

package monagent

import (
	"context"
	"fmt"
)

// The windows.* keys are only read on Windows.
func readNative(_ context.Context, name string, _ []string) (string, error) {
	return "", fmt.Errorf("%w: %s is only read on Windows", ErrUnsupported, name)
}

func systemName() string { return "" }

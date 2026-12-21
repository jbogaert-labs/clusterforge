package monagent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// outputMax bounds a value.
const outputMax = 64 << 10

// systemReader reads the keys of this machine: the windows.* keys, scripts
// and agent.ping.
type systemReader struct {
	log     *slog.Logger
	scripts *scriptRunner
	native  func(ctx context.Context, name string, params []string) (string, error)
}

func newSystemReader(log *slog.Logger) *systemReader {
	return &systemReader{log: log, scripts: newScriptRunner(), native: readNative}
}

// ErrUnsupported is a key this agent does not know.
var ErrUnsupported = errors.New("key not supported by cf-monagent")

func (r *systemReader) Read(ctx context.Context, it protocol.MonAgentItem) (string, error) {
	name, params := protocol.ParseItemKey(it.Key)
	switch {
	case name == protocol.ScriptItemKey:
		if it.Script == nil {
			return "", errors.New("cf.script without an approved script from ClusterForge")
		}
		if len(params) == 0 || params[0] != it.Script.Name {
			return "", errors.New("the script does not match the key")
		}
		sc := *it.Script
		sc.Args = params[1:]
		return r.scripts.run(ctx, &sc)
	case name == "agent.ping":
		return "1", nil
	case name == "agent.version" || name == "cf.monagent.version":
		return Version, nil
	case strings.HasPrefix(name, "windows."):
		v, err := r.native(ctx, name, params)
		if errors.Is(err, ErrUnsupported) {
			return "", fmt.Errorf("%w: %s", ErrUnsupported, name)
		}
		return v, err
	}
	return "", fmt.Errorf("%w: %s", ErrUnsupported, name)
}

// param gives parameter i or def when it is missing or empty.
func param(params []string, i int, def string) string {
	if i < len(params) && strings.TrimSpace(params[i]) != "" {
		return strings.TrimSpace(params[i])
	}
	return def
}

// ReadOnce reads one key with the readers of this system, for a check by
// hand.
func ReadOnce(ctx context.Context, key string) (string, error) {
	return newSystemReader(slog.Default()).Read(ctx, protocol.MonAgentItem{ID: key, Key: key})
}

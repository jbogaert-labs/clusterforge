package agent

import (
	"os"
	"path/filepath"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// selfExe is het pad waarmee systemd-run, een cron-unit of sshd de agent
// opnieuw start (run-exec, cron-run, sync-receive). Normaal is dat
// protocol.VerifyPath. Waar dat niet bestaat, gebruikt de agent het pad van
// de binary die nu draait (bug 8/12: op TrueNAS is de rootfs alleen-lezen
// en draait de agent uit /var/lib/clusterforge/bin of een pool, waardoor
// elke run faalde met "Failed to find executable /usr/local/bin/cf-agent").
// Tests vervangen het.
var selfExe = defaultSelfExe

func defaultSelfExe() string {
	return selfExeFrom(protocol.VerifyPath, os.Executable)
}

func selfExeFrom(std string, exe func() (string, error)) string {
	if fi, err := os.Stat(std); err == nil && !fi.IsDir() {
		return std
	}
	p, err := exe()
	if err != nil || p == "" {
		return std
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

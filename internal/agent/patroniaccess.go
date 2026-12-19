package agent

// Patroni draait als postgres en leest zijn config bij elke start. De
// verharding van ClusterForge zette die config tot v0.13.0 op root:root
// 0640: Patroni draaide gewoon door, maar startte na een herstart niet meer
// (PermissionError). Bij het starten van de agent, dus ook na een herstart
// van de node en na een agent-update, krijgt een Patroni-config van root
// die postgres niet kan lezen groep postgres en modus 0640. Stond Patroni
// daardoor op failed, dan start de agent hem opnieuw; meer verandert er
// niet.

import (
	"context"
	"os"
	"os/user"
	"strconv"
)

// Voor de tests: wie als root telt, de groep van postgres en chown.
var (
	patroniRootUID    = 0
	patroniGroupID    = lookupGroupID
	patroniChownGroup = func(path string, gid int) error { return os.Chown(path, -1, gid) }
)

func lookupGroupID(name string) (int, bool) {
	g, err := user.LookupGroup(name)
	if err != nil {
		return 0, false
	}
	id, err := strconv.Atoi(g.Gid)
	return id, err == nil
}

// patroniConfigAccess zet de config van Patroni leesbaar voor postgres en
// start een Patroni die daardoor faalde. Het geeft terug wat het deed.
func (a *Agent) patroniConfigAccess(ctx context.Context) []string {
	units := a.patroniUnits(ctx)
	u := units["patroni"]
	if u == nil || u["LoadState"] != "loaded" {
		return nil
	}
	file := a.patroniFile(u)
	if file == "" {
		return nil
	}
	gid, ok := patroniGroupID("postgres")
	if !ok {
		return nil
	}
	p, err := a.path(file)
	if err != nil {
		return nil
	}
	fi, err := os.Stat(p)
	if err != nil {
		return nil
	}
	fuid, fgid, ok := fileOwner(fi)
	perm := fi.Mode().Perm()
	// Alleen een bestand van root dat postgres niet kan lezen; van een
	// andere eigenaar of leesbaar voor iedereen blijft het zoals het is.
	if !ok || fuid != patroniRootUID || perm&0o004 != 0 || (fgid == gid && perm&0o040 != 0) {
		return nil
	}
	if err := patroniChownGroup(p, gid); err != nil {
		a.Log.Error("Patroni-config: groep postgres zetten mislukt", "file", file, "err", err)
		return nil
	}
	if err := os.Chmod(p, 0o640); err != nil {
		a.Log.Error("Patroni-config: modus 0640 zetten mislukt", "file", file, "err", err)
		return nil
	}
	did := []string{file + ": groep postgres, 0640 (was " + strconv.FormatUint(uint64(perm), 8) + ")"}
	if u["ActiveState"] == "failed" {
		_, _ = a.dbRun(ctx, "systemctl", "reset-failed", "patroni.service")
		if _, err := a.dbRun(ctx, "systemctl", "start", "--no-block", "patroni.service"); err != nil {
			a.Log.Error("Patroni opnieuw starten mislukt", "err", err)
		} else {
			did = append(did, "patroni.service opnieuw gestart")
		}
	}
	a.Log.Warn("Patroni kon zijn config niet lezen; hersteld", "done", did)
	return did
}

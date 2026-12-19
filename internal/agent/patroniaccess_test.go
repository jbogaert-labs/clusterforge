package agent

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// 19/12: op vijf prod-nodes stond /etc/patroni/clusterforge.yml op
// root:root 0640 en startte Patroni (User=postgres) na een herstart niet.
func TestPatroniConfigAccess(t *testing.T) {
	const pgGID = 4242
	for _, tc := range []struct {
		name   string
		mode   os.FileMode
		gid    int // -1: een andere groep dan postgres; anders al postgres
		active string
		fix    bool
		start  bool
	}{
		{name: "root:root 0640, Patroni failed", mode: 0o640, gid: -1, active: "failed", fix: true, start: true},
		{name: "root:root 0600, Patroni draait", mode: 0o600, gid: -1, active: "active", fix: true},
		{name: "al root:postgres 0640", mode: 0o640, gid: pgGID, active: "failed"},
		{name: "leesbaar voor iedereen", mode: 0o644, gid: -1, active: "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			conf := filepath.Join(root, "etc/patroni/clusterforge.yml")
			if err := os.MkdirAll(filepath.Dir(conf), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(conf, []byte("scope: pg\n"), tc.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(conf, tc.mode); err != nil {
				t.Fatal(err)
			}
			fi, _ := os.Stat(conf)
			uid, fileGID, _ := fileOwner(fi)

			oldRoot, oldGroup, oldChown := patroniRootUID, patroniGroupID, patroniChownGroup
			t.Cleanup(func() { patroniRootUID, patroniGroupID, patroniChownGroup = oldRoot, oldGroup, oldChown })
			patroniRootUID = uid
			patroniGroupID = func(string) (int, bool) { return pgGID, true }
			// Echte chown naar een vreemde groep kan de test niet; het
			// bestand "verhuist" in deze nep naar pgGID.
			chowned := -1
			patroniChownGroup = func(path string, gid int) error {
				if path != conf {
					t.Errorf("chown %s, verwacht %s", path, conf)
				}
				chowned = gid
				return nil
			}
			if tc.gid >= 0 {
				// Het bestand heeft al groep postgres: laat fileOwner dat zien
				// door pgGID gelijk te maken aan de echte groep.
				patroniGroupID = func(string) (int, bool) { return fileGID, true }
			}

			var calls []string
			a := &Agent{Root: root, Log: slog.New(slog.DiscardHandler), Exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
				calls = append(calls, name+" "+strings.Join(args, " "))
				if name == "systemctl" && args[0] == "show" {
					return []byte("Id=patroni.service\nLoadState=loaded\nActiveState=" + tc.active +
						"\nExecStart={ path=/usr/bin/patroni ; argv[]=/usr/bin/patroni /etc/patroni/clusterforge.yml ; ignore_errors=no }\nEnvironment=\n\n" +
						"Id=etcd.service\nLoadState=loaded\nActiveState=active\n"), nil
				}
				return nil, nil
			}}
			did := a.patroniConfigAccess(context.Background())

			fi, _ = os.Stat(conf)
			if tc.fix {
				if chowned < 0 || len(did) == 0 {
					t.Fatalf("niet hersteld: chown %d, did %v", chowned, did)
				}
				if fi.Mode().Perm() != 0o640 {
					t.Errorf("modus %o, verwacht 640", fi.Mode().Perm())
				}
			} else {
				if chowned >= 0 || len(did) > 0 {
					t.Fatalf("onnodig hersteld: chown %d, did %v", chowned, did)
				}
				if fi.Mode().Perm() != tc.mode {
					t.Errorf("modus veranderd naar %o", fi.Mode().Perm())
				}
			}
			started := slices.Contains(calls, "systemctl start --no-block patroni.service")
			if started != tc.start {
				t.Errorf("Patroni gestart = %v, verwacht %v (%v)", started, tc.start, calls)
			}
		})
	}
}

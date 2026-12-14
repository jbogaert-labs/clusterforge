package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func cfgWrite(t *testing.T, root, p, data string) {
	t.Helper()
	full := filepath.Join(root, p)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(data), 0o640); err != nil {
		t.Fatal(err)
	}
}

func cfgRequest(t *testing.T, req protocol.ConfigBackupRequest) []byte {
	t.Helper()
	body, _ := json.Marshal(req)
	data, _ := json.Marshal(protocol.Envelope{V: protocol.Version, Type: protocol.TypeConfigBackupRequest, TS: time.Now(), Body: body})
	return data
}

func TestConfigBackupCollect(t *testing.T) {
	root := t.TempDir()
	cfgWrite(t, root, "etc/pve/storage.cfg", "dir: local\n\tpath /var/lib/vz\n")
	cfgWrite(t, root, "etc/pve/.members", "virtueel")
	cfgWrite(t, root, "etc/pve/nodes/pve1/lrm_status", "verandert steeds")
	cfgWrite(t, root, "etc/pve/nodes/pve1/qemu-server/100.conf", "memory: 2048\n")
	cfgWrite(t, root, "etc/pve/priv/authkey.key", "geheim")
	cfgWrite(t, root, "etc/pve/priv/lock/ha_agent_pve1_lock/x", "slot")
	cfgWrite(t, root, "etc/network/interfaces", "auto vmbr0\n")
	cfgWrite(t, root, "etc/shadow", "root:$6$hash")
	if err := os.Symlink("/etc/pve/nodes/pve1/qemu-server", filepath.Join(root, "etc/pve/qemu-server")); err != nil {
		t.Fatal(err)
	}
	a := &Agent{Root: root}
	res := a.handleConfigBackup(cfgRequest(t, protocol.ConfigBackupRequest{Op: protocol.ConfigBackupOpCollect,
		Paths: []string{"/etc/pve", "/etc/network/interfaces", "/etc/niet-er"}}))
	if res.Error != "" {
		t.Fatal(res.Error)
	}
	if !slices.Equal(res.Missing, []string{"/etc/niet-er"}) {
		t.Fatalf("missing %v", res.Missing)
	}
	gz, err := gzip.NewReader(bytes.NewReader(res.Archive))
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	got := map[string]string{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		if h.Typeflag == tar.TypeSymlink {
			got[h.Name] = "->" + h.Linkname
		} else {
			got[h.Name] = string(b)
		}
	}
	want := map[string]string{
		"etc/pve/storage.cfg":                     "dir: local\n\tpath /var/lib/vz\n",
		"etc/pve/nodes/pve1/qemu-server/100.conf": "memory: 2048\n",
		"etc/pve/priv/authkey.key":                "geheim",
		"etc/pve/qemu-server":                     "->/etc/pve/nodes/pve1/qemu-server",
		"etc/network/interfaces":                  "auto vmbr0\n",
	}
	if len(got) != len(want) || res.Files != len(want) {
		t.Fatalf("bestanden %v (files %d)", got, res.Files)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, wil %q", k, got[k], v)
		}
	}

	// Buiten de toegelaten mappen of een wachtwoordbestand: geweigerd.
	for _, p := range []string{"/var/lib/x", "/etc/shadow", "/etc/../root", "relatief"} {
		res := a.handleConfigBackup(cfgRequest(t, protocol.ConfigBackupRequest{Op: protocol.ConfigBackupOpCollect, Paths: []string{p}}))
		if res.Error == "" {
			t.Errorf("%s niet geweigerd", p)
		}
	}
	// /etc als geheel slaat shadow over.
	res = a.handleConfigBackup(cfgRequest(t, protocol.ConfigBackupRequest{Op: protocol.ConfigBackupOpCollect, Paths: []string{"/etc"}}))
	if res.Error != "" || bytes.Contains(res.Archive, []byte("$6$hash")) {
		t.Fatalf("shadow ging mee of fout %q", res.Error)
	}
}

func TestConfigBackupRestore(t *testing.T) {
	root := t.TempDir()
	cfgWrite(t, root, "etc/network/interfaces", "nieuw\n")
	a := &Agent{Root: root}
	res := a.handleConfigBackup(cfgRequest(t, protocol.ConfigBackupRequest{Op: protocol.ConfigBackupOpRestore, Files: []protocol.ConfigFile{
		{Path: "/etc/network/interfaces", Mode: 0o644, UID: os.Getuid(), GID: os.Getgid(), Data: []byte("oud\n")},
		{Path: "/etc/hosts.d/extra", Data: []byte("127.0.0.1 x\n")},
		{Path: "/etc/pve/storage.cfg", Data: []byte("dir: local\n")},
	}}))
	if res.Error != "" || len(res.Restored) != 3 {
		t.Fatalf("%+v", res)
	}
	for _, r := range res.Restored {
		if r.Error != "" {
			t.Fatalf("%s: %s", r.Path, r.Error)
		}
	}
	b, _ := os.ReadFile(filepath.Join(root, "etc/network/interfaces"))
	if string(b) != "oud\n" {
		t.Fatalf("interfaces = %q", b)
	}
	if fi, _ := os.Stat(filepath.Join(root, "etc/network/interfaces")); fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if res.Restored[0].Saved == "" || res.Restored[1].Saved != "" {
		t.Fatalf("saved %+v", res.Restored)
	}
	old, _ := os.ReadFile(filepath.Join(root, res.Restored[0].Saved))
	if string(old) != "nieuw\n" {
		t.Fatalf("kopie = %q", old)
	}
	res = a.handleConfigBackup(cfgRequest(t, protocol.ConfigBackupRequest{Op: protocol.ConfigBackupOpRestore, Files: []protocol.ConfigFile{{Path: "/etc/shadow", Data: []byte("x")}}}))
	if res.Error == "" {
		t.Fatal("shadow terugzetten niet geweigerd")
	}
}

func TestConfigFileReadWrite(t *testing.T) {
	root := t.TempDir()
	cfgWrite(t, root, "etc/nginx/nginx.conf", "events {}\n")
	var ran []string
	fail := false
	a := &Agent{Root: root, Exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		if fail && name == "nginx" {
			return []byte("nginx: [emerg] unknown directive password=geheim"), errors.New("exit status 1")
		}
		return []byte("ok"), nil
	}}
	res := a.handleConfigBackup(cfgRequest(t, protocol.ConfigBackupRequest{Op: protocol.ConfigOpRead, Paths: []string{"/etc/nginx/nginx.conf"}}))
	if res.Error != "" || res.File == nil || !res.File.Exists || string(res.File.Data) != "events {}\n" || res.File.SHA256 == "" {
		t.Fatalf("lezen: %+v", res)
	}
	sha := res.File.SHA256
	write := func(expect, data string) protocol.ConfigBackupResponse {
		return a.handleConfigBackup(cfgRequest(t, protocol.ConfigBackupRequest{Op: protocol.ConfigOpWrite, Expect: expect, Validate: "nginx", Reload: "nginx",
			Files: []protocol.ConfigFile{{Path: "/etc/nginx/nginx.conf", Data: []byte(data)}}}))
	}
	if r := write("verkeerd", "x"); r.Error == "" || !strings.Contains(r.Error, "intussen veranderd") {
		t.Fatalf("verwachte inhoud niet gecontroleerd: %+v", r)
	}
	// Controle faalt: de oude inhoud staat terug, geen herladen.
	fail = true
	r := write(sha, "kapot\n")
	b, _ := os.ReadFile(filepath.Join(root, "etc/nginx/nginx.conf"))
	if !r.RolledBack || string(b) != "events {}\n" || r.Reloaded || strings.Contains(r.Output, "geheim") {
		t.Fatalf("terugdraaien: %+v %q", r, b)
	}
	// Geslaagd: geschreven, gecontroleerd en herladen.
	fail = false
	ran = nil
	r = write(sha, "events { worker_connections 512; }\n")
	b, _ = os.ReadFile(filepath.Join(root, "etc/nginx/nginx.conf"))
	if r.Error != "" || !r.Reloaded || string(b) != "events { worker_connections 512; }\n" || len(ran) != 2 || ran[0] != "nginx -t" || ran[1] != "systemctl reload nginx" {
		t.Fatalf("schrijven: %+v %q %v", r, b, ran)
	}
	if r.Restored[0].Saved == "" {
		t.Fatal("geen kopie vooraf")
	}
	old, _ := os.ReadFile(filepath.Join(root, r.Restored[0].Saved))
	if string(old) != "events {}\n" {
		t.Fatalf("kopie %q", old)
	}
	// Nieuw bestand: expect none.
	r = a.handleConfigBackup(cfgRequest(t, protocol.ConfigBackupRequest{Op: protocol.ConfigOpWrite, Expect: "none",
		Files: []protocol.ConfigFile{{Path: "/etc/motd", Data: []byte("hallo\n")}}}))
	if r.Error != "" {
		t.Fatal(r.Error)
	}
}

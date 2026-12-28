package agent

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMoreLinuxItems(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("/proc/stat", "cpu  1 2 3\nintr 12345 0 1\nctxt 6789\n")
	write("/var/lib/dpkg/status", "Package: bash\nStatus: install ok installed\nVersion: 5.2-1\nArchitecture: amd64\nInstalled-Size: 10\n\nPackage: gone\nStatus: deinstall ok config-files\nVersion: 1\n\n")
	write("/tmp/f", "hello\n")
	utmp := make([]byte, 3*utmpSize)
	binary.LittleEndian.PutUint32(utmp[0:], utmpUserProcess)
	binary.LittleEndian.PutUint32(utmp[utmpSize:], 2)
	binary.LittleEndian.PutUint32(utmp[2*utmpSize:], utmpUserProcess)
	write("/var/run/utmp", string(utmp))

	r := &itemReader{root: root}
	get := func(key string, p ...string) string {
		t.Helper()
		v, err := nativeItems[key](context.Background(), r, p)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return v
	}
	if v := get("system.cpu.intr"); v != "12345" {
		t.Fatalf("intr %s", v)
	}
	if v := get("system.cpu.switches"); v != "6789" {
		t.Fatalf("ctxt %s", v)
	}
	if v := get("system.users.num"); v != "2" {
		t.Fatalf("users %s", v)
	}
	var pk []pkg
	if err := json.Unmarshal([]byte(get("system.sw.packages.get")), &pk); err != nil || len(pk) != 1 || pk[0].Name != "bash" || pk[0].Size != 10240 {
		t.Fatalf("packages %+v %v", pk, err)
	}
	// The count is of the installed packages only, and of all of them
	// whatever a list is asked for.
	if v := get("cf.packages.installed"); v != "1" {
		t.Fatalf("installed packages %s", v)
	}
	if v := get("system.sw.packages.get", "^zsh$"); v != "[]" {
		t.Fatalf("packages by name %s", v)
	}
	// cksum(1) of "hello\n" is 3015617425.
	if v := get("vfs.file.cksum", "/tmp/f"); v != "3015617425" {
		t.Fatalf("cksum %s", v)
	}
	if v := get("vfs.file.cksum", "/tmp/f", "sha256"); !strings.HasPrefix(v, "5891b5b522") {
		t.Fatalf("sha256 %s", v)
	}
	// A node without dpkg has no packages to count: the count does not
	// apply there, and the list is empty as before.
	none := &itemReader{root: t.TempDir()}
	var na itemNotApplicable
	if v, err := nativeItems["cf.packages.installed"](context.Background(), none, nil); !errors.As(err, &na) {
		t.Fatalf("without dpkg: %q %v", v, err)
	}
	if v, err := nativeItems["system.sw.packages.get"](context.Background(), none, nil); err != nil || v != "[]" {
		t.Fatalf("list without dpkg: %q %v", v, err)
	}
}

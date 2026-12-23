package crowdsec

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// fakeAllowlistCscli is a cscli that keeps allowlists as files: one value
// per line in <dir>/<name>, and <dir>/<name>.console for a list that the
// Console manages. It prints JSON like cscli does.
const fakeAllowlistCscli = `D=$CFTEST_AL
[ "$1" = allowlists ] || exit 0
cmd=$2; name=$3
json_items() { local first=1; printf '"items": ['; while read -r v; do [ -z "$v" ] && continue; [ $first = 1 ] || printf ','; first=0; printf '{"value": "%s"}' "$v"; done < "$D/$1"; printf ']'; }
case $cmd in
list)
  printf '['; first=1
  for f in "$D"/*; do case $f in *.console) continue;; esac; [ -f "$f" ] || continue; [ $first = 1 ] || printf ','; first=0; printf '{"name": "%s"}' "$(basename "$f")"; done
  printf ']\n' ;;
inspect)
  [ -f "$D/$name" ] || exit 1
  printf '{"name": "%s", ' "$name"; [ -f "$D/$name.console" ] && printf '"console_managed": true, '; json_items "$name"; printf '}\n' ;;
create) [ -f "$D/$name" ] && exit 1; : > "$D/$name" ;;
add) shift 3; for v in "$@"; do case $v in -*) break;; esac; grep -qxF "$v" "$D/$name" || echo "$v" >> "$D/$name"; done ;;
remove) shift 3; for v in "$@"; do grep -vxF "$v" "$D/$name" > "$D/$name.t" || true; mv "$D/$name.t" "$D/$name"; done ;;
delete) rm -f "$D/$name" "$D/$name.console" ;;
esac`

// The script keeps an allowlist with the whitelist, takes over a list made
// by hand that it covers, and leaves other lists alone.
func TestScriptAllowlist(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	root := t.TempDir()
	al := filepath.Join(root, "al")
	if err := os.MkdirAll(al, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(al, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// By hand: the CDN ranges (covered), one with a pentest address of its
	// own, and one from the Console.
	write("cdn", "203.0.113.0/24\n198.51.100.0/24\n")
	write("pentest", "203.0.113.0/24\n192.0.2.66\n")
	write("console", "198.51.100.0/24\n")
	write("console.console", "")
	// A value ClusterForge set before and no longer wants.
	write(allowlistName, "10.0.0.0/8\n100.64.0.0/10\n")

	var b strings.Builder
	writeAllowlist(&b, []string{"10.0.0.0/8", "203.0.113.0/24", "198.51.100.0/24"})
	bin := filepath.Join(root, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "cscli"), []byte("#!/bin/bash\n"+fakeAllowlistCscli+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", "set -euo pipefail\n"+b.String())
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CFTEST_AL="+al)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	read := func(name string) []string {
		b, err := os.ReadFile(filepath.Join(al, name))
		if err != nil {
			return nil
		}
		v := strings.Fields(string(b))
		sort.Strings(v)
		return v
	}
	if got := strings.Join(read(allowlistName), " "); got != "10.0.0.0/8 198.51.100.0/24 203.0.113.0/24" {
		t.Errorf("own list: %s\n%s", got, out)
	}
	if read("cdn") != nil {
		t.Errorf("covered list not taken over\n%s", out)
	}
	if read("pentest") == nil || read("console") == nil {
		t.Errorf("a list with own addresses or from the Console was removed\n%s", out)
	}
	// Again: nothing changes.
	again := exec.Command("bash", "-c", "set -euo pipefail\n"+b.String())
	again.Env = cmd.Env
	out, err = again.CombinedOutput()
	if err != nil || strings.Contains(string(out), "  + ") || strings.Contains(string(out), "  - ") {
		t.Fatalf("second run changed something: %v\n%s", err, out)
	}
}

// Without allowlists (CrowdSec before 1.6.6) the script goes on.
func TestScriptAllowlistOldCrowdSec(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "cscli"), []byte("#!/bin/bash\necho 'unknown command \"allowlists\"' >&2; exit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	writeAllowlist(&b, DefaultWhitelist)
	cmd := exec.Command("bash", "-c", "set -euo pipefail\n"+b.String())
	cmd.Env = append(os.Environ(), "PATH="+root+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "1.6.6") {
		t.Fatalf("%v\n%s", err, out)
	}
}

package commands

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestStrict(t *testing.T) {
	const pre = strictPrelude
	for in, want := range map[string]string{
		"false\necho ok\n":                  pre + "false\necho ok\n",
		"#!/bin/bash\nfalse\n":              "#!/bin/bash\n" + pre + "false\n",
		"#!/usr/bin/env bash\nfalse\n":      "#!/usr/bin/env bash\n" + pre + "false\n",
		"#!/bin/sh":                         "#!/bin/sh\n" + pre,
		"#!/bin/bash\n\nfalse\n":            "#!/bin/bash\n" + pre + "\nfalse\n",
		"#!/usr/bin/python3\nprint('x')\n":  "#!/usr/bin/python3\nprint('x')\n",
		"#!/usr/bin/env python3\nprint()\n": "#!/usr/bin/env python3\nprint()\n",
	} {
		if got := Strict(in); got != want {
			t.Errorf("Strict(%q) = %q, wil %q", in, got, want)
		}
	}
}

// TestStrictPipe: een fout vooraan in een pijp laat het script falen (geen
// "Gelukt" meer bij "apt-get upgrade | tail"), in bash en in sh.
func TestStrictPipe(t *testing.T) {
	for _, sh := range []string{"bash", "sh"} {
		path, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		out, err := exec.Command(path, "-c", Strict("false | cat\necho verder\n")).CombinedOutput()
		if strings.Contains(string(out), "verder") {
			// sh zonder pipefail (oude dash): dan is het zoals voorheen.
			if sh == "bash" {
				t.Errorf("%s: de pijp faalde niet: %v %s", sh, err, out)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: het script hoort te falen", sh)
		}
		if out, err := exec.Command(path, "-c", Strict("true | cat\necho ok\n")).CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != "ok" {
			t.Errorf("%s: %v %s", sh, err, out)
		}
	}
}

// TestRunDefaultNotStrict: zonder stop_on_error krijgt het script niets
// ervoor (7/12): een pijp met grep -q zoals has_ip in platform-bijwerken.sh
// en een fout midden in het script gedragen zich zoals geschreven.
func TestRunDefaultNotStrict(t *testing.T) {
	var p params
	if err := json.Unmarshal([]byte(`{"script":"x"}`), &p); err != nil || p.StopOnError {
		t.Fatalf("oude taak zonder veld hoort niet strikt te zijn: %+v %v", p, err)
	}
	script := "#!/bin/sh\nset -u\nhas() { yes | grep -q y; }\nhas && echo ja\nfalse\necho verder\n"
	for _, sh := range []string{"bash", "sh"} {
		path, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		out, err := exec.Command(path, "-c", script).CombinedOutput()
		if err != nil || !strings.Contains(string(out), "ja") || !strings.Contains(string(out), "verder") {
			t.Errorf("%s: %v %s", sh, err, out)
		}
	}
}

// TestStrictStopLine: bugs 7/12 punt 3. Stopt een strikt script, dan zegt
// de uitvoer waar: in bash de regel (zoals in de editor) en het commando,
// in sh de exitcode.
func TestStrictStopLine(t *testing.T) {
	script := "echo a\nf() {\n  [ -n \"\" ] && echo x\n}\nf\necho niet\n"
	if path, err := exec.LookPath("bash"); err == nil {
		out, err := exec.Command(path, "-c", Strict("#!/bin/bash\n"+script)).CombinedOutput()
		if err == nil || strings.Contains(string(out), "niet") || !strings.Contains(string(out), StrictStopMarker+" op regel 6 (exitcode 1)") {
			t.Errorf("bash: %v %s", err, out)
		}
		out, err = exec.Command(path, "-c", Strict("echo a\ngrep -q zzz /dev/null\necho niet\n")).CombinedOutput()
		if err == nil || !strings.Contains(string(out), "op regel 2 (exitcode 1): grep -q zzz /dev/null") {
			t.Errorf("bash zonder shebang: %v %s", err, out)
		}
		out, err = exec.Command(path, "-c", Strict("echo a\nif false; then :; fi\ngrep -q zzz /dev/null || true\necho ok\n")).CombinedOutput()
		if err != nil || strings.Contains(string(out), StrictStopMarker) || !strings.Contains(string(out), "ok") {
			t.Errorf("bash zonder fout: %v %s", err, out)
		}
	}
	if path, err := exec.LookPath("dash"); err == nil {
		out, err := exec.Command(path, "-c", Strict(script)).CombinedOutput()
		if err == nil || strings.Contains(string(out), "niet") || !strings.Contains(string(out), StrictStopMarker+" (exitcode 1)") {
			t.Errorf("dash: %v %s", err, out)
		}
		out, err = exec.Command(path, "-c", Strict("echo ok\n")).CombinedOutput()
		if err != nil || strings.Contains(string(out), StrictStopMarker) {
			t.Errorf("dash zonder fout: %v %s", err, out)
		}
	}
}

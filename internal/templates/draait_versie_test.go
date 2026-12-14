package templates

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDraaitVersieNaHerstart (backlog 289): cssthema en VaultX wachten na
// een herstart tot ze gezond antwoorden; lukt dat niet, dan faalt
// restart-if-changed en stopt de rollende uitrol op deze node. Een gestopte
// dienst wordt niet gecontroleerd (try-restart start hem niet).
func TestDraaitVersieNaHerstart(t *testing.T) {
	tpl, c := ctContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	ct := newCTNode(t, files[ctCtl], files[ctBase], "SECRET_KEY="+ctSecret+"\n", "abc123", "cssthema", 5433)

	vtpl, vc := vxContext(t, nil)
	vfiles, _ := npmFiles(t, vtpl, vc)
	vx := newVXNode(t, vfiles[vxCtl], "", vfiles[vxBase], "SECRET_KEY="+vxSecret+"\n", "abc123", "", "vaultx")

	type node struct {
		naam string
		dir  string
		run  func(...string) (string, error)
		unit string
	}
	for _, n := range []node{
		{"cssthema", ct.dir, ct.run, "cf-cssthema-api"},
		{"vaultx", vx.dir, vx.run, "cf-vaultx"},
	} {
		t.Run(n.naam, func(t *testing.T) {
			_ = os.Remove(filepath.Join(n.dir, "gezond"))
			out, err := n.run("restart-if-changed")
			if err == nil || !strings.Contains(out, "antwoordt niet gezond") || !strings.Contains(out, "abc123") {
				t.Fatalf("ongezond na herstart moet falen: %v\n%s", err, out)
			}
			write(t, map[string]string{filepath.Join(n.dir, "gezond"): ""})
			out, err = n.run("restart-if-changed")
			if err != nil || !strings.Contains(out, "draait commit abc123 en is gezond") {
				t.Fatalf("gezond na herstart: %v\n%s", err, out)
			}
			b, _ := os.ReadFile(filepath.Join(n.dir, "log"))
			if !strings.Contains(string(b), "try-restart "+n.unit) {
				t.Errorf("geen herstart van %s:\n%s", n.unit, b)
			}
			// Een gestopte dienst: geen herstart-controle.
			stub := filepath.Join(n.dir, "bin", "systemctl")
			write(t, map[string]string{stub: "#!/bin/sh\ncase \"$*\" in\n\"is-active --quiet " + n.unit + "\") exit 3 ;;\n*) exit 0 ;;\nesac\n"})
			if err := os.Chmod(stub, 0o755); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(filepath.Join(n.dir, "gezond"))
			if out, err := n.run("restart-if-changed"); err != nil || strings.Contains(out, "gezond") {
				t.Fatalf("gestopte dienst: %v\n%s", err, out)
			}
		})
	}
}

// TestAuthentikDraaitVersie (backlog 290): na een herstart wacht Authentik
// tot de server van het cluster op het nieuwe image draait en
// /-/health/ready/ antwoordt; anders faalt restart-if-changed.
func TestAuthentikDraaitVersie(t *testing.T) {
	tpl, c := akContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	ctl := files["/usr/local/lib/clusterforge/authentik-ctl.sh"]
	img := fmt.Sprintf("ghcr.io/goauthentik/server:%v", c.Params["version"])
	n := newAKNode(t, ctl, "ak-01", "")
	write(t, map[string]string{filepath.Join(n.bin, "curl"): "#!/bin/sh\n[ -f \"$CF_TEST_DIR/gezond\" ]\n"})
	env := []string{"CF_AK_READY_WAIT=2", "CF_AK_SLEEP=0"}
	// Gezond, maar nog het oude image: faalt.
	n.container("srv", map[string]string{"image": "ghcr.io/goauthentik/server:2024.1", "project": "cf-authentik", "running": ""})
	write(t, map[string]string{filepath.Join(n.dir, "gezond"): ""})
	if out, err := n.run(env, "restart-if-changed"); err == nil || !strings.Contains(out, "antwoordt niet gezond") {
		t.Fatalf("oud image moet falen: %v\n%s", err, out)
	}
	// Nieuw image, niet gezond: faalt.
	n.container("srv", map[string]string{"image": img})
	_ = os.Remove(filepath.Join(n.dir, "gezond"))
	if out, err := n.run(env, "restart-if-changed"); err == nil {
		t.Fatalf("ongezond moet falen:\n%s", out)
	}
	// Nieuw image en gezond: lukt.
	write(t, map[string]string{filepath.Join(n.dir, "gezond"): ""})
	out, err := n.run(env, "restart-if-changed")
	if err != nil || !strings.Contains(out, "draait en is gezond") {
		t.Fatalf("gezond: %v\n%s", err, out)
	}
	if !strings.Contains(n.log(), "systemctl try-restart cf-authentik") {
		t.Errorf("geen herstart:\n%s", n.log())
	}
}

// TestAuthentikStatusImage (backlog 310): status zegt welk image de server
// van het cluster draait, tegenover het recept.
func TestAuthentikStatusImage(t *testing.T) {
	tpl, c := akContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	n := newAKNode(t, files["/usr/local/lib/clusterforge/authentik-ctl.sh"], "ak-01", "")
	img := fmt.Sprintf("ghcr.io/goauthentik/server:%v", c.Params["version"])
	stub := func(ps string) {
		write(t, map[string]string{filepath.Join(n.bin, "docker"): "#!/bin/sh\n[ \"$1\" = ps ] && printf '" + ps + "'\nexit 0\n"})
		if err := os.Chmod(filepath.Join(n.bin, "docker"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stub(img + " cf-authentik server\\n" + img + " cf-authentik worker\\n")
	if out, _ := n.run(nil, "status"); !strings.Contains(out, "draait:     "+img+" (zoals het recept)") {
		t.Errorf("zelfde image:\n%s", out)
	}
	stub("ghcr.io/goauthentik/server:2024.1 cf-authentik server\\n")
	if out, _ := n.run(nil, "status"); !strings.Contains(out, "NIET "+img) {
		t.Errorf("ander image:\n%s", out)
	}
	stub("")
	if out, _ := n.run(nil, "status"); !strings.Contains(out, "geen server van het cluster") {
		t.Errorf("geen server:\n%s", out)
	}
}

// TestStatusDraaitGebouwd (backlog 311): status van cssthema en VaultX zegt
// of de dienst na de laatste build gestart is.
func TestStatusDraaitGebouwd(t *testing.T) {
	tpl, c := ctContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	ct := newCTNode(t, files[ctCtl], files[ctBase], "SECRET_KEY="+ctSecret+"\n", "abc123", "cssthema", 5433)
	vtpl, vc := vxContext(t, nil)
	vfiles, _ := npmFiles(t, vtpl, vc)
	vx := newVXNode(t, vfiles[vxCtl], "", vfiles[vxBase], "SECRET_KEY="+vxSecret+"\n", "abc123", "", "vaultx")
	for _, n := range []struct {
		naam, dir string
		run       func(...string) (string, error)
	}{{"cssthema", ct.dir, ct.run}, {"vaultx", vx.dir, vx.run}} {
		t.Run(n.naam, func(t *testing.T) {
			stub := filepath.Join(n.dir, "bin", "systemctl")
			setStart := func(when string) {
				write(t, map[string]string{stub: "#!/bin/sh\ncase \"$*\" in\n\"show -p ActiveEnterTimestamp --value \"*) echo '" + when + "' ;;\nesac\nexit 0\n"})
				if err := os.Chmod(stub, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			// Gestart een uur voor de build: herstart nodig.
			gebouwd := filepath.Join(n.dir, "state", "gebouwd")
			now := time.Now()
			if err := os.Chtimes(gebouwd, now, now); err != nil {
				t.Fatal(err)
			}
			setStart(now.Add(-time.Hour).Format("Mon 2006-01-02 15:04:05 MST"))
			if out, _ := n.run("status"); !strings.Contains(out, "gebouwd na de laatste start") {
				t.Errorf("start voor de build:\n%s", out)
			}
			setStart(now.Add(time.Minute).Format("Mon 2006-01-02 15:04:05 MST"))
			if out, _ := n.run("status"); !strings.Contains(out, "de gebouwde commit, gestart") {
				t.Errorf("start na de build:\n%s", out)
			}
		})
	}
}

// TestHomepageStatusDraait (backlog 316): status van de homepage zegt of de
// api na de laatste build gestart is en of het versiebestand klopt.
func TestHomepageStatusDraait(t *testing.T) {
	tpl, c := hpContext(t, nil)
	files, _ := npmFiles(t, tpl, c)
	commit := "0123456789abcdef0123456789abcdef01234567"
	n := newHPNode(t, files[hpCtl], "POSTGRES_HOST=127.0.0.1\nPOSTGRES_PORT=1\nPOSTGRES_USER=x\nPOSTGRES_PASSWORD=Wacht~woord.123\nPOSTGRES_DB=x\n", "", commit, "x", 1)
	stub := filepath.Join(n.dir, "bin", "sysctl-start")
	setStart := func(when string) {
		write(t, map[string]string{stub: "#!/bin/sh\ncase \"$*\" in\n\"show -p ActiveEnterTimestamp --value \"*) echo '" + when + "' ;;\nis-active*) exit 3 ;;\nesac\nexit 0\n"})
		if err := os.Chmod(stub, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	n.env = append(n.env, "CF_HP_SYSTEMCTL="+stub)
	write(t, map[string]string{filepath.Join(n.dir, "etc", "versie"): "versie=main\ncommit=" + commit + "\n"})
	gebouwd := filepath.Join(n.dir, "state", "gebouwd")
	now := time.Now()
	if err := os.Chtimes(gebouwd, now, now); err != nil {
		t.Fatal(err)
	}
	setStart(now.Add(-time.Hour).Format("Mon 2006-01-02 15:04:05 MST"))
	if out, _ := n.run("status"); !strings.Contains(out, "gebouwd na de laatste start") || strings.Contains(out, "versiebestand:") {
		t.Errorf("start voor de build:\n%s", out)
	}
	setStart(now.Add(time.Minute).Format("Mon 2006-01-02 15:04:05 MST"))
	write(t, map[string]string{filepath.Join(n.dir, "etc", "versie"): "versie=main\ncommit=oud\n"})
	out, _ := n.run("status")
	if !strings.Contains(out, "de gebouwde commit, gestart") || !strings.Contains(out, "versiebestand: LET OP: zegt commit oud") {
		t.Errorf("start na de build, oud versiebestand:\n%s", out)
	}
}

package commands

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/updates"
)

func TestHeavy(t *testing.T) {
	for script, want := range map[string]bool{
		"docker build -t ghcr.io/x/cf:abc .":                true,
		"cd /src && docker buildx build --load -t x .":      true,
		"docker compose -f deploy/docker-compose.yml build": true,
		"GOFLAGS=-p=1 go build ./cmd/clusterforge-server":   true,
		"make image":         true,
		"pnpm build":         true,
		"docker ps":          false,
		"apt-get upgrade -y": false,
		"# docker build staat hier alleen als uitleg\nls -l": false,
		"mkdir -p /tmp/x && cmake --version":                 false,
	} {
		if got := Heavy(script); got != want {
			t.Errorf("Heavy(%q) = %v, wil %v", script, got, want)
		}
	}
}

// TestHeavyCheck: op het eigen cluster niet op de VIP-node, en alleen als
// alle nodes verbonden zijn; andere clusters altijd.
func TestHeavyCheck(t *testing.T) {
	cf, web := uuid.New(), uuid.New()
	n := func(host string, c uuid.UUID, slug string, online, vip bool) updates.Node {
		return updates.Node{NodeID: uuid.New(), Hostname: host, ClusterID: &c, ClusterSlug: slug, Online: online, VIPHolder: vip}
	}
	cf1, cf2, cf3 := n("clusterforge-01", cf, "cf", true, true), n("clusterforge-02", cf, "cf", true, false), n("clusterforge-03", cf, "cf", true, false)
	w1 := n("web01", web, "web", true, true)
	all := []updates.Node{cf1, cf2, cf3, w1}
	var ce *ConflictError
	if err := heavyCheck("cf", all, []updates.Node{cf2}); err != nil {
		t.Fatalf("gezond, geen VIP: %v", err)
	}
	if err := heavyCheck("cf", all, []updates.Node{cf1}); !errors.As(err, &ce) || !strings.Contains(ce.Msg, "VIP") {
		t.Fatalf("VIP-node: %v", err)
	}
	down := []updates.Node{cf1, cf2, n("clusterforge-03", cf, "cf", false, false), w1}
	if err := heavyCheck("cf", down, []updates.Node{cf2}); !errors.As(err, &ce) || !strings.Contains(ce.Msg, "clusterforge-03") {
		t.Fatalf("node weg: %v", err)
	}
	if err := heavyCheck("cf", down, []updates.Node{w1}); err != nil {
		t.Fatalf("ander cluster: %v", err)
	}
	if err := heavyCheck("", down, []updates.Node{cf1}); err != nil {
		t.Fatalf("zonder eigen cluster: %v", err)
	}
}

// TestWrapHeavy draait de prelude zonder systemd (geen root of geen
// systemd-run): de omgeving staat goed en docker build krijgt de slice en
// de bouwargumenten.
func TestWrapHeavy(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker"), []byte("#!/bin/sh\necho \"docker $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "s.sh")
	body := Strict(WrapHeavy("docker build -t x:1 .\ndocker ps\necho \"GOFLAGS=$GOFLAGS GOGC=$GOGC\"\necho \"TMPDIR=$TMPDIR\"\n"))
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", script)
	cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin", "CF_BOUW_IN_SLICE=1", "CF_BOUW_TMP="+dir+"/bouw")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "docker build -t x:1 . --cgroup-parent=cf-bouw.slice --build-arg GOFLAGS=-p=1 --build-arg GOGC=50\ndocker ps\nGOFLAGS=-p=1 GOGC=50\nTMPDIR=" + dir + "/bouw/tmp\n"
	if string(out) != want {
		t.Fatalf("uitvoer:\n%s\nwil\n%s", out, want)
	}
	// Incident 6/12: geen bouwrommel in /tmp (tmpfs) en niets achterlaten.
	if _, err := os.Stat(filepath.Join(dir, "bouw", "tmp")); !os.IsNotExist(err) {
		t.Fatal("tijdelijke map bleef staan")
	}
	if got := WrapHeavy("#!/usr/bin/env python3\nprint(1)\n"); got != "#!/usr/bin/env python3\nprint(1)\n" {
		t.Fatalf("python: %q", got)
	}
}

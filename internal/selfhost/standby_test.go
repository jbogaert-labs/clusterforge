package selfhost

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestParseReadiness(t *testing.T) {
	r, ok := parseReadiness([]string{"klaar=0", "reden=Docker draait niet; maar 25 MB geheugen vrij", "mem_mb=25", "hersteld=", "vip=0"})
	if !ok || r.Ready || r.MemMB != 25 || r.Reason != "Docker draait niet; maar 25 MB geheugen vrij" {
		t.Fatalf("%+v", r)
	}
	if _, ok := parseReadiness([]string{"index=2"}); ok {
		t.Fatal("zonder klaar= geen oordeel")
	}
}

// Incident 6/12: één alarm per toestand, en een melding als het weer goed is.
func TestNoteReadinessOnce(t *testing.T) {
	s := &Service{}
	var got []string
	s.standbyHook = func(action string) { got = append(got, action) }
	c, n := uuid.New(), uuid.New()
	bad := Readiness{Reason: "maar 25 MB geheugen vrij"}
	s.noteReadiness(t.Context(), c, n, "cf-02", Readiness{Ready: true})
	s.noteReadiness(t.Context(), c, n, "cf-02", bad)
	s.noteReadiness(t.Context(), c, n, "cf-02", bad)
	s.noteReadiness(t.Context(), c, n, "cf-02", Readiness{Ready: true, Fixed: "cf-clusterforge stond op failed; gewist"})
	want := []string{"clusterforge.standby_not_ready", "clusterforge.standby_fixed", "clusterforge.standby_ready"}
	if !slices.Equal(got, want) {
		t.Fatalf("%v", got)
	}
}

// Bug 8/12 (punt 1): de noodweg zette het image alleen op de VIP-node.
func TestLaggingStandbys(t *testing.T) {
	want := "ghcr.io/jonasz1996/clusterforge:efec225"
	mk := func(host string, vip, has bool, img string) seenNode {
		var a agentRow
		a.NodeID, a.Hostname = uuid.New(), host
		return seenNode{a, Readiness{VIP: vip, HasImage: has, Image: img}}
	}
	all := []seenNode{
		mk("cf-01", true, true, want),
		mk("cf-02", false, true, "ghcr.io/jonasz1996/clusterforge:1b4da32"),
		mk("cf-03", false, true, want),
		mk("cf-04", false, true, ""),   // nog niet verhuisd
		mk("cf-05", false, false, "x"), // oude template, rol mislukt
	}
	got := lagging(want, all)
	if len(got) != 1 || got[0].Hostname != "cf-02" {
		t.Fatalf("%+v", got)
	}
	r, _ := parseReadiness([]string{"klaar=1", "vip=0", "image=" + want})
	if !r.HasImage || r.Image != want {
		t.Fatalf("%+v", r)
	}
	sc := alignScript(want)
	if !strings.Contains(sc, Ctl+" 'set-image' '"+want+"'") || !strings.Contains(sc, Ctl+" pull '"+want+"'") || strings.Contains(sc, "exec ") {
		t.Fatal(sc)
	}
}

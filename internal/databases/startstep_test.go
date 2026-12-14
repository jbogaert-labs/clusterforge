package databases

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func failedObs(cause string) stuckObs {
	return stuckObs{NodeID: uuid.New(), Hostname: "ha3-3", Mode: SelfHealAuto, Proto: protocol.StuckStartSince,
		Res: &protocol.DBStuckResult{Unit: "mariadb", Failed: true, FailCause: cause, FailReason: "reden"}}
}

func startKinds(acts []stuckAction) []string {
	var out []string
	for _, a := range acts {
		out = append(out, a.Kind)
	}
	return out
}

func TestStartStep(t *testing.T) {
	now := time.Date(2026, 12, 6, 15, 0, 0, 0, time.UTC)
	eq := func(name string, got []stuckAction, want ...string) {
		t.Helper()
		k := startKinds(got)
		if len(k) != len(want) {
			t.Fatalf("%s: %q, verwacht %q", name, k, want)
		}
		for i := range k {
			if k[i] != want[i] {
				t.Fatalf("%s: %q, verwacht %q", name, k, want)
			}
		}
	}
	// Bekende oorzaak: herstel; nog altijd gefaald: alarm; daarna stil.
	tr := &stuckTrack{}
	o := failedObs(protocol.FailSystemctlDenied)
	eq("eerste", startStep(tr, o, now), startDetected, startFix)
	eq("nog gefaald", startStep(tr, o, now.Add(time.Minute)), startAlarm)
	eq("stil", startStep(tr, o, now.Add(2*time.Minute)))
	// Binnen het uur opnieuw gefaald na herstel: alarm (geen lus).
	ok := o
	ok.Res = &protocol.DBStuckResult{Running: true}
	eq("draait", startStep(tr, ok, now.Add(3*time.Minute)), startResolved)
	eq("cooldown", startStep(tr, o, now.Add(4*time.Minute)), startDetected, startAlarm)
	// Volle schijf, onbekend, alleen melden: meteen alarm.
	eq("schijf", startStep(&stuckTrack{}, failedObs(protocol.FailDiskFull), now), startDetected, startAlarm)
	eq("onbekend", startStep(&stuckTrack{}, failedObs(""), now), startDetected, startAlarm)
	n := failedObs(protocol.FailSST)
	n.Mode = SelfHealNotify
	eq("melden", startStep(&stuckTrack{}, n, now), startDetected, startAlarm)
	// Onderhoud, oude agent, uit, een taak loopt: niets of wachten.
	m := failedObs(protocol.FailSST)
	m.Maint = true
	eq("onderhoud", startStep(&stuckTrack{}, m, now))
	old := failedObs(protocol.FailSST)
	old.Proto = protocol.StuckSince
	eq("oud", startStep(&stuckTrack{}, old, now))
	b := failedObs(protocol.FailSST)
	b.Busy = true
	eq("taak", startStep(&stuckTrack{}, b, now), startDetected)
	// Na het herstel start hij nog (activating): wachten.
	tr = &stuckTrack{}
	eq("sst", startStep(tr, failedObs(protocol.FailSST), now), startDetected, startFix)
	starting := failedObs("")
	starting.Res = &protocol.DBStuckResult{Unit: "mariadb"}
	eq("start nog", startStep(tr, starting, now.Add(time.Minute)))
}

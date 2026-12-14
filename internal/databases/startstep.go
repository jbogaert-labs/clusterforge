package databases

// Een MariaDB die gefaald is bij het starten (6/12). HomeAssistant3 stond
// van 2/12 tot 6/12 op "mariadb gefaald": de Galera-joiner kreeg de SST,
// maar de unit faalde daarna met "Failed to set environment: Access
// denied" (systemctl als mysql in een unprivileged LXC). De zelfheling zag
// alleen een MariaDB die draait en vastzit. Nu ook een unit die gefaald
// is:
//
//  1. De agent leest de reden uit de journal van de laatste startpoging en
//     herkent de bekende oorzaken (protocol.Fail*).
//  2. Een bekende oorzaak lost ClusterForge zelf op, één keer per episode
//     en hoogstens één keer per StuckCooldown: de drop-in met systemctl als
//     root, /run/mysqld maken, of opnieuw starten na een mislukte SST.
//  3. Een onbekende oorzaak, een volle schijf, een herstel dat niet hielp,
//     of de stand alleen melden: alarm, met de regel uit de journal.
//
// Een node in onderhoud slaat ClusterForge over: daar is MariaDB misschien
// bewust gestopt. Een gestopte (niet gefaalde) MariaDB start ClusterForge
// nooit vanzelf.

import (
	"fmt"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// startStep bekijkt één node en zegt wat er moet gebeuren bij een gefaalde
// start. t wordt bijgewerkt.
func startStep(t *stuckTrack, o stuckObs, now time.Time) []stuckAction {
	r := o.Res
	if r == nil || o.Proto < protocol.StuckStartSince || o.Mode == SelfHealOff {
		return nil
	}
	if !r.Failed {
		// Draait hij weer (of start hij nog, na het herstel): de episode
		// is voorbij zodra MariaDB antwoordt.
		if !t.startSince.IsZero() && o.running() {
			a := stuckAction{Kind: startResolved, Node: o, Reason: t.startReason}
			if !t.startTriedAt.IsZero() {
				a.Did = append(a.Did, "herstel na "+duration(secs(now.Sub(t.startTriedAt))))
			}
			if !t.startAlarmedAt.IsZero() {
				a.Did = append(a.Did, "alarm gegeven")
			}
			t.startSince, t.startReason, t.startTriedAt, t.startAlarmedAt = time.Time{}, "", time.Time{}, time.Time{}
			return []stuckAction{a}
		}
		return nil
	}
	if o.Maint {
		return nil
	}
	reason := r.FailReason
	if reason == "" {
		reason = "geen reden in de journal"
	}
	var out []stuckAction
	if t.startSince.IsZero() {
		t.startSince, t.startReason = now, reason
		out = append(out, stuckAction{Kind: startDetected, Node: o, Reason: reason, Cause: r.FailCause})
	}
	alarm := func(why string) []stuckAction {
		t.startAlarmedAt = now
		return append(out, stuckAction{Kind: startAlarm, Node: o, Reason: reason + "; " + why, Cause: r.FailCause})
	}
	switch {
	case !t.startAlarmedAt.IsZero():
		return out
	case o.Mode == SelfHealNotify:
		return alarm("ClusterForge grijpt niet in: dit cluster staat op alleen melden")
	case o.Busy:
		return out
	case !t.startTriedAt.IsZero():
		return alarm("ook na het herstel start MariaDB niet")
	case r.FailCause == protocol.FailDiskFull:
		return alarm("de schijf is vol; maak eerst plaats en start MariaDB dan opnieuw (Nodes → Beheer → Herstarten)")
	case !protocol.FailFixable(r.FailCause):
		return alarm("geen bekende oorzaak; ClusterForge start MariaDB niet vanzelf")
	case !t.lastStartFix.IsZero() && now.Sub(t.lastStartFix) < StuckCooldown:
		return alarm(fmt.Sprintf("ClusterForge herstelde de start %s geleden al; niet opnieuw binnen het uur", duration(secs(now.Sub(t.lastStartFix)))))
	}
	t.startTriedAt, t.lastStartFix = now, now
	return append(out, stuckAction{Kind: startFix, Node: o, Reason: reason, Cause: r.FailCause})
}

// causeText zegt een bekende oorzaak in gewone taal.
func causeText(cause string) string {
	switch cause {
	case protocol.FailSystemctlDenied:
		return "systemctl als mysql geweigerd (unprivileged LXC)"
	case protocol.FailRunDir:
		return "/run/mysqld ontbreekt"
	case protocol.FailSST:
		return "de state transfer (SST) mislukte"
	case protocol.FailDiskFull:
		return "de schijf is vol"
	}
	return ""
}

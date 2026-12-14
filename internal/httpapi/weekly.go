package httpapi

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// weeklyDigest is de weekmelding (backlog 26): op maandag de cijfers van
// het weekrapport van de week ervoor in het kort, met de link.
func (s *Server) weeklyDigest(ctx context.Context, now time.Time) (notify.Weekly, error) {
	from, to, err := weekBounds("", now, time.Local)
	if err != nil {
		return notify.Weekly{}, err
	}
	rep, err := s.weekReport(ctx, from, to, now)
	if err != nil {
		return notify.Weekly{}, err
	}
	w := weeklySummary(rep)
	w.ChainHead, w.ChainSeq = rep.Chain.Head, rep.Chain.Seq
	return w, nil
}

// weeklySummary zet het weekrapport in vier regels.
func weeklySummary(rep weekReportOut) notify.Weekly {
	w := notify.Weekly{Week: rep.From.Format("2006-01-02")}
	var hit []string
	for _, u := range rep.Uptime {
		if u.Outages > 0 || u.DownSeconds > 0 {
			hit = append(hit, fmt.Sprintf("%s %.2f %%", u.Name, u.Percent))
		}
	}
	switch {
	case len(rep.Uptime) == 0:
		w.Lines = append(w.Lines, "Uptime: geen clusters.")
	case len(hit) == 0:
		w.Lines = append(w.Lines, fmt.Sprintf("Uptime: alle %d clusters zonder uitval.", len(rep.Uptime)))
	default:
		w.Problems = true
		w.Lines = append(w.Lines, fmt.Sprintf("Uptime: %d van %d clusters met uitval (%s).", len(hit), len(rep.Uptime), strings.Join(hit, ", ")))
	}
	up := rep.Updates
	line := fmt.Sprintf("Updates: %d gelukt", up.Succeeded)
	if n := len(up.Failed); n > 0 {
		w.Problems = true
		line += fmt.Sprintf(", %d mislukt", n)
	}
	if up.PendingNodes > 0 {
		line += fmt.Sprintf("; nu %d nodes met %d updates", up.PendingNodes, up.PendingTotal)
		if up.PendingSecurity > 0 {
			line += fmt.Sprintf(" (%d beveiliging)", up.PendingSecurity)
		}
	}
	if n := len(up.Reboot); n > 0 {
		line += fmt.Sprintf("; %d wachten op een herstart", n)
	}
	w.Lines = append(w.Lines, line+".")
	b := rep.Backups
	line = fmt.Sprintf("Back-ups: %d gemaakt", b.Made)
	if b.VerifyPass+b.VerifyWarning+b.VerifyFailed > 0 {
		line += fmt.Sprintf("; controles %d goed, %d waarschuwing, %d mislukt", b.VerifyPass, b.VerifyWarning, b.VerifyFailed)
	}
	if n := len(b.Problems); n > 0 || b.VerifyFailed > 0 {
		w.Problems = true
		if n > 0 {
			line += fmt.Sprintf("; %d problemen", n)
		}
	}
	w.Lines = append(w.Lines, line+".")
	if n := len(rep.Disks); n > 0 {
		w.Problems = true
		names := make([]string, 0, 3)
		for i, d := range rep.Disks {
			if i == 3 {
				break
			}
			names = append(names, fmt.Sprintf("%s %.0f %%", d.Name, d.Percent))
		}
		more := ""
		if n > 3 {
			more = fmt.Sprintf(" en nog %d", n-3)
		}
		w.Lines = append(w.Lines, fmt.Sprintf("Schijven boven %d %%: %s%s.", int(weekDiskShow*100), strings.Join(names, ", "), more))
	} else {
		w.Lines = append(w.Lines, fmt.Sprintf("Schijven: geen boven %d %%.", int(weekDiskShow*100)))
	}
	// Backlog 33: wat vol loopt en de beveiliging, alleen als er iets is.
	if n := len(rep.Capacity); n > 0 {
		w.Problems = true
		names := make([]string, 0, 3)
		for i, c := range rep.Capacity {
			if i == 3 {
				break
			}
			names = append(names, fmt.Sprintf("%s over %.0f dagen", c.Label, c.DaysLeft))
		}
		more := ""
		if n > 3 {
			more = fmt.Sprintf(" en nog %d", n-3)
		}
		w.Lines = append(w.Lines, fmt.Sprintf("Capaciteit: vol binnen %d weken: %s%s.", rep.CapacityWeeks, strings.Join(names, ", "), more))
	}
	// Backlog 298: Toepassen en de snapshots vooraf, alleen als er iets liep.
	if ro := rep.Rollouts; ro.Total > 0 || ro.SnapshotFailed > 0 {
		line := fmt.Sprintf("Toepassen: %d keer op %d clusters, %d gelukt", ro.Total, ro.Clusters, ro.Succeeded)
		if ro.Failed > 0 {
			w.Problems = true
			line += fmt.Sprintf(", %d mislukt", ro.Failed)
		}
		line += fmt.Sprintf("; %d snapshots vooraf", ro.Snapshots)
		if ro.SnapshotFailed > 0 {
			w.Problems = true
			line += fmt.Sprintf(", %d mislukt", ro.SnapshotFailed)
		}
		w.Lines = append(w.Lines, line+".")
	}
	// Backlog 331: logins met het break-glass-account.
	if n := len(rep.BreakGlass); n > 0 {
		w.Problems = true
		w.Lines = append(w.Lines, fmt.Sprintf("Break-glass: %s met het noodaccount. Was dat gepland?", plural(n, "login", "logins")))
	}
	// Backlog 350: de noodweg die al 90 dagen niet getest is.
	if n := len(rep.BreakGlassUntested); n > 0 {
		w.Problems = true
		w.Lines = append(w.Lines, fmt.Sprintf("Break-glass: %s al 90 dagen niet getest (%s). Meld eens aan in een privévenster.",
			plural(n, "account", "accounts"), strings.Join(rep.BreakGlassUntested, ", ")))
	}
	// Backlog 361: het zelfherstel van MariaDB.
	if n := len(rep.DBStuck); n > 0 {
		det, alarms := 0, 0
		for _, d := range rep.DBStuck {
			det += d.Detected
			alarms += d.Alarms
		}
		line := fmt.Sprintf("MariaDB: %s vastgelopen in %s", plural(det, "keer", "keer"), plural(n, "cluster", "clusters"))
		if alarms > 0 {
			line += fmt.Sprintf(", %s waar ClusterForge niet meer ingreep", plural(alarms, "alarm", "alarmen"))
		}
		w.Lines = append(w.Lines, line+"; zie het weekrapport.")
	}
	// Backlog 337: wijzigingen aan accounts, alleen het aantal.
	if n := len(rep.Accounts); n > 0 {
		w.Lines = append(w.Lines, fmt.Sprintf("Accounts: %s (aangemaakt, rol, herstel, uit/aan, break-glass); zie het weekrapport.", plural(n, "wijziging", "wijzigingen")))
	}
	// Backlog 309: beheerders zonder 2FA.
	if n := len(rep.AdminsNo2FA); n > 0 {
		w.Problems = true
		w.Lines = append(w.Lines, fmt.Sprintf("2FA: %s zonder tweestapsverificatie (%s).", plural(n, "beheerder", "beheerders"), strings.Join(rep.AdminsNo2FA, ", ")))
	}
	if sec := rep.Security; sec.New > 0 || sec.Resolved > 0 {
		line := fmt.Sprintf("Beveiliging: %d nieuwe bevindingen", sec.New)
		if sec.Critical+sec.High > 0 {
			w.Problems = true
			line += fmt.Sprintf(" (%d kritiek, %d hoog)", sec.Critical, sec.High)
		}
		w.Lines = append(w.Lines, line+fmt.Sprintf(", %d opgelost; nu %d open.", sec.Resolved, sec.Open))
	}
	return w
}

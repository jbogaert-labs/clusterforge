package httpapi

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Backlog 59: het weekrapport als CSV voor een spreadsheet. Eén regel per
// cijfer: onderdeel, naam, waarde, eenheid en een toelichting. Met BOM en
// puntkomma's, zodat Excel met een Belgische instelling het meteen leest.

func weekReportCSV(r weekReportOut, loc *time.Location) []byte {
	var b bytes.Buffer
	b.WriteString("\ufeff")
	w := csv.NewWriter(&b)
	w.Comma = ';'
	row := func(part, name string, value any, unit, note string) {
		v := ""
		switch x := value.(type) {
		case float64:
			v = strings.Replace(strconv.FormatFloat(x, 'f', 3, 64), ".", ",", 1)
		case nil:
		default:
			v = fmt.Sprint(x)
		}
		_ = w.Write([]string{csvCell(part), csvCell(name), v, unit, csvCell(note)})
	}
	_ = w.Write([]string{"onderdeel", "naam", "waarde", "eenheid", "toelichting"})
	row("week", "van", r.From.In(loc).Format("2006-01-02"), "", "")
	row("week", "tot", r.To.In(loc).Add(-time.Second).Format("2006-01-02"), "", "")
	row("week", "volledig", r.Complete, "", "")
	for _, u := range r.Uptime {
		row("uptime", u.Name, u.Percent, "%", u.Env)
		row("uptime", u.Name+" plat", u.DownSeconds, "s", strconv.Itoa(u.Outages)+" keer")
		row("uptime", u.Name+" verminderd", u.DegradedSeconds, "s", "")
	}
	row("updates", "gelukt", r.Updates.Succeeded, "", "")
	row("updates", "mislukt", len(r.Updates.Failed), "", "")
	for _, l := range r.Updates.Failed {
		row("updates", "mislukt: "+l.Title, nil, "", l.Detail)
	}
	row("updates", "klaar om te installeren", r.Updates.PendingTotal, "", strconv.Itoa(r.Updates.PendingNodes)+" nodes")
	row("updates", "beveiligingsupdates", r.Updates.PendingSecurity, "", "")
	row("updates", "update-snapshots", r.Updates.Snapshots, "", strconv.Itoa(r.Updates.SnapshotsOld)+" ouder dan twee weken")
	row("back-ups", "gemaakt", r.Backups.Made, "", "")
	row("back-ups", "grootte", r.Backups.MadeBytes, "B", "")
	row("back-ups", "controle goed", r.Backups.VerifyPass, "", "")
	row("back-ups", "controle waarschuwing", r.Backups.VerifyWarning, "", "")
	row("back-ups", "controle mislukt", r.Backups.VerifyFailed, "", "")
	for _, l := range r.Backups.Problems {
		row("back-ups", "probleem: "+l.Title, nil, "", l.Detail)
	}
	for _, d := range r.Disks {
		row("schijven", d.Name, d.Percent, "%", strings.TrimSpace(d.Where+" "+d.Detail))
	}
	for _, c := range r.Capacity {
		row("capaciteit", c.Label, c.DaysLeft, "dagen tot vol", c.Location)
	}
	row("beveiliging", "nieuw", r.Security.New, "", "")
	row("beveiliging", "kritiek", r.Security.Critical, "", "")
	row("beveiliging", "hoog", r.Security.High, "", "")
	row("beveiliging", "opgelost", r.Security.Resolved, "", "")
	row("beveiliging", "nu open", r.Security.Open, "", "")
	row("wat moet ik doen", "weggezet", r.Attention.Snoozed, "", "")
	row("wat moet ik doen", "herinneringen", r.Attention.Reminded, "", "")
	for _, a := range r.API {
		note := ""
		if a.NewIPs > 0 || a.LimitedHours > 0 {
			note = fmt.Sprintf("%d nieuwe adressen, %d uur geremd", a.NewIPs, a.LimitedHours)
		}
		section := "api"
		if a.Kind == "import" {
			section = "importsleutel"
		}
		row(section, a.Name, a.Requests, "aanvragen", note)
	}
	for _, l := range r.Logins {
		note := fmt.Sprintf("%d mislukt", l.Failed)
		if l.NewIPs > 0 {
			note += fmt.Sprintf(", %d vanaf een nieuw adres (%s)", l.NewIPs, strings.Join(l.IPs, " "))
		}
		row("logins", l.Username, l.Logins, "logins", note)
	}
	for _, v := range r.Backups.Clusters {
		note := v.At.In(loc).Format("2006-01-02")
		if v.Old {
			note += ", ouder dan vijf weken"
		}
		row("back-upcontrole", v.Name, v.Result, "", note)
	}
	for _, v := range r.FailoverTests {
		note := v.At.In(loc).Format("2006-01-02")
		if v.Old {
			note += ", ouder dan vijf weken"
		}
		row("failovertest", v.Name, v.Result, "", note)
	}
	for _, k := range zabbixSeverityKeys {
		if n := r.Zabbix.Started[k]; n > 0 {
			row("zabbix", "begonnen "+k, n, "problemen", "")
		}
	}
	if r.Zabbix.Resolved > 0 {
		row("zabbix", "opgelost", r.Zabbix.Resolved, "problemen", "")
	}
	if ro := r.Rollouts; ro.Total > 0 || ro.SnapshotFailed > 0 {
		row("toepassen", "keer", ro.Total, "", fmt.Sprintf("%d clusters", ro.Clusters))
		row("toepassen", "gelukt", ro.Succeeded, "", "")
		row("toepassen", "mislukt", ro.Failed, "", "")
		row("toepassen", "snapshots vooraf", ro.Snapshots, "", "")
		row("toepassen", "snapshots mislukt", ro.SnapshotFailed, "", "")
		for _, c := range ro.FailedByCluster {
			row("toepassen", "mislukt op "+c.Cluster, c.Failed, "", fmt.Sprintf("van %d", c.Total))
		}
		for _, d := range ro.Durations {
			row("toepassen", "langste duur op "+d.Cluster, int(d.MaxSeconds), "seconden", fmt.Sprintf("gemiddeld %.0f s over %d keer", d.AvgSeconds, d.Count))
		}
	}
	for _, l := range r.BreakGlass {
		at := ""
		if l.At != nil {
			at = l.At.Format(time.RFC3339)
		}
		row("break-glass", l.Title, 1, "login", l.Detail+" "+at)
	}
	for _, l := range r.Accounts {
		at := ""
		if l.At != nil {
			at = l.At.Format(time.RFC3339)
		}
		row("accounts", l.Title, 1, "", l.Detail+" "+at)
	}
	for _, d := range r.DBStuck {
		row("db_stuck", "vastgelopen MariaDB op "+d.Cluster, d.Detected, "keer",
			fmt.Sprintf("%d afgebroken, %d herstart, %d alarm, %d upgrade mislukt", d.Killed, d.Restarted, d.Alarms, d.UpgradesFailed))
	}
	if n := len(r.AdminsNo2FA); n > 0 {
		row("2fa", "beheerders zonder", n, "", strings.Join(r.AdminsNo2FA, ", "))
	}
	if b := r.LoginBlocks; b.Total > 0 {
		row("loginblokkades", "totaal", b.Total, "", fmt.Sprintf("%d op gebruikersnaam, %d op adres", b.ByUser, b.ByIP))
		for _, k := range b.Top {
			row("loginblokkades", k.Kind+" "+k.Key, k.Count, "keer", "")
		}
	}
	if c := r.Compare; c != nil {
		row("week ervoor", "gemiddelde uptime", c.Previous.UptimeAvg, "%", "-1 = geen clusters")
		row("week ervoor", "keren plat", c.Previous.Outages, "", "")
		row("week ervoor", "updates gelukt", c.Previous.UpdatesOK, "", "")
		row("week ervoor", "updates mislukt", c.Previous.UpdatesFailed, "", "")
		row("week ervoor", "back-ups gemaakt", c.Previous.BackupsMade, "", "")
		row("week ervoor", "controle mislukt", c.Previous.VerifyFailed, "", "")
		row("week ervoor", "nieuwe bevindingen", c.Previous.SecurityNew, "", "")
	}
	w.Flush()
	return b.Bytes()
}

// csvCell zet een apostrof voor tekst die een spreadsheet als formule zou
// lezen.
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

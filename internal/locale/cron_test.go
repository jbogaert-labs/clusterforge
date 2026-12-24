package locale

import "testing"

// The texts of an incident about a scheduled task: the title, and why the
// task is in trouble (it failed, a run did not happen, or both), with the
// file behind it for a task that was found on a node.
func TestTranslateScheduledTask(t *testing.T) {
	for nl, en := range map[string]string{
		"Cronjob x liep niet op tijd":                                                              "Cron job x did not run on time",
		"Cronjob /opt/x.sh op mp1 liep niet op tijd":                                               "Cron job /opt/x.sh on mp1 did not run on time",
		"Cronjob /opt/x.sh op mp1 mislukt":                                                         "Cron job /opt/x.sh on mp1 failed",
		"de run van 25/12 03:00 bleef uit":                                                         "the run of 25/12 03:00 did not happen",
		"de run van 25/12 03:00 bleef uit (x.timer)":                                               "the run of 25/12 03:00 did not happen (x.timer)",
		"de laatste run mislukte (/etc/cron.d/x)":                                                  "the last run failed (/etc/cron.d/x)",
		"de laatste run mislukte met exitcode 3 (/etc/cron.d/x)":                                   "the last run failed with exit code 3 (/etc/cron.d/x)",
		"de laatste run mislukte met exitcode 3; de run van 25/12 03:00 bleef uit (/etc/cron.d/x)": "the last run failed with exit code 3; the run of 25/12 03:00 did not happen (/etc/cron.d/x)",
		"de laatste run mislukte; de run van 25/12 03:00 bleef uit (/etc/cron.d/x)":                "the last run failed; the run of 25/12 03:00 did not happen (/etc/cron.d/x)",
		"mp1: de laatste run mislukte met exitcode 1; de run van 25/12 03:00 bleef uit":            "mp1: the last run failed with exit code 1; the run of 25/12 03:00 did not happen",
		"mp1: de laatste run haalde de tijdslimiet niet; de run van 25/12 03:00 bleef uit":         "mp1: the last run exceeded the time limit; the run of 25/12 03:00 did not happen",
		"Geplande taken bewaken":                                                                   "Watch scheduled tasks",
	} {
		if got := Translate("en", nl); got != en {
			t.Errorf("%q\n got %q\nwant %q", nl, got, en)
		}
	}
}

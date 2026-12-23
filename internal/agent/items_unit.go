package agent

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"
)

// How long ago a systemd unit reached a moment in its life: by default the
// end of its last run, for the rule "this job has not run for too long".

func init() {
	nativeItems["cf.unit.age"] = itemUnitAge
}

// itemUnitAge gives the seconds since a moment of a systemd unit:
// cf.unit.age[backup.service] is the time since its last run ended, with
// success or not. A run that is going on does not hide the end of the one
// before it, as the exit time of the main process would.
//
// systemd forgets these moments when the machine starts. A unit that has
// not reached the moment since then gives a negative number: the seconds
// since systemd started, with a minus sign. So -5400 says: not once in the
// hour and a half this machine is up. A rule that waits for a job can then
// tell a machine that just started from a job that does not run.
//
// A second parameter names another timestamp of a unit:
// cf.unit.age[nginx.service,ActiveEnterTimestamp] is how long the service
// runs, cf.unit.age[backup.service,InactiveExitTimestamp] when the last
// run started. Only the properties systemd calls ...Timestamp: next to the
// time of day it keeps each of them on the monotonic clock, and systemctl
// prints that one as a plain number of microseconds.
//
// The age is counted on that monotonic clock, so setting the clock does not
// make a job look old or new. A unit that is not on this machine has no
// age: the item is not applicable there.
func itemUnitAge(ctx context.Context, r *itemReader, p []string) (string, error) {
	unit, prop := param(p, 0), param(p, 1)
	if prop == "" {
		prop = "InactiveEnterTimestamp"
	}
	if !unitKeyName(unit) || !unitPropRe.MatchString(prop) {
		return "", errors.New("ongeldige unit of eigenschap")
	}
	if !strings.HasSuffix(prop, "Timestamp") {
		return "", errors.New("geen tijdstip van een unit: kies een eigenschap die op Timestamp eindigt")
	}
	stamp := prop + "Monotonic"
	show, err := r.systemctlShow(ctx, unit, "-p", "LoadState", "-p", stamp)
	if err != nil {
		return "", err
	}
	if show["LoadState"] == "not-found" {
		return "", itemNotApplicable("de unit " + unit + " is er niet op deze machine")
	}
	text, ok := show[stamp]
	at, err := strconv.ParseUint(text, 10, 64)
	if !ok || err != nil {
		return "", errors.New("systemd geeft geen tijdstip " + prop + " voor " + unit)
	}
	never := at == 0
	if never {
		// Not reached since systemd started: count from that start.
		const started = "UserspaceTimestampMonotonic"
		show, err := r.systemctlShow(ctx, "", "-p", started)
		if err != nil {
			return "", err
		}
		if at, err = strconv.ParseUint(show[started], 10, 64); err != nil || at == 0 {
			return "", errors.New("systemd zegt niet wanneer het startte")
		}
	}
	mono := r.mono
	if mono == nil {
		mono = monotonicNow
	}
	now, err := mono()
	if err != nil {
		return "", err
	}
	age := int64((now - time.Duration(at)*time.Microsecond) / time.Second)
	if never {
		// At least -1: 0 would read as a run that just ended.
		return strconv.FormatInt(-max(age, 1), 10), nil
	}
	return strconv.FormatInt(max(age, 0), 10), nil
}

// systemctlShow runs systemctl show for a unit, or for systemd itself
// when unit is empty, and gives the properties it prints.
func (r *itemReader) systemctlShow(ctx context.Context, unit string, args ...string) (map[string]string, error) {
	call := []string{"show"}
	if unit != "" {
		call = append(call, unit)
	}
	out, err := r.exec(ctx, "systemctl", append(call, args...)...)
	if err != nil {
		return nil, errors.New("systemctl show: " + failure(out, err))
	}
	show := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			show[k] = v
		}
	}
	return show, nil
}

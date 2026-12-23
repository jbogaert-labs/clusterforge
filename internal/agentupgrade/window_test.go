package agentupgrade

import (
	"testing"
	"time"
)

func TestNightWindow(t *testing.T) {
	// The window follows the time zone of the server, not a fixed one.
	for _, name := range []string{"Europe/Brussels", "America/New_York", "Asia/Tokyo"} {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		old := zone
		zone = func() *time.Location { return loc }
		at := func(h, m int) time.Time { return time.Date(2026, 11, 23, h, m, 0, 0, loc) }
		for _, c := range []struct {
			t  time.Time
			in bool
		}{{at(1, 59), false}, {at(2, 0), true}, {at(4, 59), true}, {at(5, 0), false}, {at(14, 0), false}} {
			// The moment given in UTC: only the zone of the server counts.
			if got := inWindow(c.t.UTC()); got != c.in {
				t.Errorf("%s: inWindow(%s) = %v", name, c.t.Format("15:04"), got)
			}
		}
		if got := nextWindow(at(14, 0).UTC()); !got.Equal(time.Date(2026, 11, 24, 2, 0, 0, 0, loc)) {
			t.Errorf("%s: nextWindow(14:00) = %s", name, got)
		}
		if got := nextWindow(at(1, 0)); !got.Equal(at(2, 0)) {
			t.Errorf("%s: nextWindow(01:00) = %s", name, got)
		}
		zone = old
	}
}

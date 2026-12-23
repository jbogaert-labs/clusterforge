package monitor

import (
	"testing"
	"time"
)

// A recurring window without a time zone follows the time zone of the
// server, not UTC.
func TestMaintenanceEmptyTimezone(t *testing.T) {
	brussels, err := time.LoadLocation("Europe/Brussels")
	if err != nil {
		t.Skip("no time zone data")
	}
	old := serverZone
	serverZone = func() *time.Location { return brussels }
	t.Cleanup(func() { serverZone = old })
	loc, err := maintenanceZone("")
	if err != nil || loc != brussels {
		t.Fatalf("empty zone: %v %v", loc, err)
	}
	if loc, err := maintenanceZone("UTC"); err != nil || loc.String() != "UTC" {
		t.Fatalf("UTC: %v %v", loc, err)
	}
}

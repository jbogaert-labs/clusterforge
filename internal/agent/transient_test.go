package agent

import (
	"slices"
	"testing"
)

// Bug 13/12: een gefaalde tijdelijke unit (systemd-run, zoals cf-img-serve)
// zegt niets over de node en wordt na een uur opgeruimd.
func TestHideTransientFailed(t *testing.T) {
	units := []UnitInfo{
		{Name: "cf-app", Active: "failed"},
		{Name: "cf-img-serve", Active: "failed", Transient: true, InactiveEnter: 100 * 1e6},
		{Name: "cf-kort", Active: "failed", Transient: true, InactiveEnter: 7000 * 1e6},
		{Name: "cf-loopt", Active: "active", Transient: true},
	}
	var reset []string
	got := hideTransientFailed(units, 7200, func(u string) { reset = append(reset, u) })
	var names []string
	for _, u := range got {
		names = append(names, u.Name)
	}
	if !slices.Equal(names, []string{"cf-app", "cf-loopt"}) {
		t.Errorf("units %v", names)
	}
	if !slices.Equal(reset, []string{"cf-img-serve.service"}) {
		t.Errorf("reset-failed %v", reset)
	}
}

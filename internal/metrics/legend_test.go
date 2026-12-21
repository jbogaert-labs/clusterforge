package metrics

import (
	"testing"
	"time"
)

// {a|b} in a legend takes the first label that has a value, so a sensor
// shows its chip and label when the agent sends them and falls back to the
// hwmon directory and sensor file otherwise.
func TestLegendFallback(t *testing.T) {
	raw := []rawSeries{
		{Metric: map[string]string{"chip": "hwmon3", "chip_name": "coretemp", "sensor": "temp1", "label": "Package id 0"}},
		{Metric: map[string]string{"chip": "hwmon6", "sensor": "temp2"}},
	}
	got := align(raw, "{chip_name|chip} {label|sensor}", time.Unix(0, 0), time.Minute, 1)
	if len(got) != 2 || got[0].Label != "coretemp Package id 0" || got[1].Label != "hwmon6 temp2" {
		t.Fatalf("labels: %q, %q", got[0].Label, got[1].Label)
	}
}

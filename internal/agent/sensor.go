package agent

import (
	"os"
	"strings"
	"sync"
	"time"
)

// Bug 7/12 (Z2mini): één lezing van een temperatuursensor (acpitz, ook als
// /sys/class/hwmon/hwmonN/temp1_input) duurde ~61 s; de kernel hangt dan
// in thermal_zone_get_temp, ononderbreekbaar (D-state). De agent las die
// sensor elke ronde opnieuw, zodat er ~20 threads in D-state hingen en de
// loadavg van de host op ~23 stond terwijl de CPU 83 % idle was. Daarom:
// per sensorbestand hooguit één lezing tegelijk, wachten tot sensorTimeout,
// en een sensor die zo traag is, slaan we sensorSkip lang over.

var (
	sensorTimeout = time.Second
	sensorSkip    = 6 * time.Hour
)

var sensors = struct {
	sync.Mutex
	busy map[string]bool
	slow map[string]time.Time
}{busy: map[string]bool{}, slow: map[string]time.Time{}}

// readSensor leest een sensorbestand (zonder witruimte). ok is false als
// de sensor nog bezig is met een vorige lezing, als traag bekend staat of
// niet binnen sensorTimeout antwoordt.
func readSensor(path string) (string, bool) {
	sensors.Lock()
	if sensors.busy[path] {
		sensors.Unlock()
		return "", false
	}
	if until, ok := sensors.slow[path]; ok {
		if time.Now().Before(until) {
			sensors.Unlock()
			return "", false
		}
		delete(sensors.slow, path)
	}
	sensors.busy[path] = true
	sensors.Unlock()

	type res struct {
		b   []byte
		err error
	}
	ch := make(chan res, 1)
	go func() {
		b, err := os.ReadFile(path)
		sensors.Lock()
		delete(sensors.busy, path)
		sensors.Unlock()
		ch <- res{b, err}
	}()
	t := time.NewTimer(sensorTimeout)
	defer t.Stop()
	select {
	case r := <-ch:
		if r.err != nil {
			return "", false
		}
		return strings.TrimSpace(string(r.b)), true
	case <-t.C:
		sensors.Lock()
		sensors.slow[path] = time.Now().Add(sensorSkip)
		sensors.Unlock()
		return "", false
	}
}

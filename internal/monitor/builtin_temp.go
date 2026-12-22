package monitor

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Temperatures per sensor chip. The agent reports every hwmon sensor as
// node_hwmon_temp_celsius with its chip (hwmon0, hwmon6, ...); newer agents
// add the driver name (coretemp, nvme, acpitz, ...) as chip_name and the
// sensor's own label (Package id 0, Core 3, Composite). For older agents
// the chip name is taken from node_hwmon_chip_names. A container reads the
// sensors of its host, so it gets no temperature at all: the host alarms.

// tempExpr gives every sensor with its chip name.
const tempExpr = `(node_hwmon_temp_celsius * on(node_id, chip) group_left(chip_name) node_hwmon_chip_names) or on(node_id, chip, sensor) node_hwmon_temp_celsius`

type tempSensor struct {
	chip  string // driver name, or the hwmon directory when unknown
	label string // sensor label, or tempN
	value float64
}

func (t tempSensor) name() string { return strings.TrimSpace(t.chip + " " + t.label) }

// tempSensors gives the sensors of the node of a host, highest first.
func (r *builtinRun) tempSensors(h *engHost) ([]tempSensor, error) {
	if h.nodeID == nil {
		return nil, errNoAgent
	}
	if f, err := r.facts(h); err == nil && inContainer(f) {
		return nil, errInContainer
	}
	r.mu.Lock()
	cache, done := r.temps, r.tempsDone
	r.mu.Unlock()
	if !done {
		if r.s.metrics == nil || !r.s.metrics.Enabled() {
			return nil, errors.New("VictoriaMetrics is niet ingesteld")
		}
		ctx, cancel := context.WithTimeout(r.ctx, 15*time.Second)
		samples, err := r.s.metrics.Instant(ctx, tempExpr, r.now)
		cancel()
		if err != nil {
			return nil, err
		}
		cache = map[string][]tempSensor{}
		for _, sm := range samples {
			l := sm.Labels
			t := tempSensor{chip: firstOf(l["chip_name"], l["chip"]), label: firstOf(l["label"], l["sensor"]), value: sm.Value}
			cache[l["node_id"]] = append(cache[l["node_id"]], t)
		}
		for _, list := range cache {
			sort.SliceStable(list, func(i, j int) bool {
				if list[i].value != list[j].value {
					return list[i].value > list[j].value
				}
				return list[i].name() < list[j].name()
			})
		}
		r.mu.Lock()
		r.temps, r.tempsDone = cache, true
		r.mu.Unlock()
	}
	list := cache[h.nodeID.String()]
	if len(list) == 0 {
		if r.measured(h) {
			return nil, notApplicable("deze node meldt geen temperatuursensoren")
		}
		return nil, errNoValue
	}
	return list, nil
}

func firstOf(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func tempValue(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

func init() {
	const a, g = "agent", "agent-data"
	addBuiltin("sensor.temp.max", "sensor.temp.max[<chip>]", a, "Hoogste temperatuur van alle sensoren, of van één chip (coretemp, nvme, acpitz, ...); niet in een container, die leest de sensoren van zijn host", "°C", "float",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			list, err := r.tempSensors(h)
			if err != nil {
				return "", err
			}
			chip := param(p, 0)
			for _, t := range list {
				if chip == "" || t.chip == chip {
					return tempValue(t.value), nil
				}
			}
			return "", errNoChip
		})
	addBuiltin("sensor.temp.max.source", "sensor.temp.max.source[<chip>]", a, "Welke sensor de hoogste temperatuur levert, als chip en label (coretemp Package id 0)", "", "char",
		func(r *builtinRun, h *engHost, p []string) (string, error) {
			list, err := r.tempSensors(h)
			if err != nil {
				return "", err
			}
			chip := param(p, 0)
			for _, t := range list {
				if chip == "" || t.chip == chip {
					return t.name(), nil
				}
			}
			return "", errNoChip
		})
	addBuiltin("sensor.temp.discovery", "sensor.temp.discovery", g, "Ontdekking van de temperatuurchips van de node: {#CHIP}", "", "text",
		func(r *builtinRun, h *engHost, _ []string) (string, error) {
			list, err := r.tempSensors(h)
			if errors.Is(err, errNoValue) || naReason(err) != "" {
				return lld(nil)
			}
			if err != nil {
				return "", err
			}
			seen := map[string]bool{}
			var rows []map[string]string
			for _, t := range list {
				if !seen[t.chip] {
					seen[t.chip] = true
					rows = append(rows, map[string]string{"{#CHIP}": t.chip})
				}
			}
			sort.Slice(rows, func(i, j int) bool { return rows[i]["{#CHIP}"] < rows[j]["{#CHIP}"] })
			return lld(rows)
		})
}

// errNoChip: the node has sensors, but not this chip.
var errNoChip = notApplicable("deze temperatuurchip is er niet op deze node")

// errNoValue: the source gives no value now.
var errNoValue = errors.New("geen meetwaarde van de agent")

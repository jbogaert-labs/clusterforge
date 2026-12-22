package monitor

import (
	"errors"
	"fmt"
	"math"
	"strconv"
)

// Baselines (step 13 of the monitoring plan): instead of a fixed
// threshold, compare a node with itself. baseline.dev gives how far the
// last 15 minutes are from the same 15 minutes of the past 7 days, in
// standard deviations; vfs.fs.full.days says when a file system is full at
// the pace of the past 3 days.

const (
	baselineDays   = 7
	baselineMinPts = 4
	baselineWindow = "[15m]"
)

type baselineMetric struct {
	// expr gives one value per node_id for a window; %[1]s is the window
	// with its offset ("[15m] offset 2d").
	expr string
	// floor is the smallest standard deviation used: a node that is always
	// idle would otherwise alarm at the first small bump.
	floor float64
}

var baselineMetrics = map[string]baselineMetric{
	"cpu":    {`100 * (1 - avg by (node_id) (rate(node_cpu_seconds_total{mode="idle"}%[1]s)))`, 5},
	"load":   {`max by (node_id) (avg_over_time(node_load1%[1]s))`, 0.2},
	"memory": {`100 * (1 - max by (node_id) (avg_over_time(node_memory_MemAvailable_bytes%[1]s)) / max by (node_id) (avg_over_time(node_memory_MemTotal_bytes%[1]s)))`, 2},
	"swap":   {`100 * (1 - max by (node_id) (avg_over_time(node_memory_SwapFree_bytes%[1]s)) / (max by (node_id) (avg_over_time(node_memory_SwapTotal_bytes%[1]s)) > 0))`, 2},
}

func baselineExpr(m baselineMetric, day int) string {
	w := baselineWindow
	if day > 0 {
		w += " offset " + strconv.Itoa(day) + "d"
	}
	return fmt.Sprintf(m.expr, w)
}

// baseline gives the value of the last 15 minutes and the mean and
// standard deviation of the same window on the past days.
func (r *builtinRun) baseline(h *engHost, p []string) (cur, mean, sd float64, err error) {
	name := param(p, 0)
	if name == "" {
		name = "cpu"
	}
	m, ok := baselineMetrics[name]
	if !ok {
		return 0, 0, 0, fmt.Errorf("onbekende meting %q (cpu, load, memory, swap)", name)
	}
	s, err := r.promValue(h, baselineExpr(m, 0))
	if err != nil {
		return 0, 0, 0, err
	}
	cur, _ = strconv.ParseFloat(s, 64)
	var past []float64
	for day := 1; day <= baselineDays; day++ {
		s, err := r.promValue(h, baselineExpr(m, day))
		if err != nil {
			// A day without data (the node is new, or was off) does not count.
			continue
		}
		v, _ := strconv.ParseFloat(s, 64)
		past = append(past, v)
	}
	if len(past) < baselineMinPts {
		return 0, 0, 0, notApplicable(fmt.Sprintf("te weinig geschiedenis: %d van de %d dagen (minstens %d)", len(past), baselineDays, baselineMinPts))
	}
	for _, v := range past {
		mean += v
	}
	mean /= float64(len(past))
	for _, v := range past {
		sd += (v - mean) * (v - mean)
	}
	sd = math.Sqrt(sd / float64(len(past)))
	return cur, mean, math.Max(sd, m.floor), nil
}

func baselineDev(r *builtinRun, h *engHost, p []string) (string, error) {
	cur, mean, sd, err := r.baseline(h, p)
	if err != nil {
		return "", err
	}
	return strconv.FormatFloat((cur-mean)/sd, 'f', 2, 64), nil
}

func baselineMean(r *builtinRun, h *engHost, p []string) (string, error) {
	_, mean, _, err := r.baseline(h, p)
	if err != nil {
		return "", err
	}
	return formatFloat(mean), nil
}

// fsFullDays gives in how many days a file system is full at the pace of
// the past 3 days; -1 when it is not filling.
func fsFullDays(r *builtinRun, h *engHost, p []string) (string, error) {
	m, err := label("mountpoint", param(p, 0))
	if err != nil || param(p, 0) == "" {
		return "", errors.New("vfs.fs.full.days heeft een koppelpunt nodig: vfs.fs.full.days[/]")
	}
	window := param(p, 1)
	if window == "" {
		window = "3d"
	}
	if _, ok := map[string]bool{"1d": true, "3d": true, "7d": true}[window]; !ok {
		return "", fmt.Errorf("onbekend venster %q (1d, 3d, 7d)", window)
	}
	avail, err := r.promObject(h, `max by (node_id) (node_filesystem_avail_bytes{`+m+`})`, func() error { return r.fsGone(h, param(p, 0)) })
	if err != nil {
		return "", err
	}
	slope, err := r.promValue(h, `max by (node_id) (deriv(node_filesystem_avail_bytes{`+m+`}[`+window+`]))`)
	if err != nil {
		return "", err
	}
	a, _ := strconv.ParseFloat(avail, 64)
	d, _ := strconv.ParseFloat(slope, 64)
	return fullDays(a, d), nil
}

// fullDays turns free bytes and their change per second into days left.
func fullDays(avail, perSecond float64) string {
	if perSecond >= 0 {
		return "-1"
	}
	days := avail / (-perSecond * 86400)
	if days > 3650 {
		return "-1"
	}
	return strconv.FormatFloat(days, 'f', 1, 64)
}

func init() {
	const g = "baseline"
	addBuiltin("baseline.dev", "baseline.dev[<cpu|load|memory|swap>]", g, "Hoeveel standaardafwijkingen de laatste 15 minuten afwijken van hetzelfde kwartier op de vorige 7 dagen; positief is hoger dan gewoonlijk. Heeft minstens 4 dagen geschiedenis nodig", "", "float", baselineDev)
	addBuiltin("baseline.mean", "baseline.mean[<cpu|load|memory|swap>]", g, "De gewone waarde voor dit kwartier: het gemiddelde van hetzelfde kwartier op de vorige 7 dagen", "", "float", baselineMean)
	addBuiltin("vfs.fs.full.days", "vfs.fs.full.days[<koppelpunt>,<1d|3d|7d>]", g, "Over hoeveel dagen het bestandssysteem vol is in het tempo van het venster (standaard 3 dagen); -1 als het niet voller wordt", "d", "float", fsFullDays)
}

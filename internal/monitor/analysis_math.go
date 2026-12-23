package monitor

import (
	"math"
	"slices"

	"github.com/Jonasz1996/clusterforge/internal/metrics"
)

// The statistics behind data analysis (analysis.go) and the expression
// functions forecast, timeleft and anomaly. Everything here is plain
// math on a series of points, so it is tested without a database.

// median of xs; NaN for an empty slice. xs is not changed.
func median(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	m := len(s) / 2
	if len(s)%2 == 1 {
		return s[m]
	}
	return (s[m-1] + s[m]) / 2
}

// robustScale is the median absolute deviation scaled to a standard
// deviation (1.4826 for normal data).
func robustScale(xs []float64) float64 {
	if len(xs) == 0 {
		return math.NaN()
	}
	m := median(xs)
	dev := make([]float64, len(xs))
	for i, x := range xs {
		dev[i] = math.Abs(x - m)
	}
	return 1.4826 * median(dev)
}

// minScale keeps a nearly flat series from turning noise into anomalies:
// the scale is at least 1% of the typical level, and never zero.
func minScale(scale, level float64) float64 {
	floor := math.Max(math.Abs(level)*0.01, 1e-9)
	if math.IsNaN(scale) || scale < floor {
		return floor
	}
	return scale
}

// seasonPeriod picks the seasonality of a series with points step seconds
// apart: weekly with three weeks of data, daily with three days, else none.
// It gives the number of points per period (0 = no seasonality).
func seasonPeriod(n int, step int64) int {
	if step <= 0 {
		return 0
	}
	perDay := int(86400 / step)
	if perDay < 1 || 86400%step != 0 {
		return 0
	}
	switch {
	case n >= 21*perDay:
		return 7 * perDay
	case n >= 3*perDay:
		return perDay
	}
	return 0
}

// anomalyPoint is one point far from what the series usually does then.
type anomalyPoint struct {
	idx      int
	expected float64
	score    float64
}

// seasonalScores gives, for each point, the value expected at that moment
// (the median of the same moment in the other periods, or of the whole
// series without seasonality) and how many robust standard deviations the
// point is away from it.
func seasonalScores(pts []metrics.Point, step int64) (expected, scores []float64) {
	n := len(pts)
	expected = make([]float64, n)
	scores = make([]float64, n)
	if n == 0 {
		return
	}
	period := seasonPeriod(n, step)
	vals := make([]float64, n)
	for i, p := range pts {
		vals[i] = p.V
	}
	if period == 0 {
		m := median(vals)
		for i := range expected {
			expected[i] = m
		}
	} else {
		// Points are placed by time, not index, so gaps do not shift
		// the phase.
		phase := func(t int64) int { return int((t / step) % int64(period)) }
		byPhase := map[int][]int{}
		for i, p := range pts {
			ph := phase(p.T)
			byPhase[ph] = append(byPhase[ph], i)
		}
		for _, idx := range byPhase {
			for _, i := range idx {
				others := make([]float64, 0, len(idx))
				for _, j := range idx {
					if j != i {
						others = append(others, vals[j])
					}
				}
				if len(others) == 0 {
					expected[i] = vals[i]
					continue
				}
				expected[i] = median(others)
			}
		}
	}
	resid := make([]float64, n)
	for i := range vals {
		resid[i] = vals[i] - expected[i]
	}
	scale := minScale(robustScale(resid), median(vals))
	for i := range resid {
		scores[i] = resid[i] / scale
	}
	return
}

// anomalyWindows groups consecutive points whose score is at least
// threshold (in absolute value) and keeps the strongest point of each run.
func anomalyWindows(scores, expected []float64, threshold float64) []anomalyPoint {
	var out []anomalyPoint
	inRun := false
	for i, s := range scores {
		switch {
		case math.Abs(s) < threshold:
			inRun = false
		case !inRun:
			out = append(out, anomalyPoint{idx: i, expected: expected[i], score: s})
			inRun = true
		case math.Abs(s) > math.Abs(out[len(out)-1].score):
			out[len(out)-1] = anomalyPoint{idx: i, expected: expected[i], score: s}
		}
	}
	return out
}

// linearFit is a least-squares line through the points: value = a + b*t
// with t in seconds, and how well it fits (R², 0 to 1).
func linearFit(ts, vs []float64) (a, b, r2 float64, ok bool) {
	n := float64(len(ts))
	if len(ts) < 3 || len(ts) != len(vs) {
		return 0, 0, 0, false
	}
	var mt, mv float64
	for i := range ts {
		mt += ts[i]
		mv += vs[i]
	}
	mt /= n
	mv /= n
	var stt, stv, svv float64
	for i := range ts {
		dt, dv := ts[i]-mt, vs[i]-mv
		stt += dt * dt
		stv += dt * dv
		svv += dv * dv
	}
	if stt == 0 {
		return 0, 0, 0, false
	}
	b = stv / stt
	a = mv - b*mt
	if svv == 0 {
		return a, b, 1, true
	}
	r2 = stv * stv / (stt * svv)
	return a, b, r2, true
}

// timeLeft gives the seconds from now until the fitted line reaches limit;
// -1 when it never does (flat, or heading away from it).
func timeLeft(a, b, now, limit float64) float64 {
	if b == 0 {
		return -1
	}
	t := (limit - a) / b
	if t < now {
		return -1
	}
	return t - now
}

// steadyShare is the part of the whole movement that each third of the
// window has to bring for the movement to count as steady.
const steadyShare = 0.1

// steady says whether the values moved towards limit during the whole
// window from..to (seconds): each third of the window brings at least a
// tenth of the total movement. A burst, such as one large file on a disk,
// moves the value in one third only, and a line through it says nothing
// about where the value goes. ts and vs are the samples in any order.
func steady(ts, vs []float64, from, to, limit float64) bool {
	if len(ts) != len(vs) || to <= from {
		return false
	}
	type point struct {
		t, v float64
		ok   bool
	}
	// The oldest sample of the window, and the newest of each third.
	var first point
	var last [3]point
	third := (to - from) / 3
	for i, t := range ts {
		if t < from || t > to {
			continue
		}
		if !first.ok || t < first.t {
			first = point{t, vs[i], true}
		}
		k := min(int((t-from)/third), 2)
		if !last[k].ok || t > last[k].t {
			last[k] = point{t, vs[i], true}
		}
	}
	// The window has to be covered from its first third on.
	if !first.ok || !last[0].ok || !last[1].ok || !last[2].ok || first.t >= last[0].t {
		return false
	}
	total := last[2].v - first.v
	if total == 0 || (limit > last[2].v) != (total > 0) {
		return false
	}
	prev := first.v
	for _, p := range last {
		if (p.v-prev)/total < steadyShare {
			return false
		}
		prev = p.v
	}
	return true
}

// pearson is the correlation of two equally long series; ok is false when
// one of them is flat or too short.
func pearson(x, y []float64) (float64, bool) {
	n := len(x)
	if n < 3 || n != len(y) {
		return 0, false
	}
	var mx, my float64
	for i := range x {
		mx += x[i]
		my += y[i]
	}
	mx /= float64(n)
	my /= float64(n)
	var sxy, sxx, syy float64
	for i := range x {
		dx, dy := x[i]-mx, y[i]-my
		sxy += dx * dy
		sxx += dx * dx
		syy += dy * dy
	}
	if sxx == 0 || syy == 0 {
		return 0, false
	}
	return sxy / math.Sqrt(sxx*syy), true
}

// diffs gives the change from each point to the next, keyed by the time of
// the later point. Correlating changes instead of levels keeps two series
// that both just grow from looking related.
func diffs(pts []metrics.Point) map[int64]float64 {
	out := make(map[int64]float64, len(pts))
	for i := 1; i < len(pts); i++ {
		out[pts[i].T] = pts[i].V - pts[i-1].V
	}
	return out
}

// lagCorrelation compares the changes of a and b with b shifted by
// -maxLag..maxLag steps, and gives the strongest correlation, the lag in
// steps (positive: b follows a) and how many points it rests on.
func lagCorrelation(a, b map[int64]float64, step int64, maxLag int, minPoints int) (r float64, lag, n int, ok bool) {
	// Lags are tried from small to large; a larger lag only wins when it
	// is clearly stronger.
	for i := 0; i <= 2*maxLag; i++ {
		l := (i + 1) / 2
		if i%2 == 1 {
			l = -l
		}
		var x, y []float64
		for t, va := range a {
			if vb, found := b[t+int64(l)*step]; found {
				x = append(x, va)
				y = append(y, vb)
			}
		}
		if len(x) < minPoints {
			continue
		}
		c, good := pearson(x, y)
		if !good {
			continue
		}
		if !ok || math.Abs(c) > math.Abs(r)+0.02 {
			r, lag, n, ok = c, l, len(x), true
		}
	}
	return
}

func absInt(i int) int {
	if i < 0 {
		return -i
	}
	return i
}

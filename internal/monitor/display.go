package monitor

import (
	"math"
	"strconv"
	"strings"
)

// Values as a person reads them, for the text a problem and its alert
// carry. The units are those of the item: s becomes a duration, B a size,
// and any other unit follows the number.

// displayMax bounds a text value in an alert.
const displayMax = 400

// displayValue writes a value of an item with its units.
func displayValue(v, units string) string {
	v = strings.TrimSpace(v)
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		if r := []rune(v); len(r) > displayMax {
			return string(r[:displayMax]) + "…"
		}
		return v
	}
	switch units {
	case "":
		return shortNumber(f)
	case "s":
		if f < 0 {
			return shortNumber(f)
		}
		return displayDuration(f)
	case "B":
		return displaySize(f, 1024, []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"})
	case "bps":
		return displaySize(f, 1000, []string{"bps", "Kbps", "Mbps", "Gbps", "Tbps"})
	}
	return shortNumber(f) + " " + units
}

// shortNumber writes a number with at most two decimals.
func shortNumber(f float64) string {
	return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64)
}

// displayDuration writes seconds as its two largest parts: 2d 4h, 3h 12m,
// 45s.
func displayDuration(sec float64) string {
	n := int64(math.Round(sec))
	parts := []struct {
		unit string
		size int64
	}{{"d", 86400}, {"h", 3600}, {"m", 60}, {"s", 1}}
	var out []string
	for _, p := range parts {
		if n >= p.size && len(out) < 2 {
			out = append(out, strconv.FormatInt(n/p.size, 10)+p.unit)
			n %= p.size
		} else if len(out) > 0 {
			// Only parts that follow each other: 2d 4h, not 2d 10m.
			break
		}
	}
	if len(out) == 0 {
		return "0s"
	}
	return strings.Join(out, " ")
}

// displaySize scales a number by step and names the scale.
func displaySize(f, step float64, names []string) string {
	i := 0
	for math.Abs(f) >= step && i < len(names)-1 {
		f /= step
		i++
	}
	if i == 0 || math.Abs(f) >= 100 {
		return strconv.FormatFloat(math.Round(f), 'f', -1, 64) + " " + names[i]
	}
	return strconv.FormatFloat(math.Round(f*10)/10, 'f', -1, 64) + " " + names[i]
}

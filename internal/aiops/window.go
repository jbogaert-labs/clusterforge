package aiops

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Windows zijn de minuten van elk uur waarin ClusterForge de GPU mag
// gebruiken (Jonas 7/12: de 3060 Ti is in tijdsloten verdeeld, :00-15
// AI-verslag, :20-35 upscaling, :45-60 pentest). Een venster loopt van From
// tot To (exclusief), in minuten 0-60; 50-10 loopt over het uur heen. Geen
// vensters betekent altijd.
type Windows []Window

type Window struct{ From, To int }

// DefaultWindows: samen met AI-verslag (hetzelfde model staat dan al in de
// GPU), de vrije minuten erna en die tussen upscaling en pentest. Nooit
// tijdens upscaling (:20-35) of pentest (:45-60).
const DefaultWindows = "00-20,35-45"

// ParseWindows leest "00-20,35-45". Leeg, * of altijd is altijd.
func ParseWindows(s string) (Windows, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" || s == "*" || s == "altijd" {
		return nil, nil
	}
	var out Windows
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), ":"))
		if part == "" {
			continue
		}
		a, b, ok := strings.Cut(part, "-")
		if !ok {
			return nil, fmt.Errorf("venster %q: schrijf het als van-tot in minuten, zoals 00-20", part)
		}
		from, err1 := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(a), ":"))
		to, err2 := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(b), ":"))
		switch {
		case err1 != nil || err2 != nil:
			return nil, fmt.Errorf("venster %q: van en tot zijn minuten (0-60)", part)
		case from < 0 || from > 59 || to < 0 || to > 60:
			return nil, fmt.Errorf("venster %q: van ligt tussen 0 en 59, tot tussen 0 en 60", part)
		case from == to:
			return nil, fmt.Errorf("venster %q is leeg", part)
		}
		if to == 0 {
			to = 60
		}
		out = append(out, Window{From: from, To: to})
	}
	if len(out) == 0 {
		return nil, nil
	}
	slices.SortFunc(out, func(a, b Window) int { return a.From - b.From })
	return out, nil
}

// String schrijft de vensters zoals ParseWindows ze leest.
func (ws Windows) String() string {
	if len(ws) == 0 {
		return ""
	}
	parts := make([]string, len(ws))
	for i, w := range ws {
		parts[i] = fmt.Sprintf("%02d-%02d", w.From, w.To)
	}
	return strings.Join(parts, ",")
}

// Label is de leesbare vorm, zoals ":00-:20 en :35-:45 van elk uur".
func (ws Windows) Label() string {
	if len(ws) == 0 {
		return "altijd"
	}
	parts := make([]string, len(ws))
	for i, w := range ws {
		parts[i] = fmt.Sprintf(":%02d-:%02d", w.From, w.To%60)
	}
	return joinNL(parts) + " van elk uur"
}

func joinNL(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " en " + parts[len(parts)-1]
}

func (w Window) contains(min int) bool {
	if w.From < w.To {
		return min >= w.From && min < w.To
	}
	return min >= w.From || min < w.To
}

// Open zegt of het venster nu open is, en tot wanneer. Zonder vensters is
// het altijd open (closes is dan nul).
func (ws Windows) Open(now time.Time) (bool, time.Time) {
	if len(ws) == 0 {
		return true, time.Time{}
	}
	hour := hourOf(now)
	min := now.Minute()
	for _, w := range ws {
		if !w.contains(min) {
			continue
		}
		// Het einde: in dit uur of het volgende (over het uur heen).
		end := hour.Add(time.Duration(w.To) * time.Minute)
		if w.From > w.To && min >= w.From || !end.After(now) {
			end = end.Add(time.Hour)
		}
		// Een venster dat aansluit op een volgend (00-20 en 20-30) telt als één.
		for _, n := range ws {
			if n != w && n.From == w.To%60 {
				end = end.Add(time.Duration(n.length()) * time.Minute)
			}
		}
		return true, end
	}
	return false, time.Time{}
}

func (w Window) length() int {
	if w.From < w.To {
		return w.To - w.From
	}
	return 60 - w.From + w.To
}

// Next geeft wanneer het eerstvolgende venster opent (now zelf als het al
// open is).
func (ws Windows) Next(now time.Time) time.Time {
	if open, _ := ws.Open(now); open {
		return now
	}
	hour := hourOf(now)
	best := time.Time{}
	for _, w := range ws {
		t := hour.Add(time.Duration(w.From) * time.Minute)
		if !t.After(now) {
			t = t.Add(time.Hour)
		}
		if best.IsZero() || t.Before(best) {
			best = t
		}
	}
	return best
}

// hourOf is het begin van het uur van t in zijn eigen tijdzone (Truncate
// rekent in UTC en klopt niet bij een tijdzone met een half uur).
func hourOf(t time.Time) time.Time {
	return t.Add(-time.Duration(t.Minute())*time.Minute - time.Duration(t.Second())*time.Second - time.Duration(t.Nanosecond()))
}

package monitor

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"runtime/metrics"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"
	"github.com/google/uuid"
)

// Item preprocessing (step 20), as in Zabbix: every value goes through
// the steps of its item before it is kept, and the value of a master item
// goes on to its dependent items, each with its own steps. A step that
// fails makes the item unsupported with its error, unless its error
// handler discards the value or puts a custom value or error in place.

// ppState is what the change and throttling steps remember per item.
type ppState struct {
	prevNum  float64
	prevAt   time.Time
	hasPrev  bool
	lastSent string
	sentAt   time.Time
	hasSent  bool
}

type ppKey struct {
	host uuid.UUID
	key  string
	step int
}

// ppResult is the outcome of the steps.
type ppResult struct {
	value   string
	discard bool
	err     string
}

// jsTimeout bounds one JavaScript step.
const jsTimeout = 5 * time.Second

// JavaScript steps run inside the server process, and goja has no memory
// limit of its own (security review CF-17). Input and output are capped,
// at most jsSlots steps run at once, and a watchdog stops a step when the
// heap grows by more than jsHeapGrowth while it runs.
const (
	maxJSValue   = 4 << 20
	jsSlots      = 4
	jsWatchEvery = 25 * time.Millisecond
)

// jsHeapGrowth is a variable only so the test can use a lower limit.
var jsHeapGrowth uint64 = 256 << 20

var jsSem = make(chan struct{}, jsSlots)

// heapBytes is the live heap, read cheaply from runtime/metrics.
func heapBytes() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return s[0].Value.Uint64()
}

// errJSMemory is the interrupt value of the memory watchdog.
const errJSMemory = "geheugen"

func init() {
	// Discovery rules use the same steps (lld.go).
	for _, t := range []string{"MULTIPLIER", "RTRIM", "LTRIM", "BOOL_TO_DECIMAL", "OCTAL_TO_DECIMAL", "HEX_TO_DECIMAL",
		"IN_RANGE", "MATCHES_REGEX", "NOT_MATCHES_REGEX", "CHECK_JSON_ERROR", "CHECK_REGEX_ERROR", "JAVASCRIPT",
		"PROMETHEUS_PATTERN", "PROMETHEUS_TO_JSON", "CSV_TO_JSON", "SNMP_WALK_VALUE", "SNMP_WALK_TO_JSON", "SNMP_GET_VALUE"} {
		t := t
		preprocessors[t] = func(st Step, v string, expand func(string) string) (string, error) {
			out, _, err := stepValue(Step{Type: t, Parameters: expandAll(st.Parameters, expand)}, v, nil, time.Time{})
			return out, err
		}
	}
}

func expandAll(ps []string, expand func(string) string) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = expand(p)
	}
	return out
}

// preprocess runs the steps of an item on a value. errText is the error of
// reading the value; only CHECK_NOT_SUPPORTED looks at it.
func (s *Service) preprocess(host uuid.UUID, key string, steps []Step, value, errText string, at time.Time, expand func(string) string) ppResult {
	for i, st := range steps {
		params := expandAll(st.Parameters, expand)
		if errText != "" {
			if st.Type != "CHECK_NOT_SUPPORTED" {
				continue
			}
			// The error goes on as a value only with a handler.
			res, handled := handleError(st, errText)
			if handled {
				return res
			}
			return ppResult{err: errText}
		}
		if st.Type == "CHECK_NOT_SUPPORTED" {
			continue
		}
		var state *ppState
		switch st.Type {
		case "SIMPLE_CHANGE", "CHANGE_PER_SECOND", "DISCARD_UNCHANGED", "DISCARD_UNCHANGED_HEARTBEAT":
			k := ppKey{host, key, i}
			s.eng.mu.Lock()
			if s.eng.pp == nil {
				s.eng.pp = map[ppKey]*ppState{}
			}
			state = s.eng.pp[k]
			if state == nil {
				state = &ppState{}
				s.eng.pp[k] = state
			}
			s.eng.mu.Unlock()
		}
		out, discard, err := stepValue(Step{Type: st.Type, Parameters: params}, value, state, at)
		if discard {
			return ppResult{discard: true}
		}
		if err != nil {
			res, handled := handleError(st, err.Error())
			if handled {
				if res.discard || res.err != "" {
					return res
				}
				value = res.value
				continue
			}
			return ppResult{err: fmt.Sprintf("preprocessing stap %d (%s): %s", i+1, st.Type, err.Error())}
		}
		value = out
	}
	if errText != "" {
		return ppResult{err: errText}
	}
	return ppResult{value: value}
}

// handleError applies the error handler of a step.
func handleError(st Step, msg string) (ppResult, bool) {
	switch st.ErrorHandler {
	case "DISCARD_VALUE":
		return ppResult{discard: true}, true
	case "CUSTOM_VALUE":
		return ppResult{value: st.ErrorHandlerParams}, true
	case "CUSTOM_ERROR":
		return ppResult{err: st.ErrorHandlerParams}, true
	}
	return ppResult{}, false
}

func p0(st Step, i int) string {
	if i < len(st.Parameters) {
		return st.Parameters[i]
	}
	return ""
}

func numOf(v string) (float64, error) {
	f, ok := parseNumber(strings.TrimSpace(v))
	if !ok {
		return 0, fmt.Errorf("%q is geen getal", v)
	}
	return f, nil
}

// stepValue runs one step. state is set for the steps that remember the
// previous value.
func stepValue(st Step, v string, state *ppState, at time.Time) (string, bool, error) {
	switch st.Type {
	case "MULTIPLIER":
		f, err := numOf(v)
		if err != nil {
			return "", false, err
		}
		m, err := numOf(p0(st, 0))
		if err != nil {
			return "", false, err
		}
		return formatFloat(f * m), false, nil
	case "RTRIM":
		return strings.TrimRight(v, p0(st, 0)), false, nil
	case "LTRIM":
		return strings.TrimLeft(v, p0(st, 0)), false, nil
	case "TRIM":
		return strings.Trim(v, p0(st, 0)), false, nil
	case "STR_REPLACE":
		return strings.ReplaceAll(v, unescapeParam(p0(st, 0)), unescapeParam(p0(st, 1))), false, nil
	case "REGEX":
		re, err := regexp.Compile(p0(st, 0))
		if err != nil {
			return "", false, errors.New("ongeldige reguliere expressie")
		}
		m := re.FindStringSubmatch(v)
		if m == nil {
			return "", false, errors.New("reguliere expressie vindt niets")
		}
		return expandGroups(p0(st, 1), m), false, nil
	case "BOOL_TO_DECIMAL":
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "t", "yes", "y", "on", "up", "running", "enabled", "available", "ok", "1":
			return "1", false, nil
		case "false", "f", "no", "n", "off", "down", "unused", "disabled", "unavailable", "err", "0":
			return "0", false, nil
		}
		return "", false, fmt.Errorf("%q is geen booleaanse waarde", v)
	case "OCTAL_TO_DECIMAL", "HEX_TO_DECIMAL":
		base := 8
		t := strings.TrimSpace(v)
		if st.Type == "HEX_TO_DECIMAL" {
			base = 16
			t = strings.TrimPrefix(strings.TrimPrefix(t, "0x"), "0X")
			t = strings.ReplaceAll(t, " ", "")
		}
		n, err := strconv.ParseUint(t, base, 64)
		if err != nil {
			return "", false, fmt.Errorf("%q is geen getal in basis %d", v, base)
		}
		return strconv.FormatUint(n, 10), false, nil
	case "JSONPATH":
		out, err := queryJSON(v, p0(st, 0))
		return out, false, err
	case "IN_RANGE":
		f, err := numOf(v)
		if err != nil {
			return "", false, err
		}
		if lo := p0(st, 0); lo != "" {
			if l, err := numOf(lo); err == nil && f < l {
				return "", false, fmt.Errorf("%s ligt onder %s", v, lo)
			}
		}
		if hi := p0(st, 1); hi != "" {
			if h, err := numOf(hi); err == nil && f > h {
				return "", false, fmt.Errorf("%s ligt boven %s", v, hi)
			}
		}
		return v, false, nil
	case "MATCHES_REGEX", "NOT_MATCHES_REGEX":
		re, err := regexp.Compile(p0(st, 0))
		if err != nil {
			return "", false, errors.New("ongeldige reguliere expressie")
		}
		if re.MatchString(v) != (st.Type == "MATCHES_REGEX") {
			if st.Type == "MATCHES_REGEX" {
				return "", false, fmt.Errorf("waarde past niet bij %q", p0(st, 0))
			}
			return "", false, fmt.Errorf("waarde past bij %q", p0(st, 0))
		}
		return v, false, nil
	case "CHECK_JSON_ERROR":
		if msg, err := queryJSON(v, p0(st, 0)); err == nil && msg != "" && msg != "null" {
			return "", false, errors.New(msg)
		}
		return v, false, nil
	case "CHECK_REGEX_ERROR":
		re, err := regexp.Compile(p0(st, 0))
		if err != nil {
			return "", false, errors.New("ongeldige reguliere expressie")
		}
		if m := re.FindStringSubmatch(v); m != nil {
			return "", false, errors.New(expandGroups(p0(st, 1), m))
		}
		return v, false, nil
	case "SIMPLE_CHANGE", "CHANGE_PER_SECOND":
		f, err := numOf(v)
		if err != nil {
			return "", false, err
		}
		prev, prevAt, had := state.prevNum, state.prevAt, state.hasPrev
		state.prevNum, state.prevAt, state.hasPrev = f, at, true
		if !had {
			return "", true, nil // the first value only sets the base
		}
		d := f - prev
		if d < 0 {
			return "", true, nil // counter reset
		}
		if st.Type == "SIMPLE_CHANGE" {
			return formatFloat(d), false, nil
		}
		secs := at.Sub(prevAt).Seconds()
		if secs <= 0 {
			return "", true, nil
		}
		return formatFloat(d / secs), false, nil
	case "DISCARD_UNCHANGED", "DISCARD_UNCHANGED_HEARTBEAT":
		if state.hasSent && state.lastSent == v {
			if st.Type == "DISCARD_UNCHANGED" {
				return "", true, nil
			}
			hb, err := zbxSeconds(p0(st, 0))
			if err != nil {
				return "", false, err
			}
			if at.Sub(state.sentAt) < hb {
				return "", true, nil
			}
		}
		state.lastSent, state.sentAt, state.hasSent = v, at, true
		return v, false, nil
	case "JAVASCRIPT":
		out, err := runJS(p0(st, 0), v)
		return out, false, err
	case "PROMETHEUS_PATTERN":
		out, err := promPattern(v, p0(st, 0), p0(st, 1), p0(st, 2))
		return out, false, err
	case "PROMETHEUS_TO_JSON":
		out, err := promToJSON(v, p0(st, 0))
		return out, false, err
	case "CSV_TO_JSON":
		out, err := csvToJSON(v, p0(st, 0), p0(st, 1), p0(st, 2))
		return out, false, err
	case "SNMP_WALK_VALUE":
		out, err := snmpWalkValue(v, p0(st, 0), p0(st, 1))
		return out, false, err
	case "SNMP_WALK_TO_JSON":
		out, err := snmpWalkToJSON(v, st.Parameters)
		return out, false, err
	case "SNMP_GET_VALUE":
		out, err := snmpFormat(v, p0(st, 0))
		return out, false, err
	}
	return "", false, fmt.Errorf("preprocessing %s wordt niet ondersteund", st.Type)
}

// unescapeParam undoes \n, \t and \\ in a STR_REPLACE parameter.
func unescapeParam(s string) string {
	return strings.NewReplacer(`\n`, "\n", `\r`, "\r", `\t`, "\t", `\s`, " ", `\\`, `\`).Replace(s)
}

// zbxSeconds reads 30, 30s, 5m, 1h, 1d or 1w.
func zbxSeconds(s string) (time.Duration, error) {
	f, ok := parseNumber(s)
	if !ok || f < 0 {
		return 0, fmt.Errorf("ongeldige tijd %q", s)
	}
	return time.Duration(f * float64(time.Second)), nil
}

// --- JavaScript --------------------------------------------------------------------

// runJS runs a Zabbix preprocessing script: the body of a function with
// the value as its argument, returning the new value. There is no network
// or file access; Zabbix.log and console.log do nothing.
func runJS(script, value string) (string, error) {
	if len(value) > maxJSValue {
		return "", fmt.Errorf("JavaScript: de waarde is groter dan %d MiB", maxJSValue>>20)
	}
	jsSem <- struct{}{}
	defer func() { <-jsSem }()
	vm := goja.New()
	noop := func(goja.FunctionCall) goja.Value { return goja.Undefined() }
	z := vm.NewObject()
	_ = z.Set("log", noop)
	_ = vm.Set("Zabbix", z)
	con := vm.NewObject()
	_ = con.Set("log", noop)
	_ = vm.Set("console", con)
	timer := time.AfterFunc(jsTimeout, func() { vm.Interrupt("tijdslimiet") })
	defer timer.Stop()
	stop := make(chan struct{})
	defer close(stop)
	// The limit is read here, not in the watchdog: a watchdog that is still
	// running when the step ended must not read the variable.
	go func(limit uint64) {
		t := time.NewTicker(jsWatchEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if heapBytes() > limit {
					vm.Interrupt(errJSMemory)
					return
				}
			}
		}
	}(heapBytes() + jsHeapGrowth)
	fn, err := vm.RunString("(function (value) {\n" + script + "\n})")
	if err != nil {
		return "", fmt.Errorf("JavaScript: %s", jsErr(err))
	}
	call, ok := goja.AssertFunction(fn)
	if !ok {
		return "", errors.New("JavaScript: geen functie")
	}
	res, err := call(goja.Undefined(), vm.ToValue(value))
	if err != nil {
		return "", fmt.Errorf("JavaScript: %s", jsErr(err))
	}
	if goja.IsUndefined(res) || goja.IsNull(res) {
		return "", nil
	}
	out := ""
	if o, ok := res.Export().(map[string]any); ok {
		b, _ := json.Marshal(o)
		out = string(b)
	} else {
		out = res.String()
	}
	if len(out) > maxJSValue {
		return "", fmt.Errorf("JavaScript: het resultaat is groter dan %d MiB", maxJSValue>>20)
	}
	return out, nil
}

func jsErr(err error) string {
	var ex *goja.Exception
	if errors.As(err, &ex) {
		return ex.Value().String()
	}
	var in *goja.InterruptedError
	if errors.As(err, &in) {
		if v, _ := in.Value().(string); v == errJSMemory {
			return fmt.Sprintf("script gebruikte meer dan %d MiB geheugen", jsHeapGrowth>>20)
		}
		return "script duurde langer dan 5 s"
	}
	return err.Error()
}

// --- Prometheus ---------------------------------------------------------------------

type promLine struct {
	name   string
	labels map[string]string
	value  string
	raw    string
}

// parsePromText reads the Prometheus text format, with the HELP and TYPE
// of each metric.
func parsePromText(text string) ([]promLine, map[string][2]string) {
	var out []promLine
	meta := map[string][2]string{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if rest, ok := strings.CutPrefix(line, "# HELP "); ok {
			n, h, _ := strings.Cut(rest, " ")
			m := meta[n]
			m[0] = h
			meta[n] = m
			continue
		}
		if rest, ok := strings.CutPrefix(line, "# TYPE "); ok {
			n, t, _ := strings.Cut(rest, " ")
			m := meta[n]
			m[1] = t
			meta[n] = m
			continue
		}
		if strings.HasPrefix(line, "#") {
			continue
		}
		pl := promLine{labels: map[string]string{}, raw: line}
		rest := line
		if i := strings.IndexByte(line, '{'); i >= 0 {
			j := strings.LastIndexByte(line, '}')
			if j < i {
				continue
			}
			pl.name = line[:i]
			parsePromLabels(line[i+1:j], pl.labels)
			rest = strings.TrimSpace(line[j+1:])
		} else {
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			pl.name, rest = f[0], strings.Join(f[1:], " ")
		}
		f := strings.Fields(rest)
		if len(f) == 0 {
			continue
		}
		pl.value = f[0]
		out = append(out, pl)
	}
	return out, meta
}

func parsePromLabels(s string, into map[string]string) {
	for len(s) > 0 {
		s = strings.TrimLeft(s, ", ")
		eq := strings.IndexByte(s, '=')
		if eq < 0 || eq+1 >= len(s) || s[eq+1] != '"' {
			return
		}
		name := strings.TrimSpace(s[:eq])
		var b strings.Builder
		i := eq + 2
		for ; i < len(s) && s[i] != '"'; i++ {
			if s[i] == '\\' && i+1 < len(s) {
				i++
				switch s[i] {
				case 'n':
					b.WriteByte('\n')
				default:
					b.WriteByte(s[i])
				}
				continue
			}
			b.WriteByte(s[i])
		}
		into[name] = b.String()
		if i >= len(s) {
			return
		}
		s = s[i+1:]
	}
}

// promSelector is a pattern such as name{label="x",other=~"y.*"}; the
// name may also be given as __name__ in the labels.
type promSelector struct {
	name  string
	conds []promCond
}

type promCond struct {
	label, op, value string
	re               *regexp.Regexp
}

func parsePromSelector(p string) (promSelector, error) {
	p = strings.TrimSpace(p)
	var sel promSelector
	body := ""
	if i := strings.IndexByte(p, '{'); i >= 0 {
		if !strings.HasSuffix(p, "}") {
			return sel, fmt.Errorf("ongeldig Prometheus-patroon %q", p)
		}
		sel.name = strings.TrimSpace(p[:i])
		body = p[i+1 : len(p)-1]
	} else {
		sel.name = p
	}
	for _, part := range splitTop(body, ',') {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var op string
		for _, o := range []string{"=~", "!~", "!=", "="} {
			if strings.Contains(part, o) {
				op = o
				break
			}
		}
		if op == "" {
			return sel, fmt.Errorf("ongeldig Prometheus-patroon %q", p)
		}
		l, v, _ := strings.Cut(part, op)
		v, err := jpUnquote(strings.TrimSpace(v))
		if err != nil {
			return sel, fmt.Errorf("ongeldig Prometheus-patroon %q", p)
		}
		c := promCond{label: strings.TrimSpace(l), op: op, value: v}
		if op == "=~" || op == "!~" {
			if c.re, err = regexp.Compile("^(?:" + v + ")$"); err != nil {
				return sel, fmt.Errorf("ongeldige reguliere expressie %q", v)
			}
		}
		if c.label == "__name__" && op == "=" {
			sel.name = v
			continue
		}
		sel.conds = append(sel.conds, c)
	}
	return sel, nil
}

func (sel promSelector) match(l promLine) bool {
	if sel.name != "" && sel.name != l.name {
		return false
	}
	for _, c := range sel.conds {
		v := l.labels[c.label]
		if c.label == "__name__" {
			v = l.name
		}
		switch c.op {
		case "=":
			if v != c.value {
				return false
			}
		case "!=":
			if v == c.value {
				return false
			}
		case "=~":
			if !c.re.MatchString(v) {
				return false
			}
		case "!~":
			if c.re.MatchString(v) {
				return false
			}
		}
	}
	return true
}

// promPattern is the Zabbix step PROMETHEUS_PATTERN: output "value" (the
// default) needs exactly one match, "label" gives a label of it, and
// "function" applies sum, min, max, avg or count to all matches.
func promPattern(text, pattern, output, arg string) (string, error) {
	sel, err := parsePromSelector(pattern)
	if err != nil {
		return "", err
	}
	lines, _ := parsePromText(text)
	var hits []promLine
	for _, l := range lines {
		if sel.match(l) {
			hits = append(hits, l)
		}
	}
	switch output {
	case "", "value":
		if len(hits) != 1 {
			return "", fmt.Errorf("%d regels passen bij %q; verwacht één", len(hits), pattern)
		}
		return hits[0].value, nil
	case "label":
		if len(hits) == 0 {
			return "", fmt.Errorf("geen regel past bij %q", pattern)
		}
		return hits[0].labels[arg], nil
	case "function":
		if arg == "count" {
			return strconv.Itoa(len(hits)), nil
		}
		if len(hits) == 0 {
			return "", fmt.Errorf("geen regel past bij %q", pattern)
		}
		var sum float64
		mn, mx := math.Inf(1), math.Inf(-1)
		for _, h := range hits {
			f, err := numOf(h.value)
			if err != nil {
				return "", err
			}
			sum += f
			mn, mx = math.Min(mn, f), math.Max(mx, f)
		}
		switch arg {
		case "sum":
			return formatFloat(sum), nil
		case "min":
			return formatFloat(mn), nil
		case "max":
			return formatFloat(mx), nil
		case "avg":
			return formatFloat(sum / float64(len(hits))), nil
		}
		return "", fmt.Errorf("onbekende functie %q", arg)
	}
	return "", fmt.Errorf("onbekende uitvoer %q", output)
}

// promToJSON is the Zabbix step PROMETHEUS_TO_JSON.
func promToJSON(text, pattern string) (string, error) {
	sel := promSelector{}
	if strings.TrimSpace(pattern) != "" {
		var err error
		if sel, err = parsePromSelector(pattern); err != nil {
			return "", err
		}
	}
	lines, meta := parsePromText(text)
	out := []map[string]any{}
	for _, l := range lines {
		if !sel.match(l) {
			continue
		}
		base := l.name
		for _, suf := range []string{"_bucket", "_sum", "_count"} {
			if b, ok := strings.CutSuffix(base, suf); ok && meta[b][1] != "" {
				base = b
			}
		}
		e := map[string]any{"name": l.name, "value": l.value, "line_raw": l.raw}
		if len(l.labels) > 0 {
			e["labels"] = l.labels
		}
		if m, ok := meta[base]; ok {
			e["help"], e["type"] = m[0], m[1]
		}
		out = append(out, e)
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// csvToJSON is the Zabbix step CSV_TO_JSON: delimiter, quote character,
// and whether the first line holds the names (1, the default).
func csvToJSON(text, delim, quote, header string) (string, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	if delim != "" {
		r.Comma = []rune(delim)[0]
	}
	if quote != "" && quote != `"` {
		return "", errors.New("alleen \" als aanhalingsteken wordt ondersteund")
	}
	rows, err := r.ReadAll()
	if err != nil {
		return "", fmt.Errorf("CSV onleesbaar: %s", err.Error())
	}
	out := []map[string]string{}
	var names []string
	for i, row := range rows {
		if i == 0 && header != "0" {
			names = row
			continue
		}
		m := map[string]string{}
		for j, v := range row {
			k := strconv.Itoa(j + 1)
			if j < len(names) && names[j] != "" {
				k = names[j]
			}
			m[k] = v
		}
		out = append(out, m)
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// --- value maps -------------------------------------------------------------------

// mapValue gives the text a value map shows for a value, or "" when none
// applies. The mapping types are those of Zabbix 6: equal (default),
// greater or equal, less or equal, a range list, a regular expression and
// a default.
func mapValue(vm ValueMap, v string) string {
	f, isNum := parseNumber(strings.TrimSpace(v))
	def := ""
	for _, m := range vm.Mappings {
		switch m.Type {
		case "", "EQUAL":
			if m.Value == v {
				return m.NewValue
			}
		case "GREATER_OR_EQUAL":
			if x, ok := parseNumber(m.Value); ok && isNum && f >= x {
				return m.NewValue
			}
		case "LESS_OR_EQUAL":
			if x, ok := parseNumber(m.Value); ok && isNum && f <= x {
				return m.NewValue
			}
		case "IN_RANGE":
			if isNum && inRanges(m.Value, f) {
				return m.NewValue
			}
		case "REGEXP":
			if re, err := regexp.Compile(m.Value); err == nil && re.MatchString(v) {
				return m.NewValue
			}
		case "DEFAULT":
			def = m.NewValue
		}
	}
	return def
}

// inRanges reads "1-10,20,-5--1".
func inRanges(list string, f float64) bool {
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if x, ok := parseNumber(part); ok {
			if f == x {
				return true
			}
			continue
		}
		// Split on the dash that separates two numbers.
		for i := 1; i < len(part); i++ {
			if part[i] != '-' {
				continue
			}
			lo, ok1 := parseNumber(part[:i])
			hi, ok2 := parseNumber(part[i+1:])
			if ok1 && ok2 {
				if f >= lo && f <= hi {
					return true
				}
				break
			}
		}
	}
	return false
}

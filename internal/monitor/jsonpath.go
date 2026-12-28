package monitor

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// JSONPath as Zabbix preprocessing and low-level discovery use it:
//
//	$.data[*].name   $['a b'][0]   $..fsname   $[1:3]   $.a[-1]
//	$[?(@.fstype == "ext4" && @.bytes.pused > 80)].fsname
//	$.items.length()   $[*].bytes.used.sum()   $[?(@.name=~"^eth")].first()
//	$.['a b']   $.list.[?(@.id == 1)]   $..['name']   $..[?(@.id)]   $..*
//	$[?(@.label == "x")].values.first().first()
//
// A definite path (no wildcard, slice, filter or deep scan) gives one value;
// otherwise the matches as an array. A function turns the matches so far
// into one value; the path may go on after it.

type jpSeg struct {
	kind  string // name, index, wild, slice, filter, deep, union, func
	name  string
	names []string
	idx   []int
	start *int
	end   *int
	expr  *jpExpr
	// sub is what a deep scan looks for at every depth.
	sub *jpSeg
	// definite says, for a function, whether the path before it gave one
	// value: the function then works on the array that value is.
	definite bool
}

type jsonPath struct {
	segs     []jpSeg
	definite bool
}

var errJPNoData = errors.New("geen gegevens gevonden voor het JSONPath")

// compileJSONPath parses a Zabbix JSONPath.
func compileJSONPath(p string) (*jsonPath, error) {
	p = strings.TrimSpace(p)
	if !strings.HasPrefix(p, "$") {
		return nil, fmt.Errorf("JSONPath %q moet met $ beginnen", p)
	}
	jp := &jsonPath{definite: true}
	s := p[1:]
	for len(s) > 0 {
		switch {
		case strings.HasPrefix(s, ".."):
			// A detached segment: looked for at every depth.
			s = s[2:]
			var sub jpSeg
			switch {
			case strings.HasPrefix(s, "["):
				end := jpBracketEnd(s)
				if end < 0 {
					return nil, fmt.Errorf("JSONPath %q: ] ontbreekt", p)
				}
				seg, err := jpBracket(s[1:end])
				if err != nil {
					return nil, fmt.Errorf("JSONPath %q: %w", p, err)
				}
				sub, s = seg, s[end+1:]
			case strings.HasPrefix(s, "*"):
				sub, s = jpSeg{kind: "wild"}, s[1:]
			default:
				name, rest := jpName(s)
				if name == "" {
					return nil, fmt.Errorf("JSONPath %q: naam na .. ontbreekt", p)
				}
				sub, s = jpSeg{kind: "name", name: name}, rest
			}
			jp.segs = append(jp.segs, jpSeg{kind: "deep", sub: &sub})
			jp.definite = false
		case s[0] == '.':
			s = s[1:]
			if strings.HasPrefix(s, "[") {
				// $.['a b'] and $.list.[0]: Zabbix allows a dot before a
				// bracket; the bracket is the segment.
				continue
			}
			if strings.HasPrefix(s, "*") {
				jp.segs = append(jp.segs, jpSeg{kind: "wild"})
				jp.definite = false
				s = s[1:]
				continue
			}
			name, rest := jpName(s)
			if name == "" {
				return nil, fmt.Errorf("JSONPath %q: naam ontbreekt", p)
			}
			if strings.HasPrefix(rest, "()") {
				switch name {
				case "min", "max", "avg", "sum", "length", "first":
				default:
					return nil, fmt.Errorf("JSONPath %q: onbekende functie %s()", p, name)
				}
				// The result of a function is one value, so the path is
				// definite again: $[*].values.first().first().
				jp.segs = append(jp.segs, jpSeg{kind: "func", name: name, definite: jp.definite})
				jp.definite = true
				s = rest[2:]
				continue
			}
			jp.segs = append(jp.segs, jpSeg{kind: "name", name: name})
			s = rest
		case s[0] == '[':
			end := jpBracketEnd(s)
			if end < 0 {
				return nil, fmt.Errorf("JSONPath %q: ] ontbreekt", p)
			}
			seg, err := jpBracket(s[1:end])
			if err != nil {
				return nil, fmt.Errorf("JSONPath %q: %w", p, err)
			}
			if seg.kind != "name" && seg.kind != "index" {
				jp.definite = false
			}
			jp.segs = append(jp.segs, seg)
			s = s[end+1:]
		default:
			return nil, fmt.Errorf("JSONPath %q: onverwacht teken %q", p, s[0])
		}
	}
	return jp, nil
}

func jpName(s string) (string, string) {
	i := 0
	for i < len(s) && s[i] != '.' && s[i] != '[' && s[i] != '(' {
		i++
	}
	return s[:i], s[i:]
}

// jpBracketEnd finds the ] that closes s[0]=='[', skipping quotes and
// nested brackets.
func jpBracketEnd(s string) int {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '[':
			depth++
		case c == ']':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func jpBracket(in string) (jpSeg, error) {
	in = strings.TrimSpace(in)
	switch {
	case in == "*":
		return jpSeg{kind: "wild"}, nil
	case strings.HasPrefix(in, "?(") && strings.HasSuffix(in, ")"):
		e, err := parseJPExpr(in[2 : len(in)-1])
		if err != nil {
			return jpSeg{}, err
		}
		return jpSeg{kind: "filter", expr: e}, nil
	case strings.HasPrefix(in, "'") || strings.HasPrefix(in, `"`):
		var names []string
		for _, part := range splitTop(in, ',') {
			n, err := jpUnquote(strings.TrimSpace(part))
			if err != nil {
				return jpSeg{}, err
			}
			names = append(names, n)
		}
		if len(names) == 1 {
			return jpSeg{kind: "name", name: names[0]}, nil
		}
		return jpSeg{kind: "union", names: names}, nil
	case strings.Contains(in, ":"):
		a, b, _ := strings.Cut(in, ":")
		seg := jpSeg{kind: "slice"}
		if a = strings.TrimSpace(a); a != "" {
			n, err := strconv.Atoi(a)
			if err != nil {
				return jpSeg{}, fmt.Errorf("ongeldige slice %q", in)
			}
			seg.start = &n
		}
		if b = strings.TrimSpace(b); b != "" {
			n, err := strconv.Atoi(b)
			if err != nil {
				return jpSeg{}, fmt.Errorf("ongeldige slice %q", in)
			}
			seg.end = &n
		}
		return seg, nil
	}
	var idx []int
	for _, part := range strings.Split(in, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil {
			return jpSeg{}, fmt.Errorf("ongeldige index %q", in)
		}
		idx = append(idx, n)
	}
	if len(idx) == 1 {
		return jpSeg{kind: "index", idx: idx}, nil
	}
	return jpSeg{kind: "union", idx: idx}, nil
}

func jpUnquote(s string) (string, error) {
	if len(s) < 2 || (s[0] != '\'' && s[0] != '"') || s[len(s)-1] != s[0] {
		return "", fmt.Errorf("ongeldige naam %s", s)
	}
	body := s[1 : len(s)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] == '\\' && i+1 < len(body) {
			i++
		}
		b.WriteByte(body[i])
	}
	return b.String(), nil
}

// splitTop splits on sep outside quotes and brackets.
func splitTop(s string, sep byte) []string {
	var out []string
	depth, start := 0, 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '[' || c == '(':
			depth++
		case c == ']' || c == ')':
			depth--
		case c == sep && depth == 0:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

// --- filter expressions ------------------------------------------------------------

type jpExpr struct {
	op          string // and, or, not, cmp, exists
	left, right *jpExpr
	// cmp: a path relative to @ or $, an operator and a literal or path.
	lhs, rhs jpOperand
	cmp      string
	re       *regexp.Regexp
}

type jpOperand struct {
	path    *jsonPath
	fromAt  bool
	literal any
	isLit   bool
}

func parseJPExpr(s string) (*jpExpr, error) {
	s = strings.TrimSpace(s)
	if parts := splitOp(s, "||"); len(parts) > 1 {
		return jpChain("or", parts)
	}
	if parts := splitOp(s, "&&"); len(parts) > 1 {
		return jpChain("and", parts)
	}
	if strings.HasPrefix(s, "!") && !strings.HasPrefix(s, "!=") {
		e, err := parseJPExpr(s[1:])
		if err != nil {
			return nil, err
		}
		return &jpExpr{op: "not", left: e}, nil
	}
	if strings.HasPrefix(s, "(") && jpParenEnd(s) == len(s)-1 {
		return parseJPExpr(s[1 : len(s)-1])
	}
	for _, op := range []string{"==", "!=", "<=", ">=", "=~", "<", ">"} {
		if i := indexTop(s, op); i >= 0 {
			l, err := jpParseOperand(s[:i])
			if err != nil {
				return nil, err
			}
			r, err := jpParseOperand(s[i+len(op):])
			if err != nil {
				return nil, err
			}
			e := &jpExpr{op: "cmp", lhs: l, rhs: r, cmp: op}
			if op == "=~" {
				str, ok := r.literal.(string)
				if !r.isLit || !ok {
					return nil, errors.New("=~ verwacht een reguliere expressie tussen aanhalingstekens")
				}
				re, err := regexp.Compile(str)
				if err != nil {
					return nil, fmt.Errorf("ongeldige reguliere expressie %q", str)
				}
				e.re = re
			}
			return e, nil
		}
	}
	o, err := jpParseOperand(s)
	if err != nil {
		return nil, err
	}
	if o.isLit {
		return nil, fmt.Errorf("ongeldige filter %q", s)
	}
	return &jpExpr{op: "exists", lhs: o}, nil
}

func jpChain(op string, parts []string) (*jpExpr, error) {
	var e *jpExpr
	for _, p := range parts {
		x, err := parseJPExpr(p)
		if err != nil {
			return nil, err
		}
		if e == nil {
			e = x
		} else {
			e = &jpExpr{op: op, left: e, right: x}
		}
	}
	return e, nil
}

func jpParenEnd(s string) int {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// indexTop finds op outside quotes, brackets and parentheses.
func indexTop(s, op string) int {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '[' || c == '(':
			depth++
		case c == ']' || c == ')':
			depth--
		case depth == 0 && strings.HasPrefix(s[i:], op):
			return i
		}
	}
	return -1
}

func splitOp(s, op string) []string {
	var out []string
	for {
		i := indexTop(s, op)
		if i < 0 {
			return append(out, s)
		}
		out = append(out, s[:i])
		s = s[i+len(op):]
	}
}

func jpParseOperand(s string) (jpOperand, error) {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, "@"):
		p, err := compileJSONPath("$" + s[1:])
		return jpOperand{path: p, fromAt: true}, err
	case strings.HasPrefix(s, "$"):
		p, err := compileJSONPath(s)
		return jpOperand{path: p}, err
	case strings.HasPrefix(s, "'") || strings.HasPrefix(s, `"`):
		v, err := jpUnquote(s)
		return jpOperand{literal: v, isLit: true}, err
	case s == "true" || s == "false":
		return jpOperand{literal: s == "true", isLit: true}, nil
	case s == "null":
		return jpOperand{literal: nil, isLit: true}, nil
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return jpOperand{}, fmt.Errorf("ongeldige waarde %q in filter", s)
	}
	return jpOperand{literal: f, isLit: true}, nil
}

// --- evaluation --------------------------------------------------------------------------

// queryJSON evaluates a JSONPath on a JSON text and gives the result as
// Zabbix does: a string without quotes, a number as text, or JSON.
func queryJSON(doc, path string) (string, error) {
	jp, err := compileJSONPath(path)
	if err != nil {
		return "", err
	}
	root, err := decodeJSON(doc)
	if err != nil {
		return "", err
	}
	v, err := jp.eval(root)
	if err != nil {
		return "", err
	}
	return jsonText(v), nil
}

func decodeJSON(doc string) (any, error) {
	d := json.NewDecoder(strings.NewReader(doc))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("geen geldige JSON: %s", err.Error())
	}
	return v, nil
}

func (jp *jsonPath) eval(root any) (any, error) {
	cur := []any{root}
	for _, seg := range jp.segs {
		if seg.kind == "func" {
			v, err := jpFunc(seg.name, cur, seg.definite)
			if err != nil {
				return nil, err
			}
			cur = []any{v}
			continue
		}
		var next []any
		for _, v := range cur {
			next = append(next, seg.apply(v, root)...)
		}
		cur = next
	}
	if jp.definite {
		if len(cur) == 0 {
			return nil, errJPNoData
		}
		return cur[0], nil
	}
	if len(cur) == 0 {
		return nil, errJPNoData
	}
	return cur, nil
}

func (seg jpSeg) apply(v, root any) []any {
	switch seg.kind {
	case "name":
		if m, ok := v.(map[string]any); ok {
			if x, ok := m[seg.name]; ok {
				return []any{x}
			}
		}
	case "index":
		if a, ok := v.([]any); ok {
			if x, ok := jpAt(a, seg.idx[0]); ok {
				return []any{x}
			}
		}
	case "union":
		var out []any
		if m, ok := v.(map[string]any); ok {
			for _, n := range seg.names {
				if x, ok := m[n]; ok {
					out = append(out, x)
				}
			}
		}
		if a, ok := v.([]any); ok {
			for _, i := range seg.idx {
				if x, ok := jpAt(a, i); ok {
					out = append(out, x)
				}
			}
		}
		return out
	case "wild":
		return jpChildren(v)
	case "slice":
		a, ok := v.([]any)
		if !ok {
			return nil
		}
		start, end := 0, len(a)
		if seg.start != nil {
			start = jpNorm(*seg.start, len(a))
		}
		if seg.end != nil {
			end = jpNorm(*seg.end, len(a))
		}
		if start >= end {
			return nil
		}
		return append([]any(nil), a[start:end]...)
	case "deep":
		var out []any
		var walk func(x any)
		walk = func(x any) {
			out = append(out, seg.sub.apply(x, root)...)
			for _, c := range jpChildren(x) {
				walk(c)
			}
		}
		walk(v)
		return out
	case "filter":
		var out []any
		for _, c := range jpChildren(v) {
			if seg.expr.match(c, root) {
				out = append(out, c)
			}
		}
		return out
	}
	return nil
}

// jpChildren gives the values of an object (in key order) or an array.
func jpChildren(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]any, 0, len(keys))
		for _, k := range keys {
			out = append(out, x[k])
		}
		return out
	}
	return nil
}

func jpAt(a []any, i int) (any, bool) {
	if i < 0 {
		i += len(a)
	}
	if i < 0 || i >= len(a) {
		return nil, false
	}
	return a[i], true
}

func jpNorm(i, n int) int {
	if i < 0 {
		i += n
	}
	return max(0, min(i, n))
}

func (e *jpExpr) match(cur, root any) bool {
	switch e.op {
	case "and":
		return e.left.match(cur, root) && e.right.match(cur, root)
	case "or":
		return e.left.match(cur, root) || e.right.match(cur, root)
	case "not":
		return !e.left.match(cur, root)
	case "exists":
		_, ok := e.lhs.value(cur, root)
		return ok
	}
	l, ok := e.lhs.value(cur, root)
	if !ok {
		return false
	}
	if e.cmp == "=~" {
		s, ok := l.(string)
		return ok && e.re.MatchString(s)
	}
	r, ok := e.rhs.value(cur, root)
	if !ok {
		return false
	}
	lf, lnum := jpNumber(l)
	rf, rnum := jpNumber(r)
	if lnum && rnum {
		switch e.cmp {
		case "==":
			return lf == rf
		case "!=":
			return lf != rf
		case "<":
			return lf < rf
		case "<=":
			return lf <= rf
		case ">":
			return lf > rf
		case ">=":
			return lf >= rf
		}
	}
	ls, rs := jsonText(l), jsonText(r)
	switch e.cmp {
	case "==":
		return ls == rs
	case "!=":
		return ls != rs
	case "<":
		return ls < rs
	case "<=":
		return ls <= rs
	case ">":
		return ls > rs
	case ">=":
		return ls >= rs
	}
	return false
}

func (o jpOperand) value(cur, root any) (any, bool) {
	if o.isLit {
		return o.literal, true
	}
	base := root
	if o.fromAt {
		base = cur
	}
	v, err := o.path.eval(base)
	if err != nil {
		return nil, false
	}
	return v, true
}

func jpNumber(v any) (float64, bool) {
	switch x := v.(type) {
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case float64:
		return x, true
	}
	return 0, false
}

func jpFunc(fn string, vals []any, definite bool) (any, error) {
	// On a definite path the function works on the array it points at.
	if definite && len(vals) == 1 {
		if a, ok := vals[0].([]any); ok {
			vals = a
		}
	}
	switch fn {
	case "length":
		return json.Number(strconv.Itoa(len(vals))), nil
	case "first":
		if len(vals) == 0 {
			return nil, errJPNoData
		}
		return vals[0], nil
	}
	if len(vals) == 0 {
		return nil, errJPNoData
	}
	var sum float64
	mn, mx := math.Inf(1), math.Inf(-1)
	for _, v := range vals {
		f, ok := jpNumber(v)
		if !ok {
			if s, isStr := v.(string); isStr {
				var err error
				if f, err = strconv.ParseFloat(s, 64); err != nil {
					return nil, fmt.Errorf("%s(): %q is geen getal", fn, s)
				}
			} else {
				return nil, fmt.Errorf("%s(): waarde is geen getal", fn)
			}
		}
		sum += f
		mn, mx = math.Min(mn, f), math.Max(mx, f)
	}
	var r float64
	switch fn {
	case "sum":
		r = sum
	case "avg":
		r = sum / float64(len(vals))
	case "min":
		r = mn
	case "max":
		r = mx
	}
	return json.Number(formatFloat(r)), nil
}

// jsonText gives a value as Zabbix shows a JSONPath result.
func jsonText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(x)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}

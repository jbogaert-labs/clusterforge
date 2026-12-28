package monitor

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Trigger expressions use the Zabbix 5.4+ syntax, so imported templates
// work unchanged:
//
//	last(/Linux by Zabbix agent/system.cpu.util)>90
//	avg(/host/vfs.fs.size[/,pused],5m)>{$FS.PUSED.MAX.CRIT} and nodata(/host/agent.ping,3m)=0
//
// The host part of an item reference is ignored: a trigger always reads
// the items of the host it is evaluated for (in a template that part is the
// template name). Supported: numbers with the suffixes K M G T and s m h d w,
// strings, {$MACRO} and {$MACRO:"context"}, + - * /, = <> < <= > >=, and,
// or, not, parentheses, and the functions below. A value that is missing
// makes the result unknown; a trigger with an unknown result keeps its
// state, as in Zabbix.

// Expr is a parsed trigger expression.
type Expr struct {
	root node
	// Refs are the item keys the expression reads.
	Refs []string
	// infos are the info() calls: what they name is what the problem
	// shows, instead of the value of the first item.
	infos []*funcNode
}

type node interface {
	eval(*evalCtx) value
}

// value is a number, a string or unknown.
type value struct {
	num     float64
	str     string
	isStr   bool
	unknown bool
	// vec is the result of a *_foreach function: one value per host.
	vec   []value
	isVec bool
}

func num(f float64) value  { return value{num: f} }
func str(s string) value   { return value{str: s, isStr: true} }
func unknownValue() value  { return value{unknown: true} }
func boolVal(b bool) value { return num(b2f(b)) }

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (v value) truth() bool {
	if v.isStr {
		return v.str != ""
	}
	return v.num != 0
}

// asNum gives the number of a value; a string that is a number counts.
func (v value) asNum() (float64, bool) {
	if !v.isStr {
		return v.num, true
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v.str), 64)
	return f, err == nil
}

func (v value) String() string {
	if v.unknown {
		return "?"
	}
	if v.isStr {
		return v.str
	}
	return strconv.FormatFloat(v.num, 'f', -1, 64)
}

// Sample is one value of an item.
type Sample struct {
	At    time.Time
	Value string
}

// silentValue marks an item that gave only errors and never a value; the
// time is that of the first error. Only nodata() looks at it.
const silentValue = "\x00silent"

func (s Sample) silent() bool { return s.Value == silentValue }

// History gives the values of an item of the host being evaluated, newest
// first. ok is false when the item does not exist on the host.
type History func(key string) (samples []Sample, ok bool)

type evalCtx struct {
	now     time.Time
	hist    History
	macros  func(name, context string) (string, bool)
	started time.Time
	// each gives the history of an item on every host of the cluster, for
	// the *_foreach functions of a cluster trigger; nil on a host.
	each Each
	// na says whether an item does not apply to the host; may be nil.
	na func(key string) bool
	// reach says from when the history of an item is complete, when that
	// is before started; may be nil.
	reach Reach
}

// Reach says from when the history of an item is complete when that is
// before the start of the engine: its values were read back from the
// metrics store (history.go). The zero time means the start of the engine.
type Reach func(key string) time.Time

// Each gives the values of an item on every host of a cluster, one list
// per host (newest first). Hosts without the item are left out.
type Each func(key string) [][]Sample

// ParseExpression parses a trigger expression. Macros stay as they are
// until evaluation.
func ParseExpression(s string) (*Expr, error) { return parseExpression(s, false) }

// ParsePrototypeExpression parses the expression of a trigger prototype.
// There an LLD macro may stand where a value goes, as in
// last(/host/key[{#NAME}])>{#THRESHOLD}: discovery fills it in before the
// trigger is made, so here it only has to be in a place where a value fits.
func ParsePrototypeExpression(s string) (*Expr, error) { return parseExpression(s, true) }

func parseExpression(s string, prototype bool) (*Expr, error) {
	p := &parser{src: s, prototype: prototype}
	p.next()
	n, err := p.parseOr()
	if err != nil {
		return nil, err
	}
	if p.tok.kind != tEOF {
		return nil, p.errorf("onverwacht %q", p.tok.text)
	}
	return &Expr{root: n, Refs: p.refs, infos: p.infos}, nil
}

// Eval evaluates the expression at now. The result is true, false or
// unknown (ok false).
func (e *Expr) Eval(now time.Time, started time.Time, hist History, macros func(name, context string) (string, bool)) (result bool, last string, ok bool) {
	return e.EvalEach(now, started, hist, nil, nil, macros)
}

// EvalEach is Eval with the hosts of a cluster for the *_foreach
// functions, as in avg(last_foreach(/*/system.cpu.util))>80. nodata() asks
// na (may be nil) whether an item does not apply to the host.
func (e *Expr) EvalEach(now time.Time, started time.Time, hist History, each Each, na func(key string) bool, macros func(name, context string) (string, bool)) (result bool, last string, ok bool) {
	return e.evalIn(&evalCtx{now: now, hist: hist, macros: macros, started: started, each: each, na: na})
}

// evalIn is EvalEach with everything the engine knows.
func (e *Expr) evalIn(c *evalCtx) (result bool, last string, ok bool) {
	v := e.root.eval(c)
	if v.unknown {
		return false, "", false
	}
	// The last value of the first item, shown with the problem.
	if len(e.Refs) > 0 {
		if s, ok := c.hist(e.Refs[0]); ok && len(s) > 0 && !s[0].silent() {
			last = s[0].Value
		}
	}
	return v.truth(), last, true
}

// Value evaluates the expression as the formula of a calculated item: a
// number or a string, or ok false when a value is missing.
func (e *Expr) Value(now time.Time, started time.Time, hist History, macros func(name, context string) (string, bool)) (string, bool) {
	return e.valueIn(&evalCtx{now: now, hist: hist, macros: macros, started: started})
}

// valueIn is Value with everything the engine knows.
func (e *Expr) valueIn(c *evalCtx) (string, bool) {
	v := e.root.eval(c)
	if v.unknown || v.isVec {
		return "", false
	}
	if v.isStr {
		return v.str, true
	}
	return formatFloat(v.num), true
}

// HasInfo says whether the expression names values with info().
func (e *Expr) HasInfo() bool { return len(e.infos) > 0 }

// InfoText gives what a problem shows when its expression names values
// with info(): info(/host/key) is the last value of an item in the units
// of that item (units gives them), info(value,"s") the value of an
// expression in the units of its second parameter. A value that is not
// known is left out, and so is a timeleft() that is not heading to its
// limit.
func (e *Expr) InfoText(now time.Time, started time.Time, hist History, each Each, macros func(name, context string) (string, bool), units func(key string) string) string {
	return e.infoText(&evalCtx{now: now, hist: hist, macros: macros, started: started, each: each}, units)
}

// infoText is InfoText with everything the engine knows.
func (e *Expr) infoText(c *evalCtx, units func(key string) string) string {
	var out []string
	for _, n := range e.infos {
		text := ""
		if n.ref != "" {
			if s, ok := c.hist(n.ref); ok && len(s) > 0 && !s[0].silent() {
				u := ""
				if units != nil {
					u = units(n.ref)
				}
				text = displayValue(s[0].Value, u)
			}
		} else {
			v := n.args[0].eval(c)
			if v.unknown || v.isVec {
				continue
			}
			if f, ok := n.args[0].(*funcNode); ok && f.name == "timeleft" && !v.isStr && v.num < 0 {
				continue
			}
			u := ""
			if len(n.args) > 1 {
				if x := n.args[1].eval(c); !x.unknown {
					u = x.String()
				}
			}
			text = displayValue(v.String(), u)
		}
		if text != "" {
			out = append(out, text)
		}
	}
	return strings.Join(out, "; ")
}

// --- lexer -------------------------------------------------------------------

type tokKind int

const (
	tEOF tokKind = iota
	tNum
	tStr
	tMacro
	tIdent
	tOp
	tLParen
	tRParen
	tComma
	tRef
)

type token struct {
	kind tokKind
	text string
	num  float64
}

type parser struct {
	src  string
	pos  int
	tok  token
	err  error
	refs []string
	// infos are the info() calls.
	infos []*funcNode
	// inArgs is true while reading the arguments of a function: a / then
	// starts an item reference.
	inArgs int
	// prototype allows an LLD macro where a value goes.
	prototype bool
}

func (p *parser) errorf(format string, a ...any) error {
	return invalid("trigger-expressie: "+format, a...)
}

var suffixes = map[byte]float64{
	'K': 1024, 'M': 1024 * 1024, 'G': 1 << 30, 'T': 1 << 40,
	's': 1, 'm': 60, 'h': 3600, 'd': 86400, 'w': 7 * 86400,
}

func (p *parser) next() {
	for p.pos < len(p.src) && strings.ContainsRune(" \t\r\n", rune(p.src[p.pos])) {
		p.pos++
	}
	if p.pos >= len(p.src) {
		p.tok = token{kind: tEOF}
		return
	}
	c := p.src[p.pos]
	start := p.pos
	switch {
	case c == '(':
		p.pos++
		p.tok = token{kind: tLParen, text: "("}
	case c == ')':
		p.pos++
		p.tok = token{kind: tRParen, text: ")"}
	case c == ',':
		p.pos++
		p.tok = token{kind: tComma, text: ","}
	case c == '/' && p.inArgs > 0 && p.prevAllowsRef():
		p.tok = token{kind: tRef, text: p.readRef()}
	case strings.ContainsRune("+-*/=", rune(c)):
		p.pos++
		p.tok = token{kind: tOp, text: string(c)}
	case c == '<':
		p.pos++
		if p.pos < len(p.src) && (p.src[p.pos] == '=' || p.src[p.pos] == '>') {
			p.pos++
		}
		p.tok = token{kind: tOp, text: p.src[start:p.pos]}
	case c == '>':
		p.pos++
		if p.pos < len(p.src) && p.src[p.pos] == '=' {
			p.pos++
		}
		p.tok = token{kind: tOp, text: p.src[start:p.pos]}
	case c == '"':
		p.pos++
		var b strings.Builder
		for p.pos < len(p.src) && p.src[p.pos] != '"' {
			if p.src[p.pos] == '\\' && p.pos+1 < len(p.src) {
				p.pos++
			}
			b.WriteByte(p.src[p.pos])
			p.pos++
		}
		if p.pos >= len(p.src) {
			p.err = p.errorf("aanhalingsteken niet gesloten")
			p.tok = token{kind: tEOF}
			return
		}
		p.pos++
		p.tok = token{kind: tStr, text: b.String()}
	case c == '{':
		end := macroEnd(p.src[p.pos:])
		if end < 0 {
			p.err = p.errorf("macro niet gesloten")
			p.tok = token{kind: tEOF}
			return
		}
		p.pos += end + 1
		p.tok = token{kind: tMacro, text: p.src[start:p.pos]}
	case c == '#':
		// #N in a function: the N-th value. Read as a string "#N".
		p.pos++
		for p.pos < len(p.src) && p.src[p.pos] >= '0' && p.src[p.pos] <= '9' {
			p.pos++
		}
		p.tok = token{kind: tStr, text: p.src[start:p.pos]}
	case c >= '0' && c <= '9' || c == '.':
		for p.pos < len(p.src) && (p.src[p.pos] >= '0' && p.src[p.pos] <= '9' || p.src[p.pos] == '.') {
			p.pos++
		}
		f, err := strconv.ParseFloat(p.src[start:p.pos], 64)
		if err != nil {
			p.err = p.errorf("ongeldig getal %q", p.src[start:p.pos])
		}
		text := p.src[start:p.pos]
		if p.pos < len(p.src) {
			if m, ok := suffixes[p.src[p.pos]]; ok && !(p.pos+1 < len(p.src) && isIdent(p.src[p.pos+1])) {
				f *= m
				text += string(p.src[p.pos])
				p.pos++
			}
		}
		p.tok = token{kind: tNum, num: f, text: text}
	case isIdent(c):
		for p.pos < len(p.src) && (isIdent(p.src[p.pos]) || p.src[p.pos] >= '0' && p.src[p.pos] <= '9') {
			p.pos++
		}
		p.tok = token{kind: tIdent, text: p.src[start:p.pos]}
	default:
		p.err = p.errorf("onverwacht teken %q", string(c))
		p.tok = token{kind: tEOF}
	}
}

func (p *parser) prevAllowsRef() bool {
	// A reference starts right after ( or , of a function call.
	i := p.pos - 1
	for i >= 0 && p.src[i] == ' ' {
		i--
	}
	return i >= 0 && (p.src[i] == '(' || p.src[i] == ',')
}

func isIdent(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_' }

// readRef reads /host/key, where the key can hold brackets, quotes and
// commas inside its brackets.
func (p *parser) readRef() string {
	p.pos++ // first /
	slash := strings.IndexByte(p.src[p.pos:], '/')
	if slash < 0 {
		p.err = p.errorf("itemverwijzing zonder sleutel")
		return ""
	}
	p.pos += slash + 1
	start := p.pos
	depth, quoted := 0, false
	for p.pos < len(p.src) {
		c := p.src[p.pos]
		if quoted {
			if c == '\\' {
				p.pos++
			} else if c == '"' {
				quoted = false
			}
			p.pos++
			continue
		}
		if c == '"' && depth > 0 {
			quoted = true
		} else if c == '[' {
			depth++
		} else if c == ']' {
			depth--
		} else if depth == 0 && (c == ',' || c == ')' || c == ' ') {
			break
		}
		p.pos++
	}
	key := p.src[start:p.pos]
	if key == "" {
		p.err = p.errorf("itemverwijzing zonder sleutel")
	}
	return key
}

// --- parser ------------------------------------------------------------------

type binNode struct {
	op   string
	l, r node
}

type notNode struct{ n node }
type negNode struct{ n node }
type constNode struct{ v value }
type macroNode struct{ name, context string }
type funcNode struct {
	name string
	ref  string
	args []node
}

func (p *parser) word(w string) bool {
	return p.tok.kind == tIdent && strings.EqualFold(p.tok.text, w)
}

func (p *parser) parseOr() (node, error) {
	l, err := p.parseAnd()
	for err == nil && p.word("or") {
		p.next()
		var r node
		r, err = p.parseAnd()
		l = &binNode{op: "or", l: l, r: r}
	}
	return l, p.firstErr(err)
}

func (p *parser) parseAnd() (node, error) {
	l, err := p.parseCmp()
	for err == nil && p.word("and") {
		p.next()
		var r node
		r, err = p.parseCmp()
		l = &binNode{op: "and", l: l, r: r}
	}
	return l, p.firstErr(err)
}

// The precedence follows Zabbix, from high to low: unary minus, not,
// * and /, + and -, < <= > >=, = and <>, and, or.

func (p *parser) parseNot() (node, error) {
	if p.word("not") {
		p.next()
		n, err := p.parseNot()
		return &notNode{n}, err
	}
	return p.parseUnary()
}

// parseCmp reads = and <>, which bind less than the other comparisons.
func (p *parser) parseCmp() (node, error) {
	l, err := p.parseRel()
	for err == nil && p.tok.kind == tOp && eqOps[p.tok.text] {
		op := p.tok.text
		p.next()
		var r node
		r, err = p.parseRel()
		l = &binNode{op: op, l: l, r: r}
	}
	return l, p.firstErr(err)
}

func (p *parser) parseRel() (node, error) {
	l, err := p.parseAdd()
	for err == nil && p.tok.kind == tOp && relOps[p.tok.text] {
		op := p.tok.text
		p.next()
		var r node
		r, err = p.parseAdd()
		l = &binNode{op: op, l: l, r: r}
	}
	return l, p.firstErr(err)
}

var (
	eqOps  = map[string]bool{"=": true, "<>": true}
	relOps = map[string]bool{"<": true, "<=": true, ">": true, ">=": true}
)

func (p *parser) parseAdd() (node, error) {
	l, err := p.parseMul()
	for err == nil && p.tok.kind == tOp && (p.tok.text == "+" || p.tok.text == "-") {
		op := p.tok.text
		p.next()
		var r node
		r, err = p.parseMul()
		l = &binNode{op: op, l: l, r: r}
	}
	return l, p.firstErr(err)
}

func (p *parser) parseMul() (node, error) {
	l, err := p.parseNot()
	for err == nil && p.tok.kind == tOp && (p.tok.text == "*" || p.tok.text == "/") {
		op := p.tok.text
		p.next()
		var r node
		r, err = p.parseNot()
		l = &binNode{op: op, l: l, r: r}
	}
	return l, p.firstErr(err)
}

func (p *parser) parseUnary() (node, error) {
	if p.tok.kind == tOp && p.tok.text == "-" {
		p.next()
		n, err := p.parseUnary()
		return &negNode{n}, err
	}
	return p.parsePrimary()
}

func (p *parser) firstErr(err error) error {
	if p.err != nil {
		return p.err
	}
	return err
}

// macroEnd returns the index of the brace that closes the macro at the start
// of s, or -1. A quoted context may hold braces and escaped quotes, as in
// {$IF.UTIL.MAX:"{#IFNAME}"} in a trigger prototype.
func macroEnd(s string) int {
	colon := strings.IndexByte(s, ':')
	brace := strings.IndexByte(s, '}')
	if colon < 0 || brace < colon || colon+1 >= len(s) || s[colon+1] != '"' {
		return brace
	}
	for i := colon + 2; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			if i+1 < len(s) && s[i+1] == '}' {
				return i + 1
			}
			return -1
		}
	}
	return -1
}

var macroRe = regexp.MustCompile(`^\{\$([A-Z0-9_.]+)(?::"?(.*?)"?)?\}$`)

func (p *parser) parsePrimary() (node, error) {
	if p.err != nil {
		return nil, p.err
	}
	t := p.tok
	switch t.kind {
	case tNum:
		p.next()
		return &constNode{num(t.num)}, p.firstErr(nil)
	case tStr:
		p.next()
		return &constNode{str(t.text)}, p.firstErr(nil)
	case tMacro:
		p.next()
		m := macroRe.FindStringSubmatch(t.text)
		if m == nil {
			if p.prototype && lldMacro.FindString(t.text) == t.text {
				return &constNode{unknownValue()}, p.firstErr(nil)
			}
			return nil, p.errorf("onbekende macro %s", t.text)
		}
		return &macroNode{name: "{$" + m[1] + "}", context: m[2]}, p.firstErr(nil)
	case tLParen:
		p.next()
		n, err := p.parseOr()
		if err != nil {
			return nil, err
		}
		if p.tok.kind != tRParen {
			return nil, p.errorf(") ontbreekt")
		}
		p.next()
		return n, p.firstErr(nil)
	case tIdent:
		name := strings.ToLower(t.text)
		spec, ok := functions[name]
		if !ok {
			return nil, p.errorf("onbekende functie %s", t.text)
		}
		p.next()
		if p.tok.kind != tLParen {
			return nil, p.errorf("( ontbreekt na %s", name)
		}
		p.inArgs++
		p.next()
		f := &funcNode{name: name}
		first := true
		for p.tok.kind != tRParen {
			if p.err != nil {
				return nil, p.err
			}
			if !first {
				if p.tok.kind != tComma {
					return nil, p.errorf(", of ) verwacht in %s", name)
				}
				p.next()
			}
			if first && p.tok.kind == tRef {
				f.ref = p.tok.text
				p.refs = append(p.refs, f.ref)
				p.next()
				first = false
				continue
			}
			first = false
			if p.tok.kind == tComma || p.tok.kind == tRParen {
				// An empty parameter.
				f.args = append(f.args, &constNode{str("")})
				continue
			}
			p.inArgs--
			n, err := p.parseOr()
			p.inArgs++
			if err != nil {
				return nil, err
			}
			f.args = append(f.args, n)
		}
		p.inArgs--
		p.next()
		if spec.item && !spec.either && f.ref == "" {
			return nil, p.errorf("%s heeft een item nodig: %s(/host/sleutel)", name, name)
		}
		if !spec.item && f.ref != "" {
			return nil, p.errorf("%s leest geen item", name)
		}
		if name == "info" {
			if f.ref == "" && len(f.args) == 0 {
				return nil, p.errorf("info heeft een item of een waarde nodig: info(/host/sleutel) of info(waarde,\"s\")")
			}
			p.infos = append(p.infos, f)
		}
		return f, p.firstErr(nil)
	}
	if t.kind == tEOF {
		return nil, p.errorf("expressie onvolledig")
	}
	return nil, p.errorf("onverwacht %q", t.text)
}

// --- evaluation ----------------------------------------------------------------

func (n *constNode) eval(*evalCtx) value { return n.v }

func (n *macroNode) eval(c *evalCtx) value {
	if c.macros == nil {
		return unknownValue()
	}
	v, ok := c.macros(n.name, n.context)
	if !ok {
		return unknownValue()
	}
	if f, ok := parseNumber(v); ok {
		return num(f)
	}
	return str(v)
}

// parseNumber reads a number with an optional suffix (90, 5m, 10G).
func parseNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	mul := 1.0
	if m, ok := suffixes[s[len(s)-1]]; ok && len(s) > 1 {
		mul, s = m, s[:len(s)-1]
	}
	f, err := strconv.ParseFloat(s, 64)
	return f * mul, err == nil
}

func (n *notNode) eval(c *evalCtx) value {
	v := n.n.eval(c)
	if v.unknown {
		return v
	}
	return boolVal(!v.truth())
}

func (n *negNode) eval(c *evalCtx) value {
	v := n.n.eval(c)
	f, ok := v.asNum()
	if v.unknown || !ok {
		return unknownValue()
	}
	return num(-f)
}

func (n *binNode) eval(c *evalCtx) value {
	l := n.l.eval(c)
	switch n.op {
	case "and":
		if !l.unknown && !l.truth() {
			return num(0)
		}
		r := n.r.eval(c)
		if !r.unknown && !r.truth() {
			return num(0)
		}
		if l.unknown || r.unknown {
			return unknownValue()
		}
		return num(1)
	case "or":
		if !l.unknown && l.truth() {
			return num(1)
		}
		r := n.r.eval(c)
		if !r.unknown && r.truth() {
			return num(1)
		}
		if l.unknown || r.unknown {
			return unknownValue()
		}
		return num(0)
	}
	r := n.r.eval(c)
	if l.unknown || r.unknown {
		return unknownValue()
	}
	lf, lok := l.asNum()
	rf, rok := r.asNum()
	if n.op == "=" || n.op == "<>" {
		eq := false
		if lok && rok {
			eq = math.Abs(lf-rf) <= 1e-9*math.Max(1, math.Max(math.Abs(lf), math.Abs(rf)))
		} else {
			eq = l.String() == r.String()
		}
		return boolVal(eq == (n.op == "="))
	}
	if !lok || !rok {
		return unknownValue()
	}
	switch n.op {
	case "+":
		return num(lf + rf)
	case "-":
		return num(lf - rf)
	case "*":
		return num(lf * rf)
	case "/":
		if rf == 0 {
			return unknownValue()
		}
		return num(lf / rf)
	case "<":
		return boolVal(lf < rf)
	case "<=":
		return boolVal(lf <= rf)
	case ">":
		return boolVal(lf > rf)
	case ">=":
		return boolVal(lf >= rf)
	}
	return unknownValue()
}

type funcSpec struct {
	item bool
	// either: the function takes an item reference or, as in
	// length(last(/host/key)), a nested expression.
	either bool
}

var functions = map[string]funcSpec{
	"last": {item: true}, "prev": {item: true}, "min": {item: true, either: true}, "max": {item: true, either: true},
	"avg": {item: true, either: true}, "sum": {item: true, either: true}, "count": {item: true, either: true}, "nodata": {item: true},
	"last_foreach": {item: true}, "avg_foreach": {item: true}, "min_foreach": {item: true}, "max_foreach": {item: true},
	"sum_foreach": {item: true}, "count_foreach": {item: true},
	"change": {item: true}, "find": {item: true}, "fuzzytime": {item: true}, "length": {item: true, either: true},
	"forecast": {item: true}, "timeleft": {item: true}, "anomaly": {item: true},
	"info": {item: true, either: true}, "hasdata": {item: true},
	"abs": {}, "between": {}, "in": {},
}

// window reads a period argument: "5m" (seconds back) or "#3" (values).
func window(c *evalCtx, args []node, i int) (d time.Duration, n int, ok bool) {
	if i >= len(args) {
		return 0, 0, false
	}
	v := args[i].eval(c)
	if v.unknown {
		return 0, 0, false
	}
	s := v.String()
	if v.isStr && strings.HasPrefix(s, "#") {
		n, err := strconv.Atoi(s[1:])
		return 0, n, err == nil && n > 0
	}
	f, ok := v.asNum()
	if v.isStr {
		f, ok = parseNumber(s)
	}
	if !ok || f <= 0 {
		return 0, 0, false
	}
	return time.Duration(f * float64(time.Second)), 0, true
}

// fullWindow says whether the history of an item covers a time window d.
// The history is kept in memory, so right after a start a window holds
// only the few values since then: an average over them, or a count, says
// nothing about the window yet. It covers the window once the engine has
// run for that long, or at once when the values of the item were read
// back that far (reach). A window of #n values (d 0) is always full.
func fullWindow(c *evalCtx, key string, d time.Duration) bool {
	if d == 0 || c.started.IsZero() {
		return true
	}
	from := c.started
	if c.reach != nil {
		if t := c.reach(key); !t.IsZero() && t.Before(from) {
			from = t
		}
	}
	return c.now.Sub(from) >= d
}

// selectSamples gives the samples within the window (newest first).
func selectSamples(c *evalCtx, s []Sample, d time.Duration, n int) []Sample {
	if n > 0 {
		if len(s) < n {
			return s
		}
		return s[:n]
	}
	from := c.now.Add(-d)
	i := 0
	for i < len(s) && !s[i].At.Before(from) {
		i++
	}
	return s[:i]
}

func (n *funcNode) eval(c *evalCtx) value {
	arg := func(i int) value {
		if i < len(n.args) {
			return n.args[i].eval(c)
		}
		return str("")
	}
	switch n.name {
	case "abs":
		f, ok := arg(0).asNum()
		if !ok {
			return unknownValue()
		}
		return num(math.Abs(f))
	case "between":
		x, ok1 := arg(0).asNum()
		lo, ok2 := arg(1).asNum()
		hi, ok3 := arg(2).asNum()
		if !ok1 || !ok2 || !ok3 {
			return unknownValue()
		}
		return boolVal(x >= lo && x <= hi)
	case "length":
		if n.ref == "" {
			v := arg(0)
			if v.unknown {
				return unknownValue()
			}
			return num(float64(len([]rune(v.String()))))
		}
	case "avg", "min", "max", "sum", "count":
		if n.ref == "" {
			return aggregate(n.name, arg(0), arg(1).String(), arg(2).String())
		}
	case "in":
		x := arg(0)
		for i := 1; i < len(n.args); i++ {
			if (&binNode{op: "=", l: &constNode{x}, r: n.args[i]}).eval(c).truth() {
				return num(1)
			}
		}
		return num(0)
	}
	if base, ok := strings.CutSuffix(n.name, "_foreach"); ok {
		return foreach(c, n, base)
	}
	if n.name == "nodata" && c.na != nil && c.na(n.ref) {
		// No data is expected here, so it says nothing.
		return unknownValue()
	}
	if n.name == "info" {
		// Names a value the problem shows (InfoText). It never decides
		// anything: true also without a value.
		return num(1)
	}
	if n.name == "hasdata" {
		// 1 when the item gave a value within the period, 0 when it did
		// not or when the host has no such item. Never unknown, so a rule
		// can stand in for another one whose source fell silent.
		d, _, ok := window(c, n.args, 0)
		if !ok || d <= 0 {
			return unknownValue()
		}
		hist, ok := c.hist(n.ref)
		return boolVal(ok && len(hist) > 0 && !hist[0].silent() && !hist[0].At.Before(c.now.Add(-d)))
	}
	hist, ok := c.hist(n.ref)
	if !ok {
		return unknownValue()
	}
	if len(hist) == 1 && hist[0].silent() {
		// Never a value, only errors: a device that never answered, or
		// went down around a restart of the server. After the period that
		// is no data; before it, nothing is known.
		if d, _, ok := window(c, n.args, 0); n.name != "nodata" || !ok || hist[0].At.After(c.now.Add(-d)) {
			return unknownValue()
		}
	}
	sampleValue := func(s Sample) value {
		if f, err := strconv.ParseFloat(s.Value, 64); err == nil {
			return num(f)
		}
		return str(s.Value)
	}
	switch n.name {
	case "last", "prev":
		idx := 0
		if n.name == "prev" {
			idx = 1
		} else if _, k, ok := window(c, n.args, 0); ok && k > 0 {
			idx = k - 1
		}
		if idx >= len(hist) {
			return unknownValue()
		}
		return sampleValue(hist[idx])
	case "change":
		if len(hist) < 2 {
			return unknownValue()
		}
		a, ok1 := sampleValue(hist[0]).asNum()
		b, ok2 := sampleValue(hist[1]).asNum()
		if !ok1 || !ok2 {
			return boolVal(hist[0].Value != hist[1].Value)
		}
		return num(a - b)
	case "length":
		if len(hist) == 0 {
			return unknownValue()
		}
		return num(float64(len([]rune(hist[0].Value))))
	case "nodata":
		d, _, ok := window(c, n.args, 0)
		if !ok {
			return unknownValue()
		}
		if len(hist) > 0 && !hist[0].At.Before(c.now.Add(-d)) {
			return num(0)
		}
		// Right after a start the server cannot know yet.
		if c.now.Sub(c.started) < d {
			return unknownValue()
		}
		return num(1)
	case "fuzzytime":
		// 1 when the last value, a Unix time such as system.localtime,
		// is within the given number of seconds of the server clock.
		d, _, ok := window(c, n.args, 0)
		if !ok || len(hist) == 0 {
			return unknownValue()
		}
		f, ok := sampleValue(hist[0]).asNum()
		if !ok {
			return unknownValue()
		}
		diff := math.Abs(f - float64(c.now.UnixNano())/1e9)
		return boolVal(diff <= d.Seconds())
	case "find":
		// 1 when a value within the period matches, as in
		// find(/host/key,10m,"like","error"); without a period only the
		// last value counts.
		op, pattern := arg(1).String(), arg(2).String()
		d, k, ok := window(c, n.args, 0)
		if !ok {
			if len(n.args) > 0 && !emptyArg(c, n.args[0]) {
				return unknownValue()
			}
			k = 1
		}
		for _, s := range selectSamples(c, hist, d, k) {
			if matchValue(s.Value, op, pattern) {
				return num(1)
			}
		}
		// No match in the part of the period that is known says nothing
		// about the rest of it.
		if len(hist) == 0 || !fullWindow(c, n.ref, d) {
			return unknownValue()
		}
		return num(0)
	case "forecast", "timeleft", "anomaly":
		return analyseHistory(c, n, hist)
	case "count":
		d, k, ok := window(c, n.args, 0)
		if !ok || !fullWindow(c, n.ref, d) {
			return unknownValue()
		}
		sel := selectSamples(c, hist, d, k)
		op, pattern := arg(1).String(), arg(2).String()
		cnt := 0
		for _, s := range sel {
			// Without an operator and a pattern every value counts.
			if op == "" && len(n.args) < 3 || matchValue(s.Value, op, pattern) {
				cnt++
			}
		}
		return num(float64(cnt))
	}
	d, k, ok := window(c, n.args, 0)
	if !ok || !fullWindow(c, n.ref, d) {
		return unknownValue()
	}
	sel := selectSamples(c, hist, d, k)
	if len(sel) == 0 {
		return unknownValue()
	}
	var acc float64
	for i, s := range sel {
		f, ok := sampleValue(s).asNum()
		if !ok {
			return unknownValue()
		}
		switch {
		case i == 0:
			acc = f
		case n.name == "min":
			acc = math.Min(acc, f)
		case n.name == "max":
			acc = math.Max(acc, f)
		default:
			acc += f
		}
	}
	if n.name == "avg" {
		acc /= float64(len(sel))
	}
	return num(acc)
}

// foreach evaluates the item function base on every host of the cluster
// and gives the results as a vector. On a host it is the host alone.
func foreach(c *evalCtx, n *funcNode, base string) value {
	var series [][]Sample
	if c.each != nil {
		series = c.each(n.ref)
	} else if h, ok := c.hist(n.ref); ok {
		series = [][]Sample{h}
	}
	args := n.args
	if base == "last" {
		args = nil // the period of last_foreach only limits what counts as recent
	} else if d, _, ok := window(c, args, 0); ok && !fullWindow(c, n.ref, d) {
		// Right after a start no host has a full period of history, so
		// every host would drop out below and leave an empty vector. An
		// empty vector reads as a cluster where nothing is the matter: a
		// count over it is 0, and an open problem that asks for a number
		// of hosts would close and come back minutes later. Nothing is
		// known yet, and that is what the vector says.
		return unknownValue()
	}
	out := value{isVec: true, vec: []value{}}
	for _, h := range series {
		sub := *c
		sub.hist = func(string) ([]Sample, bool) { return h, true }
		v := (&funcNode{name: base, ref: n.ref, args: args}).eval(&sub)
		if !v.unknown {
			out.vec = append(out.vec, v)
		}
	}
	return out
}

// aggregate folds the vector of a *_foreach function: avg, min, max, sum,
// or count (optionally of the values that match op and pattern).
func aggregate(name string, v value, op, pattern string) value {
	if !v.isVec {
		return unknownValue()
	}
	if name == "count" {
		n := 0
		for _, x := range v.vec {
			if op == "" || match(x.String(), op, pattern) {
				n++
			}
		}
		return num(float64(n))
	}
	if len(v.vec) == 0 {
		return unknownValue()
	}
	var acc float64
	for i, x := range v.vec {
		f, ok := x.asNum()
		if !ok {
			return unknownValue()
		}
		switch {
		case i == 0:
			acc = f
		case name == "min":
			acc = math.Min(acc, f)
		case name == "max":
			acc = math.Max(acc, f)
		default:
			acc += f
		}
	}
	if name == "avg" {
		acc /= float64(len(v.vec))
	}
	return num(acc)
}

// matchValue is match with the operator Zabbix takes when none is given:
// eq for a number, like for a text.
func matchValue(v, op, pattern string) bool {
	if op == "" {
		_, err1 := strconv.ParseFloat(strings.TrimSpace(v), 64)
		_, err2 := strconv.ParseFloat(strings.TrimSpace(pattern), 64)
		if err1 != nil || err2 != nil {
			op = "like"
		}
	}
	return match(v, op, pattern)
}

// emptyArg says whether a parameter was left empty, as the period in
// find(/host/key,,"like","error").
func emptyArg(c *evalCtx, n node) bool {
	v := n.eval(c)
	return !v.unknown && v.isStr && strings.TrimSpace(v.str) == ""
}

// match compares a value as count() and find() do: eq, ne, gt, ge, lt, le
// (numbers), in (a list of numbers and ranges such as "200-399,403"), like
// (substring), regexp and iregexp. An empty operator is eq.
func match(v, op, pattern string) bool {
	switch op {
	case "", "eq", "ne", "gt", "ge", "lt", "le":
		a, err1 := strconv.ParseFloat(strings.TrimSpace(v), 64)
		b, err2 := strconv.ParseFloat(strings.TrimSpace(pattern), 64)
		if err1 != nil || err2 != nil {
			eq := v == pattern
			if op == "ne" {
				return !eq
			}
			return (op == "" || op == "eq") && eq
		}
		switch op {
		case "", "eq":
			return a == b
		case "ne":
			return a != b
		case "gt":
			return a > b
		case "ge":
			return a >= b
		case "lt":
			return a < b
		default:
			return a <= b
		}
	case "in":
		return inList(v, pattern)
	case "like":
		return strings.Contains(v, pattern)
	case "regexp", "iregexp":
		if op == "iregexp" {
			pattern = "(?i)" + pattern
		}
		re, err := regexp.Compile(pattern)
		return err == nil && re.MatchString(v)
	}
	return false
}

// ValidateExpression parses s and returns a readable error.
func ValidateExpression(s string) error {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	_, err := ParseExpression(s)
	return err
}

// validatePrototypeExpression is ValidateExpression for a trigger
// prototype (ParsePrototypeExpression).
func validatePrototypeExpression(s string) error {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	_, err := ParsePrototypeExpression(s)
	return err
}

// inList tells whether v, a number, is in a list such as "200-399,403".
func inList(v, list string) bool {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
	return err == nil && inRanges(list, f)
}

// ValidRanges checks a list of numbers and ranges, such as "200-399,403".
func ValidRanges(list string) bool {
	if strings.TrimSpace(list) == "" {
		return false
	}
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if _, ok := parseNumber(part); ok {
			continue
		}
		valid := false
		for i := 1; i < len(part) && !valid; i++ {
			if part[i] == '-' {
				lo, ok1 := parseNumber(part[:i])
				hi, ok2 := parseNumber(part[i+1:])
				valid = ok1 && ok2 && hi >= lo
			}
		}
		if !valid {
			return false
		}
	}
	return true
}

// analyseHistory evaluates the analysis functions on the values of the
// last day the engine keeps:
//
//	forecast(/host/key,period,time)     value expected time seconds from now
//	timeleft(/host/key,period,limit)    seconds until the value reaches limit
//	                                    (-1: not heading there); with the
//	                                    fit "steady" as a fourth parameter
//	                                    only for a value that moved towards
//	                                    the limit during the whole period
//	anomaly(/host/key,period)           how many robust standard deviations
//	                                    the last value is from the period
//
// forecast and timeleft fit a straight line through the period; anomaly
// compares the last value with the median of the others.
func analyseHistory(c *evalCtx, n *funcNode, hist []Sample) value {
	d, k, ok := window(c, n.args, 0)
	if !ok {
		return unknownValue()
	}
	sel := selectSamples(c, hist, d, k)
	vs := make([]float64, 0, len(sel))
	ts := make([]float64, 0, len(sel))
	for _, s := range sel {
		f, err := strconv.ParseFloat(s.Value, 64)
		if err != nil {
			return unknownValue()
		}
		vs = append(vs, f)
		ts = append(ts, float64(s.At.UnixNano())/1e9)
	}
	now := float64(c.now.UnixNano()) / 1e9
	switch n.name {
	case "anomaly":
		if len(vs) < 5 {
			return unknownValue()
		}
		rest := vs[1:]
		m := median(rest)
		return num(round2((vs[0] - m) / minScale(robustScale(rest), m)))
	case "forecast", "timeleft":
		if len(n.args) < 2 {
			return unknownValue()
		}
		xv := n.args[1].eval(c)
		x, ok := xv.asNum()
		if xv.isStr {
			x, ok = parseNumber(xv.String())
		}
		if !ok {
			return unknownValue()
		}
		a, b, _, ok := linearFit(ts, vs)
		if !ok {
			return unknownValue()
		}
		if n.name == "forecast" {
			return num(a + b*(now+x))
		}
		// The fit "steady" only counts a value that moved towards the
		// limit during the whole window; a short burst is not a pace.
		if len(n.args) > 2 {
			if fit := n.args[2].eval(c); !fit.unknown && fit.String() == "steady" {
				if d == 0 || !fullWindow(c, n.ref, d) {
					return unknownValue()
				}
				if !steady(ts, vs, now-d.Seconds(), now, x) {
					return num(-1)
				}
			}
		}
		return num(math.Round(timeLeft(a, b, now, x)))
	}
	return unknownValue()
}

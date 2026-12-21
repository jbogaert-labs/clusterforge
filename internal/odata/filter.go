package odata

import (
	"cmp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Expr is a parsed $filter expression.
type Expr interface {
	eval(r Row) any
	// propLiteral reports "property op literal" (either side), with the
	// operator turned round when the literal is on the left.
	propLiteral() (prop int, op string, v any, ok bool)
}

type prop struct {
	ix   int
	kind Kind
}

type literal struct{ v any }

type binary struct {
	op   string
	l, r Expr
}

type not struct{ e Expr }

type call struct {
	name string
	args []Expr
}

func (p *prop) eval(r Row) any {
	if p.ix < len(r) {
		return r[p.ix]
	}
	return nil
}
func (l *literal) eval(Row) any { return l.v }
func (n *not) eval(r Row) any {
	b, ok := n.e.eval(r).(bool)
	if !ok {
		return nil
	}
	return !b
}

func (*prop) propLiteral() (int, string, any, bool)    { return 0, "", nil, false }
func (*literal) propLiteral() (int, string, any, bool) { return 0, "", nil, false }
func (*not) propLiteral() (int, string, any, bool)     { return 0, "", nil, false }
func (*call) propLiteral() (int, string, any, bool)    { return 0, "", nil, false }

var flipped = map[string]string{"eq": "eq", "ne": "ne", "gt": "lt", "ge": "le", "lt": "gt", "le": "ge"}

func (b *binary) propLiteral() (int, string, any, bool) {
	if p, ok := b.l.(*prop); ok {
		if l, ok := b.r.(*literal); ok {
			if _, cmpOp := flipped[b.op]; cmpOp {
				return p.ix, b.op, l.v, true
			}
		}
	}
	if p, ok := b.r.(*prop); ok {
		if l, ok := b.l.(*literal); ok {
			if op, cmpOp := flipped[b.op]; cmpOp {
				return p.ix, op, l.v, true
			}
		}
	}
	return 0, "", nil, false
}

func (b *binary) eval(r Row) any {
	switch b.op {
	case "and":
		l, _ := b.l.eval(r).(bool)
		if !l {
			return false
		}
		rv, _ := b.r.eval(r).(bool)
		return rv
	case "or":
		l, _ := b.l.eval(r).(bool)
		if l {
			return true
		}
		rv, _ := b.r.eval(r).(bool)
		return rv
	}
	l, rv := b.l.eval(r), b.r.eval(r)
	if l == nil || rv == nil {
		switch b.op {
		case "eq":
			return l == nil && rv == nil
		case "ne":
			return (l == nil) != (rv == nil)
		}
		return false
	}
	c, ok := compareValues(l, rv)
	if !ok {
		return b.op == "ne"
	}
	switch b.op {
	case "eq":
		return c == 0
	case "ne":
		return c != 0
	case "gt":
		return c > 0
	case "ge":
		return c >= 0
	case "lt":
		return c < 0
	case "le":
		return c <= 0
	}
	return nil
}

func (c *call) eval(r Row) any {
	args := make([]any, len(c.args))
	for i, a := range c.args {
		args[i] = a.eval(r)
	}
	str := func(i int) (string, bool) {
		s, ok := args[i].(string)
		return s, ok
	}
	switch c.name {
	case "contains", "startswith", "endswith":
		a, ok1 := str(0)
		b, ok2 := str(1)
		if !ok1 || !ok2 {
			return false
		}
		switch c.name {
		case "contains":
			return strings.Contains(a, b)
		case "startswith":
			return strings.HasPrefix(a, b)
		default:
			return strings.HasSuffix(a, b)
		}
	case "tolower", "toupper", "trim", "length":
		a, ok := str(0)
		if !ok {
			return nil
		}
		switch c.name {
		case "tolower":
			return strings.ToLower(a)
		case "toupper":
			return strings.ToUpper(a)
		case "trim":
			return strings.TrimSpace(a)
		default:
			return int64(utf8.RuneCountInString(a))
		}
	case "year", "month", "day", "hour", "minute":
		t, ok := args[0].(time.Time)
		if !ok {
			return nil
		}
		t = t.UTC()
		switch c.name {
		case "year":
			return int64(t.Year())
		case "month":
			return int64(t.Month())
		case "day":
			return int64(t.Day())
		case "hour":
			return int64(t.Hour())
		default:
			return int64(t.Minute())
		}
	}
	return nil
}

var arity = map[string]int{"contains": 2, "startswith": 2, "endswith": 2, "tolower": 1, "toupper": 1, "trim": 1, "length": 1,
	"year": 1, "month": 1, "day": 1, "hour": 1, "minute": 1}

func number(v any) (float64, bool) {
	switch x := v.(type) {
	case int64:
		return float64(x), true
	case float64:
		return x, true
	case int:
		return float64(x), true
	}
	return 0, false
}

// compareValues orders two non-nil values of the same kind.
func compareValues(a, b any) (int, bool) {
	if x, ok := number(a); ok {
		y, ok := number(b)
		return cmp.Compare(x, y), ok
	}
	switch x := a.(type) {
	case string:
		y, ok := b.(string)
		if !ok {
			return 0, false
		}
		return cmp.Compare(x, y), true
	case bool:
		y, ok := b.(bool)
		if !ok {
			return 0, false
		}
		switch {
		case x == y:
			return 0, true
		case !x:
			return -1, true
		default:
			return 1, true
		}
	case time.Time:
		y, ok := b.(time.Time)
		if !ok {
			return 0, false
		}
		return x.Compare(y), true
	}
	return 0, false
}

// compareOrder sorts nil first.
func compareOrder(a, b any) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return -1
	case b == nil:
		return 1
	}
	c, _ := compareValues(a, b)
	return c
}

// --- parser -------------------------------------------------------------

type token struct {
	kind byte // '(' ')' ',' 's' (string) 'w' (word)
	text string
}

func lex(s string) ([]token, error) {
	var out []token
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(' || c == ')' || c == ',':
			out = append(out, token{kind: c})
			i++
		case c == '\'':
			var b strings.Builder
			i++
			closed := false
			for i < len(s) {
				if s[i] == '\'' {
					if i+1 < len(s) && s[i+1] == '\'' {
						b.WriteByte('\'')
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				b.WriteByte(s[i])
				i++
			}
			if !closed {
				return nil, badRequest("unterminated string in $filter")
			}
			out = append(out, token{kind: 's', text: b.String()})
		default:
			j := i
			for j < len(s) && strings.IndexByte(" \t\n\r(),'", s[j]) < 0 {
				j++
			}
			out = append(out, token{kind: 'w', text: s[i:j]})
			i = j
		}
	}
	return out, nil
}

type parser struct {
	set  *EntitySet
	toks []token
	pos  int
}

const maxFilterDepth = 32

func parseFilter(set *EntitySet, s string) (Expr, error) {
	toks, err := lex(s)
	if err != nil {
		return nil, err
	}
	p := &parser{set: set, toks: toks}
	e, err := p.or(0)
	if err != nil {
		return nil, err
	}
	if p.pos != len(p.toks) {
		return nil, badRequest("unexpected %q in $filter", p.toks[p.pos].text)
	}
	return e, nil
}

func (p *parser) peekWord(w string) bool {
	return p.pos < len(p.toks) && p.toks[p.pos].kind == 'w' && strings.EqualFold(p.toks[p.pos].text, w)
}

func (p *parser) or(d int) (Expr, error) {
	l, err := p.and(d)
	if err != nil {
		return nil, err
	}
	for p.peekWord("or") {
		p.pos++
		r, err := p.and(d)
		if err != nil {
			return nil, err
		}
		l = &binary{op: "or", l: l, r: r}
	}
	return l, nil
}

func (p *parser) and(d int) (Expr, error) {
	l, err := p.unary(d)
	if err != nil {
		return nil, err
	}
	for p.peekWord("and") {
		p.pos++
		r, err := p.unary(d)
		if err != nil {
			return nil, err
		}
		l = &binary{op: "and", l: l, r: r}
	}
	return l, nil
}

func (p *parser) unary(d int) (Expr, error) {
	if p.peekWord("not") {
		p.pos++
		e, err := p.unary(d)
		if err != nil {
			return nil, err
		}
		return &not{e}, nil
	}
	return p.comparison(d)
}

func (p *parser) comparison(d int) (Expr, error) {
	l, err := p.primary(d)
	if err != nil {
		return nil, err
	}
	if p.pos < len(p.toks) && p.toks[p.pos].kind == 'w' {
		op := strings.ToLower(p.toks[p.pos].text)
		if _, ok := flipped[op]; ok {
			p.pos++
			r, err := p.primary(d)
			if err != nil {
				return nil, err
			}
			return &binary{op: op, l: l, r: r}, nil
		}
		switch op {
		case "add", "sub", "mul", "div", "mod", "has", "in":
			return nil, &Error{Status: 501, Msg: "the operator " + op + " is not supported in $filter"}
		}
	}
	return l, nil
}

func (p *parser) primary(d int) (Expr, error) {
	if d > maxFilterDepth {
		return nil, badRequest("$filter is nested too deeply")
	}
	if p.pos >= len(p.toks) {
		return nil, badRequest("$filter ends too early")
	}
	t := p.toks[p.pos]
	p.pos++
	switch t.kind {
	case '(':
		e, err := p.or(d + 1)
		if err != nil {
			return nil, err
		}
		if p.pos >= len(p.toks) || p.toks[p.pos].kind != ')' {
			return nil, badRequest("missing ) in $filter")
		}
		p.pos++
		return e, nil
	case 's':
		return &literal{t.text}, nil
	case 'w':
	default:
		return nil, badRequest("unexpected %q in $filter", string(t.kind))
	}
	w := t.text
	if p.pos < len(p.toks) && p.toks[p.pos].kind == '(' {
		name := strings.ToLower(w)
		n, ok := arity[name]
		if !ok {
			return nil, &Error{Status: 501, Msg: "the function " + w + " is not supported in $filter"}
		}
		p.pos++
		var args []Expr
		for {
			a, err := p.or(d + 1)
			if err != nil {
				return nil, err
			}
			args = append(args, a)
			if p.pos < len(p.toks) && p.toks[p.pos].kind == ',' {
				p.pos++
				continue
			}
			break
		}
		if p.pos >= len(p.toks) || p.toks[p.pos].kind != ')' {
			return nil, badRequest("missing ) after the arguments of %s", w)
		}
		p.pos++
		if len(args) != n {
			return nil, badRequest("%s takes %d argument(s)", w, n)
		}
		return &call{name: name, args: args}, nil
	}
	switch strings.ToLower(w) {
	case "true":
		return &literal{true}, nil
	case "false":
		return &literal{false}, nil
	case "null":
		return &literal{nil}, nil
	}
	if ix := p.set.Index(w); ix >= 0 {
		return &prop{ix: ix, kind: p.set.Props[ix].Kind}, nil
	}
	if t, ok := parseTime(w); ok {
		return &literal{t}, nil
	}
	if reGuid.MatchString(w) {
		return &literal{strings.ToLower(w)}, nil
	}
	num := strings.TrimRight(w, "LlMmDdFf")
	if i, err := strconv.ParseInt(num, 10, 64); err == nil {
		return &literal{i}, nil
	}
	if f, err := strconv.ParseFloat(num, 64); err == nil {
		return &literal{f}, nil
	}
	return nil, badRequest("unknown property or value %q in $filter", w)
}

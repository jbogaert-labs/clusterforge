package odata

import (
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Query is a parsed request on one entity set.
type Query struct {
	set     *EntitySet
	Filter  Expr
	Select  []int
	OrderBy []Order
	Top     int // -1 = none
	Skip    int
	Count   bool
	// SkipToken is the offset of the page (from $skiptoken).
	SkipToken int
	// raw keeps the options that select rows, for the cache key and the
	// next link.
	raw url.Values
}

// Order is one term of $orderby.
type Order struct {
	Index int
	Desc  bool
}

const maxQueryLen = 4096

// Parse reads the system query options of a request on set.
func Parse(set *EntitySet, v url.Values) (*Query, error) {
	q := &Query{set: set, Top: -1, raw: url.Values{}}
	for k := range v {
		if strings.HasPrefix(k, "$") && !slices.Contains([]string{"$filter", "$select", "$orderby", "$top", "$skip", "$count", "$skiptoken", "$format"}, k) {
			return nil, &Error{Status: 501, Msg: "the query option " + k + " is not supported"}
		}
	}
	if f := v.Get("$format"); f != "" && f != "json" && !strings.HasPrefix(f, "application/json") {
		return nil, badRequest("only $format=json is supported")
	}
	if f := strings.TrimSpace(v.Get("$filter")); f != "" {
		if len(f) > maxQueryLen {
			return nil, badRequest("$filter is too long")
		}
		e, err := parseFilter(set, f)
		if err != nil {
			return nil, err
		}
		q.Filter = e
		q.raw.Set("$filter", f)
	}
	q.Select = make([]int, len(set.Props))
	for i := range set.Props {
		q.Select[i] = i
	}
	if s := strings.TrimSpace(v.Get("$select")); s != "" && s != "*" {
		q.Select = nil
		for _, name := range strings.Split(s, ",") {
			name = strings.TrimSpace(name)
			ix := set.Index(name)
			if ix < 0 {
				return nil, badRequest("unknown property %q in $select", name)
			}
			if !slices.Contains(q.Select, ix) {
				q.Select = append(q.Select, ix)
			}
		}
		q.raw.Set("$select", s)
	}
	if s := strings.TrimSpace(v.Get("$orderby")); s != "" {
		for _, term := range strings.Split(s, ",") {
			f := strings.Fields(term)
			if len(f) == 0 || len(f) > 2 {
				return nil, badRequest("invalid $orderby")
			}
			ix := set.Index(f[0])
			if ix < 0 {
				return nil, badRequest("unknown property %q in $orderby", f[0])
			}
			o := Order{Index: ix}
			if len(f) == 2 {
				switch strings.ToLower(f[1]) {
				case "asc":
				case "desc":
					o.Desc = true
				default:
					return nil, badRequest("invalid $orderby direction %q", f[1])
				}
			}
			q.OrderBy = append(q.OrderBy, o)
		}
		q.raw.Set("$orderby", s)
	}
	num := func(name string) (int, error) {
		s := v.Get(name)
		if s == "" {
			return -1, nil
		}
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return 0, badRequest("%s must be a whole number of 0 or more", name)
		}
		q.raw.Set(name, s)
		return n, nil
	}
	var err error
	if q.Top, err = num("$top"); err != nil {
		return nil, err
	}
	if q.Skip, err = num("$skip"); err != nil {
		return nil, err
	}
	q.Skip = max(q.Skip, 0)
	switch v.Get("$count") {
	case "", "false":
	case "true":
		q.Count = true
		q.raw.Set("$count", "true")
	default:
		return nil, badRequest("$count is true or false")
	}
	if s := v.Get("$skiptoken"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 0 {
			return nil, badRequest("invalid $skiptoken")
		}
		q.SkipToken = n
	}
	return q, nil
}

// Key identifies the rows the query selects (filter and order, not the
// page), for a cache.
func (q *Query) Key() string {
	k := url.Values{}
	for _, name := range []string{"$filter", "$orderby"} {
		if s := q.raw.Get(name); s != "" {
			k.Set(name, s)
		}
	}
	return q.set.Name + "?" + k.Encode()
}

// Apply filters and sorts rows (before $skip, $top and paging).
func (q *Query) Apply(rows []Row) []Row {
	out := rows
	if q.Filter != nil {
		out = make([]Row, 0, len(rows))
		for _, r := range rows {
			if b, ok := q.Filter.eval(r).(bool); ok && b {
				out = append(out, r)
			}
		}
	}
	if len(q.OrderBy) > 0 {
		out = slices.Clone(out)
		slices.SortStableFunc(out, func(a, b Row) int {
			for _, o := range q.OrderBy {
				c := compareOrder(a[o.Index], b[o.Index])
				if o.Desc {
					c = -c
				}
				if c != 0 {
					return c
				}
			}
			return 0
		})
	}
	return out
}

// PageSize is the most rows in one response; the client follows
// @odata.nextLink for the rest.
const PageSize = 5000

// Paginate cuts the page out of the filtered, sorted rows. base is the
// feed root (ending in a slash); size is the page size (PageSize or the
// client's odata.maxpagesize).
func (q *Query) Paginate(rows []Row, base string, size int) *Page {
	if size <= 0 || size > PageSize {
		size = PageSize
	}
	all := rows
	if q.Skip < len(all) {
		all = all[q.Skip:]
	} else {
		all = nil
	}
	if q.Top >= 0 && q.Top < len(all) {
		all = all[:q.Top]
	}
	p := &Page{Set: q.set, Select: q.Select, Context: base}
	if q.Count {
		n := len(all)
		p.Count = &n
	}
	start := min(q.SkipToken, len(all))
	end := min(start+size, len(all))
	p.Rows = all[start:end]
	if end < len(all) {
		next := url.Values{}
		for k, v := range q.raw {
			next[k] = v
		}
		next.Set("$skiptoken", strconv.Itoa(end))
		p.NextLink = base + q.set.Name + "?" + strings.ReplaceAll(next.Encode(), "+", "%20")
	}
	return p
}

// TimeBounds gives the range the filter allows for a time property, from
// comparisons joined by "and" at the top: [from, to). A zero time is no
// bound.
func (q *Query) TimeBounds(prop string) (from, to time.Time) {
	ix := q.set.Index(prop)
	for _, c := range conjuncts(q.Filter) {
		pi, op, v, ok := c.propLiteral()
		if !ok || pi != ix {
			continue
		}
		t, ok := v.(time.Time)
		if !ok {
			continue
		}
		switch op {
		case "ge", "gt", "eq":
			if from.IsZero() || t.After(from) {
				from = t
			}
		}
		switch op {
		case "lt", "le", "eq":
			e := t
			if op != "lt" {
				e = t.Add(time.Nanosecond)
			}
			if to.IsZero() || e.Before(to) {
				to = e
			}
		}
	}
	return from, to
}

// Equals gives the values a property must equal, from "prop eq value" at
// the top of the filter or as an "or" of those; nil means no such limit.
func (q *Query) Equals(prop string) []any {
	ix := q.set.Index(prop)
	var out []any
	found := false
	for _, c := range conjuncts(q.Filter) {
		vals, ok := eqValues(c, ix)
		if !ok {
			continue
		}
		if found {
			out = slices.DeleteFunc(out, func(v any) bool { return !slices.Contains(vals, v) })
		} else {
			out, found = vals, true
		}
	}
	if !found {
		return nil
	}
	if out == nil {
		out = []any{}
	}
	return out
}

func eqValues(e Expr, ix int) ([]any, bool) {
	if b, ok := e.(*binary); ok && b.op == "or" {
		l, ok1 := eqValues(b.l, ix)
		r, ok2 := eqValues(b.r, ix)
		if !ok1 || !ok2 {
			return nil, false
		}
		return append(l, r...), true
	}
	pi, op, v, ok := e.propLiteral()
	if !ok || pi != ix || op != "eq" || v == nil {
		return nil, false
	}
	return []any{v}, true
}

func conjuncts(e Expr) []Expr {
	if e == nil {
		return nil
	}
	if b, ok := e.(*binary); ok && b.op == "and" {
		return append(conjuncts(b.l), conjuncts(b.r)...)
	}
	return []Expr{e}
}

var (
	reDateTime = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:\d{2})$`)
	reDate     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	reGuid     = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

func parseTime(s string) (time.Time, bool) {
	if reDate.MatchString(s) {
		t, err := time.Parse("2006-01-02", s)
		return t, err == nil
	}
	if !reDateTime.MatchString(s) {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04Z07:00"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

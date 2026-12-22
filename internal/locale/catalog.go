package locale

import (
	"embed"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

// Vertaalcatalogus voor de teksten van de server (meertaligheid, Jonas
// 14/12). De bron blijft Nederlands in de code; catalog/<taal>.json zet
// elke Nederlandse tekst om, met dezelfde fmt-plaatshouders (%s, %d, %v
// …). Een tekst met plaatshouders wordt een patroon: "Dienst %s plat"
// vertaalt ook "Dienst web plat". Wat de catalogus niet kent, blijft
// zoals het is.
//
// Vertaald wordt aan de rand: het JSON-antwoord van de API (zie
// httpapi.localize) en de meldingen (notify.Localize). Zo hoeft geen
// enkele functie te weten in welke taal haar tekst eindigt.

//go:embed catalog/*.json
var catalogFS embed.FS

type pattern struct {
	re *regexp.Regexp
	// out is de vertaling met plaatshouders: segmenten en welke vangst
	// waar komt.
	out []piece
	// lits is het aantal letterlijke tekens: bij meer treffers wint het
	// meest specifieke patroon.
	lits int
}

type piece struct {
	text string
	arg  int // -1 = text
}

type catalog struct {
	exact map[string]string
	// index: ankerwoord → patronen die dat woord letterlijk bevatten.
	index map[string][]*pattern
}

var (
	catalogs   map[string]*catalog
	catalogsMu sync.Once
)

func load() {
	catalogs = map[string]*catalog{}
	entries, _ := catalogFS.ReadDir("catalog")
	for _, e := range entries {
		lang := strings.TrimSuffix(e.Name(), ".json")
		b, err := catalogFS.ReadFile("catalog/" + e.Name())
		if err != nil {
			continue
		}
		var m map[string]string
		if json.Unmarshal(b, &m) != nil {
			continue
		}
		catalogs[lang] = build(m)
	}
}

// verb is een fmt-plaatshouder, eventueel met index (%[2]s) of vlaggen.
var verb = regexp.MustCompile(`%(?:\[(\d+)\])?[-+# 0-9.]*([a-zA-Z%])`)

// twoStep is een werkwoord dat pas bij een tweede Sprintf ingevuld wordt: %%s.
var twoStep = regexp.MustCompile(`%%((?:\[\d+\])?[-+# 0-9.]*[a-zA-Z])`)

var wordRe = regexp.MustCompile(`[\p{L}][\p{L}\p{N}'-]*`)

func build(m map[string]string) *catalog {
	c := &catalog{exact: map[string]string{}, index: map[string][]*pattern{}}
	type pend struct {
		p     *pattern
		words []string
	}
	var all []pend
	freq := map[string]int{}
	type entry struct{ src, dst string }
	entries := make([]entry, 0, len(m))
	for src, dst := range m {
		// Een tekst die in twee stappen ontstaat (eerst %%s, later %s) staat
		// met %%s in de code; de uiteindelijke tekst heeft dan %s.
		if twoStep.MatchString(src) && !verb.MatchString(twoStep.ReplaceAllString(src, "")) {
			src, dst = twoStep.ReplaceAllString(src, "%$1"), twoStep.ReplaceAllString(dst, "%$1")
		}
		entries = append(entries, entry{src, dst})
	}
	// translate kort witruimte rond een tekst in voor het zoeken: een bron
	// die met een regeleinde begint of eindigt, telt dus ook zonder.
	for src, dst := range m {
		if t := strings.TrimSpace(src); t != src && t != "" {
			if _, ok := m[t]; !ok {
				entries = append(entries, entry{t, strings.TrimSpace(dst)})
			}
		}
	}
	for _, e := range entries {
		src, dst := e.src, e.dst
		if dst == "" || dst == src {
			continue
		}
		if !verb.MatchString(src) {
			c.exact[src] = dst
			continue
		}
		p, words, ok := compile(src, dst)
		if !ok {
			// Alleen %% of niets bruikbaars: dan is het een gewone tekst.
			c.exact[unescape(src)] = unescape(dst)
			continue
		}
		for _, w := range words {
			freq[w]++
		}
		all = append(all, pend{p, words})
	}
	for _, x := range all {
		if len(x.words) == 0 {
			continue
		}
		best := x.words[0]
		for _, w := range x.words[1:] {
			if freq[w] < freq[best] || (freq[w] == freq[best] && len(w) > len(best)) {
				best = w
			}
		}
		c.index[best] = append(c.index[best], x.p)
	}
	for _, ps := range c.index {
		sort.SliceStable(ps, func(i, j int) bool { return ps[i].lits > ps[j].lits })
	}
	return c
}

func unescape(s string) string { return strings.ReplaceAll(s, "%%", "%") }

// compile maakt van een bronpatroon een reguliere uitdrukking en van de
// vertaling de stukken. Geeft ook de letterlijke woorden (voor de index).
func compile(src, dst string) (*pattern, []string, bool) {
	var re strings.Builder
	re.WriteString(`(?s)^`)
	n := 0
	last := 0
	lits := 0
	var words []string
	addLit := func(s string) {
		s = unescape(s)
		re.WriteString(regexp.QuoteMeta(s))
		lits += len(s)
		for _, w := range wordRe.FindAllString(s, -1) {
			if len([]rune(w)) >= 3 {
				words = append(words, strings.ToLower(w))
			}
		}
	}
	for _, loc := range verb.FindAllStringSubmatchIndex(src, -1) {
		v := src[loc[4]:loc[5]]
		if v == "%" {
			continue
		}
		addLit(src[last:loc[0]])
		last = loc[1]
		n++
		switch v {
		case "d":
			re.WriteString(`(-?[0-9]+)`)
		default:
			re.WriteString(`(.*?)`)
		}
	}
	if n == 0 {
		return nil, nil, false
	}
	addLit(src[last:])
	re.WriteString(`$`)
	rx, err := regexp.Compile(re.String())
	if err != nil {
		return nil, nil, false
	}
	p := &pattern{re: rx, lits: lits}
	last = 0
	seq := 0
	for _, loc := range verb.FindAllStringSubmatchIndex(dst, -1) {
		v := dst[loc[4]:loc[5]]
		if v == "%" {
			continue
		}
		p.out = append(p.out, piece{text: unescape(dst[last:loc[0]]), arg: -1})
		last = loc[1]
		idx := seq
		if loc[2] >= 0 {
			if k, err := strconv.Atoi(dst[loc[2]:loc[3]]); err == nil {
				idx = k - 1
			}
		}
		seq = idx + 1
		if idx < 0 || idx >= n {
			return nil, nil, false
		}
		p.out = append(p.out, piece{arg: idx})
	}
	p.out = append(p.out, piece{text: unescape(dst[last:]), arg: -1})
	return p, words, true
}

// Translate zet een tekst van de server (Nederlands) om naar lang. Voor
// "nl", een onbekende taal of een tekst die de catalogus niet kent,
// geeft het s terug.
func Translate(lang, s string) string {
	if lang == "" || lang == "nl" || s == "" {
		return s
	}
	catalogsMu.Do(load)
	c := catalogs[lang]
	if c == nil {
		return s
	}
	return c.translate(s, 0)
}

// maxLines is de grootste tekst (een joblog) die regel per regel vertaald
// wordt; een grotere blijft zoals hij is.
const maxLines = 2000

func (c *catalog) translate(s string, depth int) string {
	t := c.translateOne(s, depth)
	if t != s || !strings.Contains(s, "\n") {
		return t
	}
	// Een uitvoer van meerdere regels (een joblog): elke regel apart.
	lines := strings.Split(s, "\n")
	if len(lines) > maxLines {
		return s
	}
	changed := false
	for i, l := range lines {
		if n := c.translateOne(l, 1); n != l {
			lines[i], changed = n, true
		}
	}
	if !changed {
		return s
	}
	return strings.Join(lines, "\n")
}

func (c *catalog) translateOne(s string, depth int) string {
	if t, ok := c.exact[s]; ok {
		return t
	}
	if depth > 4 || !hasLetter(s) {
		return s
	}
	// Spaties en leestekens rond de tekst blijven staan.
	trim := strings.TrimSpace(s)
	if trim != s && trim != "" {
		if t := c.translate(trim, depth+1); t != trim {
			i := strings.Index(s, trim)
			return s[:i] + t + s[i+len(trim):]
		}
		return s
	}
	if t, ok := c.match(s, depth); ok {
		return t
	}
	// Een foutketen "a: b: c" (fmt.Errorf met %w): elk deel apart.
	// Meer regels: translate doet elke regel apart.
	if i := strings.Index(s, ": "); i > 0 && !strings.Contains(s, "\n") {
		a, b := s[:i], s[i+2:]
		ta, tb := c.translate(a, depth+1), c.translate(b, depth+1)
		if ta != a || tb != b {
			return ta + ": " + tb
		}
	}
	return s
}

func (c *catalog) match(s string, depth int) (string, bool) {
	seen := map[*pattern]bool{}
	var best *pattern
	var bestM []string
	for _, w := range wordRe.FindAllString(s, -1) {
		if len([]rune(w)) < 3 {
			continue
		}
		for _, p := range c.index[strings.ToLower(w)] {
			if seen[p] {
				continue
			}
			seen[p] = true
			if best != nil && p.lits <= best.lits {
				continue
			}
			if m := p.re.FindStringSubmatch(s); m != nil {
				best, bestM = p, m
			}
		}
	}
	if best == nil {
		return "", false
	}
	var b strings.Builder
	for _, pc := range best.out {
		if pc.arg < 0 {
			b.WriteString(pc.text)
			continue
		}
		b.WriteString(c.translate(bestM[pc.arg+1], depth+1))
	}
	return b.String(), true
}

func hasLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) {
			return true
		}
	}
	return false
}

// De taal van de server zelf (meldingen, e-mails): de standaardtaal van
// de installatie. Default en SetDefault houden ze bij.
var serverLang atomic.Value

// Server is de standaardtaal van de installatie, zoals laatst gelezen.
// Nog niet gelezen: de brontaal (de tekst blijft zoals ze is).
func Server() string {
	if l, ok := serverLang.Load().(string); ok && l != "" {
		return l
	}
	return "nl"
}

func setServer(l string) { serverLang.Store(l) }

// Package odata serves read-only tables as an OData v4 feed, the format
// Power BI, Excel and most BI tools read without a custom connector. It
// covers what those clients send: the service document, $metadata (CSDL),
// and entity sets with $filter, $select, $orderby, $top, $skip, $count and
// server-driven paging through @odata.nextLink. Rows are produced by the
// caller; this package describes, filters, sorts, pages and encodes them.
package odata

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"math"
	"strings"
	"time"
)

// Kind is the EDM type of a property.
type Kind int

const (
	String Kind = iota
	Int
	Double
	Bool
	Time
	Guid
)

func (k Kind) edm() string {
	switch k {
	case Int:
		return "Edm.Int64"
	case Double:
		return "Edm.Double"
	case Bool:
		return "Edm.Boolean"
	case Time:
		return "Edm.DateTimeOffset"
	case Guid:
		return "Edm.Guid"
	default:
		return "Edm.String"
	}
}

// Property is one column of an entity set.
type Property struct {
	Name     string
	Kind     Kind
	Nullable bool
}

// EntitySet is one table: its name in the feed, its entity type and its
// key properties.
type EntitySet struct {
	Name  string
	Type  string
	Key   []string
	Props []Property
}

// Index gives the position of a property, or -1.
func (e *EntitySet) Index(name string) int {
	for i, p := range e.Props {
		if p.Name == name {
			return i
		}
	}
	return -1
}

// Service is a feed: a namespace, a container name and its sets.
type Service struct {
	Namespace string
	Container string
	Sets      []EntitySet
}

// Set finds a set by name.
func (s *Service) Set(name string) (*EntitySet, bool) {
	for i := range s.Sets {
		if s.Sets[i].Name == name {
			return &s.Sets[i], true
		}
	}
	return nil, false
}

// Row is one entity: values in the order of the set's properties. A value
// is nil, string, int64, float64, bool or time.Time; a Guid is a string.
type Row []any

// Error is a request the feed cannot answer; it becomes a 400 (or 501 for
// a feature the feed does not support).
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func badRequest(format string, a ...any) *Error {
	return &Error{Status: 400, Msg: fmt.Sprintf(format, a...)}
}

// Metadata writes the CSDL document of the service.
func (s *Service) Metadata() []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<edmx:Edmx Version="4.0" xmlns:edmx="http://docs.oasis-open.org/odata/ns/edmx"><edmx:DataServices>`)
	fmt.Fprintf(&b, `<Schema Namespace="%s" xmlns="http://docs.oasis-open.org/odata/ns/edm">`, esc(s.Namespace))
	for _, set := range s.Sets {
		fmt.Fprintf(&b, `<EntityType Name="%s"><Key>`, esc(set.Type))
		for _, k := range set.Key {
			fmt.Fprintf(&b, `<PropertyRef Name="%s"/>`, esc(k))
		}
		b.WriteString(`</Key>`)
		for _, p := range set.Props {
			fmt.Fprintf(&b, `<Property Name="%s" Type="%s"`, esc(p.Name), p.Kind.edm())
			if !p.Nullable {
				b.WriteString(` Nullable="false"`)
			}
			b.WriteString(`/>`)
		}
		b.WriteString(`</EntityType>`)
	}
	fmt.Fprintf(&b, `<EntityContainer Name="%s">`, esc(s.Container))
	for _, set := range s.Sets {
		fmt.Fprintf(&b, `<EntitySet Name="%s" EntityType="%s.%s"/>`, esc(set.Name), esc(s.Namespace), esc(set.Type))
	}
	b.WriteString(`</EntityContainer></Schema></edmx:DataServices></edmx:Edmx>`)
	return b.Bytes()
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// ServiceDocument lists the sets; base is the URL of the feed root,
// ending in a slash.
func (s *Service) ServiceDocument(base string) []byte {
	type entry struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
		URL  string `json:"url"`
	}
	doc := struct {
		Context string  `json:"@odata.context"`
		Value   []entry `json:"value"`
	}{Context: base + "$metadata", Value: []entry{}}
	for _, set := range s.Sets {
		doc.Value = append(doc.Value, entry{set.Name, "EntitySet", set.Name})
	}
	out, _ := json.Marshal(doc)
	return out
}

// Page is one response of an entity set.
type Page struct {
	Set      *EntitySet
	Select   []int
	Rows     []Row
	Count    *int
	NextLink string
	// Context is the URL of the feed root, ending in a slash.
	Context string
}

// Encode writes the page as OData JSON (odata.metadata=minimal).
func (p *Page) Encode() []byte {
	var b bytes.Buffer
	ctx := p.Context + "$metadata#" + p.Set.Name
	if len(p.Select) != len(p.Set.Props) {
		names := make([]string, len(p.Select))
		for i, ix := range p.Select {
			names[i] = p.Set.Props[ix].Name
		}
		ctx += "(" + strings.Join(names, ",") + ")"
	}
	b.WriteString(`{"@odata.context":`)
	writeJSON(&b, ctx)
	if p.Count != nil {
		fmt.Fprintf(&b, `,"@odata.count":%d`, *p.Count)
	}
	b.WriteString(`,"value":[`)
	for i, r := range p.Rows {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('{')
		for j, ix := range p.Select {
			if j > 0 {
				b.WriteByte(',')
			}
			writeJSON(&b, p.Set.Props[ix].Name)
			b.WriteByte(':')
			writeValue(&b, r[ix])
		}
		b.WriteByte('}')
	}
	b.WriteByte(']')
	if p.NextLink != "" {
		b.WriteString(`,"@odata.nextLink":`)
		writeJSON(&b, p.NextLink)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func writeJSON(b *bytes.Buffer, v any) {
	out, _ := json.Marshal(v)
	b.Write(out)
}

func writeValue(b *bytes.Buffer, v any) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			b.WriteString("null")
			return
		}
		writeJSON(b, x)
	case time.Time:
		writeJSON(b, x.UTC().Format(time.RFC3339Nano))
	default:
		writeJSON(b, x)
	}
}

// ErrorBody is the OData error document for err.
func ErrorBody(code, msg string) []byte {
	out, _ := json.Marshal(map[string]any{"error": map[string]string{"code": code, "message": msg}})
	return out
}

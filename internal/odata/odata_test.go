package odata

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/parquet-go/parquet-go"
)

var testSvc = Service{Namespace: "Test.NS", Container: "C", Sets: []EntitySet{{
	Name: "Things", Type: "Thing", Key: []string{"Id"},
	Props: []Property{
		{Name: "Id", Kind: Guid},
		{Name: "Name", Kind: String},
		{Name: "Severity", Kind: Int},
		{Name: "Value", Kind: Double, Nullable: true},
		{Name: "Open", Kind: Bool},
		{Name: "At", Kind: Time},
	},
}}}

func rows() []Row {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	return []Row{
		{"11111111-1111-1111-1111-111111111111", "alpha", int64(1), 1.5, true, t0},
		{"22222222-2222-2222-2222-222222222222", "beta", int64(3), nil, false, t0.Add(time.Hour)},
		{"33333333-3333-3333-3333-333333333333", "O'Neil", int64(5), 9.0, true, t0.Add(48 * time.Hour)},
	}
}

func run(t *testing.T, qs string) []Row {
	t.Helper()
	v, _ := url.ParseQuery(qs)
	set, _ := testSvc.Set("Things")
	q, err := Parse(set, v)
	if err != nil {
		t.Fatalf("%s: %v", qs, err)
	}
	return q.Apply(rows())
}

func names(rs []Row) string {
	var out []string
	for _, r := range rs {
		out = append(out, r[1].(string))
	}
	return strings.Join(out, ",")
}

func TestFilter(t *testing.T) {
	cases := map[string]string{
		"$filter=Severity ge 3":                                     "beta,O'Neil",
		"$filter=Severity gt 1 and Open eq true":                    "O'Neil",
		"$filter=Name eq 'O''Neil' or Name eq 'alpha'":              "alpha,O'Neil",
		"$filter=not (Open eq true)":                                "beta",
		"$filter=Value eq null":                                     "beta",
		"$filter=Value ne null and Value lt 5":                      "alpha",
		"$filter=At ge 2026-12-01T01:00:00Z":                        "beta,O'Neil",
		"$filter=At lt 2026-12-02":                                  "alpha,beta",
		"$filter=At ge 2026-12-01T02:00:00%2B01:00":                 "beta,O'Neil",
		"$filter=contains(tolower(Name),'ne')":                      "O'Neil",
		"$filter=startswith(Name,'a') or endswith(Name,'ta')":       "alpha,beta",
		"$filter=Id eq 22222222-2222-2222-2222-222222222222":        "beta",
		"$filter=year(At) eq 2026 and day(At) eq 3":                 "O'Neil",
		"$filter=3 le Severity":                                     "beta,O'Neil",
		"$filter=length(Name) eq 4":                                 "beta",
		"$orderby=Severity desc":                                    "O'Neil,beta,alpha",
		"$orderby=Value asc,Name desc":                              "beta,alpha,O'Neil",
		"$filter=Severity eq 1.5":                                   "",
		"$filter=(Severity eq 1 or Severity eq 5) and Open eq true": "alpha,O'Neil",
	}
	for qs, want := range cases {
		if got := names(run(t, qs)); got != want {
			t.Errorf("%s: got %q, want %q", qs, got, want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	set, _ := testSvc.Set("Things")
	for qs, status := range map[string]int{
		"$filter=Nope eq 1":          400,
		"$filter=Name eq 'x":         400,
		"$filter=Severity add 1":     501,
		"$filter=substring(Name, 1)": 501,
		"$expand=X":                  501,
		"$select=Name,Bad":           400,
		"$orderby=Name sideways":     400,
		"$top=-1":                    400,
		"$count=maybe":               400,
		"$filter=(Name eq 'a'":       400,
		"$filter=contains(Name)":     400,
	} {
		v, _ := url.ParseQuery(qs)
		_, err := Parse(set, v)
		var oe *Error
		if !errors.As(err, &oe) || oe.Status != status {
			t.Errorf("%s: got %v, want status %d", qs, err, status)
		}
	}
}

func TestPushdown(t *testing.T) {
	set, _ := testSvc.Set("Things")
	v, _ := url.ParseQuery("$filter=At ge 2026-12-01T00:00:00Z and At lt 2026-12-05T00:00:00Z and (Id eq 11111111-1111-1111-1111-111111111111 or Id eq 22222222-2222-2222-2222-222222222222) and Severity gt 0")
	q, err := Parse(set, v)
	if err != nil {
		t.Fatal(err)
	}
	from, to := q.TimeBounds("At")
	if !from.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || !to.Equal(time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("bounds %v %v", from, to)
	}
	ids := q.Equals("Id")
	if len(ids) != 2 || ids[0] != "11111111-1111-1111-1111-111111111111" {
		t.Errorf("ids %v", ids)
	}
	if q.Equals("Name") != nil {
		t.Error("Name has no limit")
	}
	// An "or" at the top means no bound.
	v, _ = url.ParseQuery("$filter=At ge 2026-12-01 or Severity eq 1")
	q, _ = Parse(set, v)
	if f, _ := q.TimeBounds("At"); !f.IsZero() {
		t.Error("or must not bound")
	}
}

func TestPaginateAndEncode(t *testing.T) {
	set, _ := testSvc.Set("Things")
	v, _ := url.ParseQuery("$select=Name,Value&$count=true&$orderby=Name&$skip=0")
	q, err := Parse(set, v)
	if err != nil {
		t.Fatal(err)
	}
	all := q.Apply(rows())
	p := q.Paginate(all, "https://cf.example/api/v1/monitor/odata/", 2)
	if p.NextLink == "" || !strings.Contains(p.NextLink, "%24skiptoken=2") || !strings.Contains(p.NextLink, "%24select=Name%2CValue") {
		t.Fatalf("next link %q", p.NextLink)
	}
	var doc map[string]any
	if err := json.Unmarshal(p.Encode(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc["@odata.context"] != "https://cf.example/api/v1/monitor/odata/$metadata#Things(Name,Value)" || doc["@odata.count"] != 3.0 {
		t.Errorf("doc %v", doc)
	}
	vals := doc["value"].([]any)
	if len(vals) != 2 || vals[0].(map[string]any)["Name"] != "O'Neil" {
		t.Errorf("value %v", vals)
	}
	if _, ok := vals[0].(map[string]any)["Id"]; ok {
		t.Error("Id was not selected")
	}
	// The second page has no next link.
	nl, _ := url.Parse(p.NextLink)
	q2, err := Parse(set, nl.Query())
	if err != nil {
		t.Fatal(err)
	}
	p2 := q2.Paginate(q2.Apply(rows()), "https://cf.example/api/v1/monitor/odata/", 2)
	if len(p2.Rows) != 1 || p2.NextLink != "" || q2.Key() != q.Key() {
		t.Errorf("page 2: %d rows, next %q", len(p2.Rows), p2.NextLink)
	}
	// $top limits before paging.
	v, _ = url.ParseQuery("$top=1")
	q3, _ := Parse(set, v)
	if p3 := q3.Paginate(q3.Apply(rows()), "/", 2); len(p3.Rows) != 1 || p3.NextLink != "" {
		t.Errorf("top: %d rows", len(p3.Rows))
	}
}

func TestMetadata(t *testing.T) {
	md := string(testSvc.Metadata())
	for _, want := range []string{
		`<EntityType Name="Thing"><Key><PropertyRef Name="Id"/></Key>`,
		`<Property Name="Id" Type="Edm.Guid" Nullable="false"/>`,
		`<Property Name="Value" Type="Edm.Double"/>`,
		`<Property Name="At" Type="Edm.DateTimeOffset" Nullable="false"/>`,
		`<EntitySet Name="Things" EntityType="Test.NS.Thing"/>`,
	} {
		if !strings.Contains(md, want) {
			t.Errorf("metadata lacks %s", want)
		}
	}
	var doc struct {
		Value []struct{ Name, URL string }
	}
	if err := json.Unmarshal(testSvc.ServiceDocument("/x/"), &doc); err != nil || len(doc.Value) != 1 || doc.Value[0].Name != "Things" {
		t.Errorf("service document %v %v", doc, err)
	}
}

func TestFiles(t *testing.T) {
	set, _ := testSvc.Set("Things")
	rs := append(rows(), Row{"44444444-4444-4444-4444-444444444444", "=cmd()", int64(0), nil, false, time.Unix(0, 0)})
	c, err := EncodeCSV(set, rs)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(c)), "\n")
	if !strings.HasPrefix(lines[0], "\ufeffId,Name,Severity,Value,Open,At") || len(lines) != 5 {
		t.Fatalf("csv: %q", c)
	}
	if lines[2] != "22222222-2222-2222-2222-222222222222,beta,3,,false,2026-12-01T01:00:00Z" || !strings.Contains(lines[4], ",'=cmd(),") {
		t.Fatalf("csv rows: %q", lines)
	}

	p, err := EncodeParquet(set, rs)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parquet.OpenFile(bytes.NewReader(p), int64(len(p)))
	if err != nil {
		t.Fatal(err)
	}
	if f.NumRows() != 4 {
		t.Fatalf("parquet rows %d", f.NumRows())
	}
	r := parquet.NewReader(bytes.NewReader(p))
	got := make([]parquet.Row, 4)
	if n, err := r.ReadRows(got); n != 4 && err != nil {
		t.Fatalf("read %d: %v", n, err)
	}
	schema := ParquetSchema(set)
	val := func(row parquet.Row, name string) parquet.Value {
		leaf, _ := schema.Lookup(name)
		for _, v := range row {
			if v.Column() == leaf.ColumnIndex {
				return v
			}
		}
		t.Fatalf("no column %s", name)
		return parquet.Value{}
	}
	if string(val(got[1], "Name").ByteArray()) != "beta" || !val(got[1], "Value").IsNull() || val(got[2], "Value").Double() != 9 ||
		val(got[0], "At").Int64() != time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).UnixMilli() || val(got[2], "Severity").Int64() != 5 {
		t.Fatalf("parquet values %v", got[:3])
	}
}

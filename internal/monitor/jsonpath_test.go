package monitor

import "testing"

func TestQueryJSON(t *testing.T) {
	doc := `{"data":[{"fsname":"/","fstype":"ext4","bytes":{"pused":81.5,"used":10}},
		{"fsname":"/boot","fstype":"vfat","bytes":{"pused":12,"used":2}},
		{"fsname":"/srv data","fstype":"xfs","bytes":{"pused":95,"used":30}}],
		"name":"x","a b":{"c":[1,2,3]},"ok":true}`
	cases := []struct{ path, want string }{
		{"$.name", "x"},
		{"$['a b'].c[1]", "2"},
		{"$['a b'].c[-1]", "3"},
		{"$['a b'].c[0:2]", "[1,2]"},
		{"$.data[*].fsname", `["/","/boot","/srv data"]`},
		{"$..fsname", `["/","/boot","/srv data"]`},
		{`$.data[?(@.fsname == "/srv data")].bytes.pused.first()`, "95"},
		{`$.data[?(@.fstype =~ "^(ext4|xfs)$" && @.bytes.pused > 80)].fsname`, `["/","/srv data"]`},
		{`$.data[?(!(@.fstype == "vfat"))].fsname.length()`, "2"},
		{"$.data[*].bytes.used.sum()", "42"},
		{"$.data[*].bytes.pused.max()", "95"},
		{"$.data.length()", "3"},
		{"$['a b'].c.avg()", "2"},
		{"$.ok", "true"},
		{"$['a b']", `{"c":[1,2,3]}`},
		{`$.data[?(@.missing)].fsname`, ""},
	}
	for _, c := range cases {
		got, err := queryJSON(doc, c.path)
		if c.want == "" {
			if err == nil {
				t.Errorf("%s: want no data, got %q", c.path, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("%s: got %q %v, want %q", c.path, got, err, c.want)
		}
	}
	for _, bad := range []string{"data", "$.x[", "$.f(1)", `$[?(@.a =~ 1)]`, "$..", "$..[", "$.data.nosuch()", "$.data.first().nosuch()", "$.name."} {
		if _, err := queryJSON(doc, bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

// The forms the official Zabbix templates use next to the plain ones: a dot
// before a bracket, a bracket after a deep scan, and a path that goes on
// after a function.
func TestQueryJSONZabbixForms(t *testing.T) {
	doc := `{"data":[{"fsname":"/","fstype":"ext4","bytes":{"pused":81.5,"used":10}},
		{"fsname":"/boot","fstype":"vfat","bytes":{"pused":12,"used":2}}],
		"accepted conn":7,"a b":{"c":[1,2,3]},
		"metrics":[{"Label":"cpu","Values":[[5,6],[7]]},{"Label":"mem","Values":[[9]]}]}`
	for _, c := range []struct{ path, want string }{
		{"$.['accepted conn']", "7"},
		{"$.['a b'].['c'].[1]", "2"},
		{"$.data.[0].fsname", "/"},
		{"$.data.[*].fsname", `["/","/boot"]`},
		{`$.data.[?(@.fsname == '/boot')].fstype.first()`, "vfat"},
		{`$.data.[?(@.fsname=='/')].bytes.['pused'].first()`, "81.5"},
		{"$..['fsname']", `["/","/boot"]`},
		{"$..['pused'].max()", "81.5000"},
		{"$..['pused','used']", `[81.5,10,12,2]`},
		{`$..[?(@.fstype == "vfat")].fsname`, `["/boot"]`},
		{"$['a b']..*", `[[1,2,3],1,2,3]`},
		{"$['a b']..[0]", "[1]"},
		{`$.metrics.[?(@.Label == "cpu")].Values.first().first()`, "[5,6]"},
		{`$.metrics[?(@.Label == "cpu")].Values.first().first().first()`, "5"},
		{`$.metrics[?(@.Label == "cpu")].Values.first().length()`, "2"},
		{`$.data.first().bytes.used`, "10"},
		{`$.data[*].bytes.first().pused`, "81.5"},
		{`$.metrics[*].Values.first()[1]`, "[7]"},
		{`$.metrics.length()`, "2"},
	} {
		got, err := queryJSON(doc, c.path)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q %v, want %q", c.path, got, err, c.want)
		}
	}
	// A function in the middle that finds nothing is no data, as at the end.
	for _, none := range []string{`$.data[?(@.fsname == "/none")].bytes.first().used`, `$.nothing.first().x`} {
		if got, err := queryJSON(doc, none); err == nil {
			t.Errorf("%s: want no data, got %q", none, got)
		}
	}
}

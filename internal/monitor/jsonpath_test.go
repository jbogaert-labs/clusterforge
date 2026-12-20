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
	for _, bad := range []string{"data", "$.x[", "$.f(1)", `$[?(@.a =~ 1)]`} {
		if _, err := queryJSON(doc, bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

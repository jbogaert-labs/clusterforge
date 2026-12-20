package monproxy

import (
	"strings"
	"testing"
)

func TestParseDiskStats(t *testing.T) {
	in := `# HELP vm_data_size_bytes x
vm_data_size_bytes{type="storage/inmemory"} 100
vm_data_size_bytes{type="indexdb/file"} 2.5e3
vm_free_disk_space_bytes{path="/victoria-metrics-data"} 4000
vm_free_disk_space_limit_bytes 0
vl_free_disk_space_bytes{path="/x"} 99
`
	st := parseDiskStats(strings.NewReader(in), "vm")
	if st == nil || st.Data != 2600 || st.Free != 4000 {
		t.Fatalf("vm: %+v", st)
	}
	st = parseDiskStats(strings.NewReader(in), "vl")
	if st == nil || st.Data != 0 || st.Free != 99 {
		t.Fatalf("vl: %+v", st)
	}
	if parseDiskStats(strings.NewReader("other 1\n"), "vm") != nil {
		t.Fatal("no metrics should give nil")
	}
}

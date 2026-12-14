package templates

import (
	"strings"
	"testing"
)

// TestParamMaxLength: bugs 7/12 punt 5. mynetworks van postfix-relay mag
// langer dan 200 tekens (15 VLAN's), met spaties na de komma; andere
// strings blijven op 200.
func TestParamMaxLength(t *testing.T) {
	p := Param{Name: "mynetworks", Type: "string", Label: "x", MaxLength: 2000,
		Pattern: `[0-9]{1,3}(\.[0-9]{1,3}){3}/([89]|[12][0-9]|3[0-2])( ?, ?[0-9]{1,3}(\.[0-9]{1,3}){3}/([89]|[12][0-9]|3[0-2]))*`}
	if err := p.check(); err != nil {
		t.Fatal(err)
	}
	var nets []string
	for i := 96; i < 128; i++ {
		nets = append(nets, "192.168."+itoa(i)+".0/24")
	}
	long := strings.Join(nets, ", ")
	if len(long) <= 200 {
		t.Fatal("test te kort")
	}
	if _, err := p.normalize(long, true); err != nil {
		t.Errorf("lange lijst: %v", err)
	}
	q := Param{Name: "x", Type: "string", Label: "x"}
	if err := q.check(); err != nil {
		t.Fatal(err)
	}
	if _, err := q.normalize(strings.Repeat("a", 201), true); err == nil {
		t.Error("standaard hoort 200 te blijven")
	}
	bad := Param{Name: "x", Type: "int", Label: "x", MaxLength: 10}
	if err := bad.check(); err == nil {
		t.Error("max_length bij een int hoort te falen")
	}
}

func itoa(i int) string {
	return strings.TrimLeft(string([]byte{byte('0' + i/100), byte('0' + i/10%10), byte('0' + i%10)}), "0")
}

package monitor

import (
	"strings"
	"testing"
	"time"
)

func TestExpressions(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	started := now.Add(-time.Hour)
	at := func(sec int) time.Time { return now.Add(-time.Duration(sec) * time.Second) }
	data := map[string][]Sample{
		"system.cpu.util":       {{at(10), "95"}, {at(70), "80"}, {at(130), "70"}, {at(400), "10"}},
		"vfs.fs.size[/,pused]":  {{at(5), "91.5"}},
		"agent.ping":            {{at(600), "1"}},
		"app.status":            {{at(1), "degraded: db slow"}, {at(61), "ok"}},
		`proc.num[,,,"a,b"]`:    {{at(1), "0"}},
		"net.if.in[eth0,bytes]": {{at(1), "300"}, {at(61), "100"}},
	}
	hist := func(k string) ([]Sample, bool) { s, ok := data[k]; return s, ok }
	macros := func(name, ctx string) (string, bool) {
		switch {
		case name == "{$CPU.MAX}":
			return "90", true
		case name == "{$FS.PUSED.MAX.CRIT}" && ctx == "/":
			return "95", true
		case name == "{$FS.PUSED.MAX.CRIT}":
			return "90", true
		}
		return "", false
	}
	for _, c := range []struct {
		expr     string
		want, ok bool
	}{
		{"last(/Linux/system.cpu.util)>90", true, true},
		{"last(/Linux/system.cpu.util)>{$CPU.MAX}", true, true},
		{"last(/Linux/system.cpu.util,#2)>{$CPU.MAX}", false, true},
		{"prev(/Linux/system.cpu.util)=80", true, true},
		{"avg(/Linux/system.cpu.util,3m)>80", true, true}, // (95+80+70)/3
		{"avg(/Linux/system.cpu.util,3m)>81.7", false, true},
		{"avg(/Linux/system.cpu.util,3m)>81.66 and avg(/Linux/system.cpu.util,3m)<81.67", true, true},
		{"min(/Linux/system.cpu.util,#3)>=70", true, true},
		{"max(/Linux/system.cpu.util,10m)=95", true, true},
		{"sum(/Linux/system.cpu.util,1h)=255", true, true},
		{"count(/Linux/system.cpu.util,1h,\"gt\",75)=2", true, true},
		{"count(/Linux/system.cpu.util,1h)=4", true, true},
		{"nodata(/Linux/agent.ping,5m)=1", true, true},
		{"nodata(/Linux/agent.ping,15m)=0", true, true},
		{"nodata(/Linux/agent.ping,2h)=0", true, true},
		{"nodata(/Linux/missing.key,2h)=1", false, false}, // the server runs only one hour
		{"last(/Linux/vfs.fs.size[/,pused])>{$FS.PUSED.MAX.CRIT:\"/\"}", false, true},
		{"last(/Linux/vfs.fs.size[/,pused])>{$FS.PUSED.MAX.CRIT:\"/data\"}", true, true},
		{"find(/App/app.status,,\"like\",\"degraded\")=1", true, true},
		{"find(/App/app.status,,\"regexp\",\"^ok$\")=1", false, true},
		{"last(/App/app.status)<>\"ok\"", true, true},
		{"change(/App/app.status)=1", true, true},
		{"length(/App/app.status)>5", true, true},
		{"length(last(/App/app.status))>5", true, true},
		{`last(/x/proc.num[,,,"a,b"])=0`, true, true},
		{"change(/x/net.if.in[eth0,bytes])=200", true, true},
		{"(last(/x/net.if.in[eth0,bytes])-100)/2=100", true, true},
		{"last(/x/missing.key)>0", false, false},
		{"last(/x/missing.key)>0 or last(/Linux/system.cpu.util)>90", true, true},
		{"last(/x/missing.key)>0 and last(/Linux/system.cpu.util)<10", false, true},
		{"not last(/Linux/agent.ping)=1", false, true},
		// Precedence as in Zabbix: not binds before =, and = after <.
		{"not 2 = 1", false, true},
		{"not 2 = 0", true, true},
		{"2 = 1 < 3", false, true},
		{"1 = 2 < 3", true, true},
		{"not last(/Linux/agent.ping)=0 and 1", true, true},
		{"between(last(/Linux/system.cpu.util),90,100)=1", true, true},
		{"in(last(/App/app.status),\"ok\",\"degraded: db slow\")=1", true, true},
		{"abs(-5)=5", true, true},
		{"last(/x/net.if.in[eth0,bytes])>1K", false, true},
		{"last(/x/net.if.in[eth0,bytes])<1K and 1h=3600", true, true},
		{"last(/x/missing.key)>{$UNKNOWN}", false, false},
	} {
		e, err := ParseExpression(c.expr)
		if err != nil {
			t.Errorf("%s: %v", c.expr, err)
			continue
		}
		got, _, ok := e.Eval(now, started, hist, macros)
		if got != c.want || ok != c.ok {
			t.Errorf("%s = %v (known %v), want %v (known %v)", c.expr, got, ok, c.want, c.ok)
		}
	}
}

func TestExpressionErrors(t *testing.T) {
	for _, s := range []string{
		"last(/h/k",
		"last()>1",
		"foo(/h/k)>1",
		"abs(/h/k)",
		"last(/h/k)>",
		"\"open",
		"{$X",
		"last(/h/k) > 1 )",
		"1 % 2",
	} {
		if _, err := ParseExpression(s); err == nil {
			t.Errorf("%q: no error", s)
		} else if !strings.HasPrefix(err.Error(), "trigger-expressie") {
			t.Errorf("%q: %v", s, err)
		}
	}
	e, err := ParseExpression("avg(/T/a.b[1,2],5m)>1 or last(/T/c)=0")
	if err != nil || len(e.Refs) != 2 || e.Refs[0] != "a.b[1,2]" || e.Refs[1] != "c" {
		t.Fatalf("refs: %v %v", e, err)
	}
}

// The "in" operator of count() takes a list of codes and ranges, so a site
// may answer 403 without an alarm ({$WEB.STATUS.OK}).
func TestCountInRanges(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	at := func(sec int) time.Time { return now.Add(-time.Duration(sec) * time.Second) }
	data := map[string][]Sample{
		"http.status[a]": {{at(1), "403"}, {at(61), "403"}, {at(121), "403"}},
		"http.status[b]": {{at(1), "500"}, {at(61), "502"}, {at(121), "301"}},
		"http.status[c]": {{at(1), "500"}, {at(61), "502"}, {at(121), "503"}},
	}
	hist := func(k string) ([]Sample, bool) { s, ok := data[k]; return s, ok }
	for _, c := range []struct {
		key, ok string
		fire    bool
	}{
		{"a", "200-399", true},
		{"a", "200-399,403", false},
		{"a", " 403 ", false},
		{"b", "200-399", false},
		{"c", "200-399", true},
		{"c", "500-599", false},
	} {
		macros := func(name, _ string) (string, bool) { return c.ok, name == "{$WEB.STATUS.OK}" }
		e, err := ParseExpression(`count(/Web/http.status[` + c.key + `],#3,"in",{$WEB.STATUS.OK})=0`)
		if err != nil {
			t.Fatal(err)
		}
		got, _, ok := e.Eval(now, now.Add(-time.Hour), hist, macros)
		if !ok || got != c.fire {
			t.Errorf("%s with %q: %v %v", c.key, c.ok, got, ok)
		}
	}
	for s, want := range map[string]bool{"200-399": true, "200-399,403": true, "200": true, "": false, "abc": false, "399-200": false, "200,": false} {
		if ValidRanges(s) != want {
			t.Errorf("ValidRanges(%q) = %v", s, !want)
		}
	}
}

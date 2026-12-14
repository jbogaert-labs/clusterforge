package haproxymon

import "testing"

func TestParse(t *testing.T) {
	lines := []string{
		"# pxname,svname,qcur,qmax,scur,smax,slim,stot,bin,bout,dreq,dresp,ereq,econ,eresp,wretr,wredis,status,weight,act,bck,chkfail,chkdown,lastchg,downtime,qlimit,pid,iid,sid,throttle,lbtot,tracked,type,rate,rate_lim,rate_max,check_status",
		"stats,FRONTEND,,,1,1,3000,1,0,0,0,0,0,,,,,OPEN,,,,,,,,,1,2,0,,,,0,1,0,1,",
		// Patroni: alleen de primary is UP; de replica's antwoorden 503.
		"primary,db-01,0,0,0,0,,0,0,0,,0,,0,0,0,0,UP,1,1,0,0,0,10,0,,1,3,1,,0,,2,0,,0,L7OK",
		"primary,db-02,0,0,0,0,,0,0,0,,0,,0,0,0,0,DOWN,1,1,0,0,0,10,0,,1,3,2,,0,,2,0,,0,L7STS",
		"primary,db-03,0,0,0,0,,0,0,0,,0,,0,0,0,0,DOWN,1,1,0,0,0,10,0,,1,3,3,,0,,2,0,,0,* L7TOUT",
		"primary,BACKEND,0,0,0,0,,0,0,0,,0,,0,0,0,0,UP,1,1,0,,0,10,0,,1,3,0,,0,,1,0,,0,",
		// Een backend die helemaal plat ligt.
		"galera,db-01,0,0,0,0,,0,0,0,,0,,0,0,0,0,DOWN,1,1,0,0,0,10,0,,1,4,1,,0,,2,0,,0,L4CON",
		"galera,db-02,0,0,0,0,,0,0,0,,0,,0,0,0,0,MAINT,1,1,0,0,0,10,0,,1,4,2,,0,,2,0,,0,",
		"galera,BACKEND,0,0,0,0,,0,0,0,,0,,0,0,0,0,DOWN,1,1,0,,0,10,0,,1,4,0,,0,,1,0,,0,",
	}
	got, ok := Parse(lines)
	if !ok || len(got) != 2 {
		t.Fatalf("%v %+v", ok, got)
	}
	if g := got[0]; g.Backend != "primary" || g.Server != "db-03" || g.Check != "L7TOUT" || g.BackendDown {
		t.Fatalf("L7TOUT: %+v", g)
	}
	if g := got[1]; g.Backend != "galera" || g.Server != "db-01" || !g.BackendDown || g.Check != "L4CON" {
		t.Fatalf("backend plat: %+v", g)
	}
	if _, ok := Parse([]string{"none"}); ok {
		t.Fatal("zonder csv")
	}
}

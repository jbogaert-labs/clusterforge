package databases

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func TestPatroniReplicaState(t *testing.T) {
	lag := func(n int64) *int64 { return &n }
	base := Server{Running: true, Active: "active", Role: protocol.DBRoleReplica, Source: &protocol.DBSource{Host: "10.0.30.11", Running: true}}
	for _, c := range []struct {
		p     protocol.DBPatroni
		state string
		ok    bool
	}{
		{protocol.DBPatroni{Role: "replica", Replication: "streaming", LagBytes: lag(1 << 20)}, "replica van 10.0.30.11", true},
		{protocol.DBPatroni{Role: "replica", Replication: "streaming", LagBytes: lag(64 << 20)}, "Patroni-replica, 64 MiB achter", false},
		{protocol.DBPatroni{Role: "sync_standby", Replication: "in archive recovery"}, "Patroni-replica, replicatie in archive recovery", false},
		{protocol.DBPatroni{Role: "leader", LagBytes: lag(64 << 20)}, "replica van 10.0.30.11", true},
	} {
		s := base
		s.Patroni = &c.p
		if state, ok := serverState(s); state != c.state || ok != c.ok {
			t.Errorf("%+v: %q %v", c.p, state, ok)
		}
	}
}

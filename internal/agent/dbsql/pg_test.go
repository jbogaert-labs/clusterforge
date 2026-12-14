package dbsql

import (
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Backlog 368: rolinstellingen uit een recept, alleen bekende sleutels.
func TestPGEnsureRoleSettings(t *testing.T) {
	sql, err := PGEnsure(protocol.DBEnsureRequest{User: "authentik", RoleSettings: map[string]string{"idle_session_timeout": "120s"}}, "")
	if err != nil || !strings.Contains(sql, `ALTER ROLE "authentik" SET idle_session_timeout = '120s';`) {
		t.Fatalf("%v\n%s", err, sql)
	}
	for _, bad := range []map[string]string{{"log_statement": "all"}, {"idle_session_timeout": "1; DROP TABLE x"}} {
		if _, err := PGEnsure(protocol.DBEnsureRequest{User: "authentik", RoleSettings: bad}, ""); err == nil {
			t.Errorf("%v aanvaard", bad)
		}
	}
	if _, err := PGTerminateIdle(10); err == nil {
		t.Error("afbreken na 10 s aanvaard")
	}
	if q, err := PGRoleIdleTimeout("authentik", 120); err != nil || !strings.Contains(q, "'120s'") || !strings.Contains(q, "NOT rolsuper") {
		t.Errorf("%v %s", err, q)
	}
}

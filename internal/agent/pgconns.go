package agent

// Verbindingen van PostgreSQL (protocol.DBPGConns, backlog 368-369). De
// agent leest de verbindingen per rol en voert op verzoek van de server één
// ingreep uit; wanneer beslist de server (internal/databases/pgconns.go).

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/Jonasz1996/clusterforge/internal/agent/dbsql"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func (a *Agent) dbPGConns(ctx context.Context, req *protocol.DBPGConnsRequest) protocol.DBResponse {
	res := protocol.DBResponse{Servers: []protocol.DBServer{}}
	if req == nil {
		res.Error = "geen actie in het verzoek"
		return res
	}
	units, err := a.dbUnits(ctx)
	if err != nil {
		res.Error = "systemctl show: " + err.Error()
		return res
	}
	u, ok := pgUnit(units)
	if !ok {
		res.Error = "geen PostgreSQL op deze node"
		return res
	}
	st := &protocol.DBPGConnsResult{Unit: u.Name, Roles: []protocol.PGRoleConn{}}
	res.PGConns = st
	if err := a.pgConnsInspect(ctx, st); err != nil {
		res.Error = dbError(err)
		return res
	}
	switch req.Action {
	case protocol.PGConnsInspect:
		return res
	case protocol.PGConnsTerminateIdle:
		q, err := dbsql.PGTerminateIdle(req.MinIdleSeconds)
		if err == nil {
			var rows [][]string
			if rows, err = a.psql(ctx, "", q); err == nil && len(rows) == 1 && len(rows[0]) == 1 {
				st.Terminated, _ = strconv.Atoi(rows[0][0])
				st.Done = fmt.Sprintf("%d idle verbindingen afgebroken (langer dan %d s idle)", st.Terminated, req.MinIdleSeconds)
			}
		}
		if err != nil {
			res.Error = dbError(err)
		}
	case protocol.PGConnsRoleTimeout:
		switch {
		case !st.Primary:
			err = errors.New("deze node is geen primary")
		case st.Version < 14:
			err = fmt.Errorf("idle_session_timeout bestaat pas vanaf PostgreSQL 14 (hier %d)", st.Version)
		}
		if err == nil {
			var q string
			if q, err = dbsql.PGRoleIdleTimeout(req.Role, req.Seconds); err == nil {
				if _, err = a.psql(ctx, "", q); err == nil {
					st.Done = fmt.Sprintf("idle_session_timeout = %ds op de rol %s", req.Seconds, req.Role)
				}
			}
		}
		if err != nil {
			res.Error = dbError(err)
		}
	default:
		res.Error = fmt.Sprintf("onbekende actie %q", req.Action)
		return res
	}
	_ = a.pgConnsInspect(ctx, st)
	return res
}

func (a *Agent) pgConnsInspect(ctx context.Context, st *protocol.DBPGConnsResult) error {
	rows, err := a.psql(ctx, "", dbsql.PGConnsInfo)
	if err != nil {
		return err
	}
	if len(rows) != 1 || len(rows[0]) < 4 {
		return errors.New("onverwacht antwoord van PostgreSQL")
	}
	st.Running = true
	st.Version, _ = strconv.Atoi(rows[0][0])
	st.Primary = rows[0][1] == "t"
	st.MaxConnections, _ = strconv.Atoi(rows[0][2])
	st.Reserved, _ = strconv.Atoi(rows[0][3])
	rows, err = a.psql(ctx, "", dbsql.PGConnsRoles)
	if err != nil {
		return err
	}
	st.Roles, st.Total = []protocol.PGRoleConn{}, 0
	for _, r := range rows {
		if len(r) < 6 {
			continue
		}
		c := protocol.PGRoleConn{Role: r[0], IdleTimeout: r[4], Superuser: r[5] == "t"}
		c.Total, _ = strconv.Atoi(r[1])
		c.Idle, _ = strconv.Atoi(r[2])
		c.OldestIdleSeconds, _ = strconv.ParseInt(r[3], 10, 64)
		st.Total += c.Total
		st.Roles = append(st.Roles, c)
	}
	return nil
}

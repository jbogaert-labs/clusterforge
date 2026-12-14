package opnsense

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// FlowExport is één stroom in één uur, met namen, voor de data-export
// (Jonas 1/12, punt 1: inzicht in data en flows, zoals Power BI).
type FlowExport struct {
	Hour      time.Time
	Firewall  string
	Action    string
	Interface string
	Dir       string
	Proto     string
	Src       string
	SrcName   string
	Dst       string
	DstName   string
	Port      int
	Rule      string
	Count     int64
}

// FlowsExport geeft de stromen van alle firewallclusters tussen from en to
// per uur, hoogstens limit rijen, oudste eerst. Interface en regel krijgen
// hun naam als die gekend is.
func (s *Service) FlowsExport(ctx context.Context, from, to time.Time, limit int) ([]FlowExport, error) {
	cs, err := s.Clusters(ctx)
	if err != nil {
		return nil, err
	}
	var out []FlowExport
	for _, c := range cs {
		ids := make([]uuid.UUID, 0, len(c.Nodes))
		for _, n := range c.Nodes {
			ids = append(ids, n.NodeID)
		}
		if len(ids) == 0 {
			continue
		}
		rows, err := s.pool.Query(ctx, `SELECT hour, action, iface, dir, proto, src, dst, port, rule, sum(count)::bigint
			FROM opnsense_flows WHERE node_id = ANY($1) AND hour >= $2 AND hour < $3
			GROUP BY hour, action, iface, dir, proto, src, dst, port, rule
			ORDER BY hour, sum(count) DESC LIMIT $4`, ids, from.Truncate(time.Hour), to, limit-len(out))
		if err != nil {
			return nil, err
		}
		var part []FlowExport
		for rows.Next() {
			f := FlowExport{Firewall: c.Name}
			if err := rows.Scan(&f.Hour, &f.Action, &f.Interface, &f.Dir, &f.Proto, &f.Src, &f.Dst, &f.Port, &f.Rule, &f.Count); err != nil {
				rows.Close()
				return nil, err
			}
			part = append(part, f)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		if len(part) == 0 {
			continue
		}
		names := s.names(ctx, c)
		rules := s.ruleNames(ctx, c)
		for i := range part {
			f := &part[i]
			f.SrcName, f.DstName = names.name(f.Src), names.name(f.Dst)
			if n := names.iface[f.Interface]; n != "" {
				f.Interface = n
			}
			if n := rules[f.Rule]; n != "" {
				f.Rule = n
			}
		}
		out = append(out, part...)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

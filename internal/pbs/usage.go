package pbs

import (
	"context"
	"time"
)

// StoreUsage is het gebruik van één datastore voor de capaciteitsplanning
// (backlog 43), met de hoogste bezetting per dag uit de geschiedenis die
// PBS zelf bijhoudt.
type StoreUsage struct {
	Server Server
	Store  string
	Total  int64
	Used   int64
	// Days is per dag (00:00 UTC) de hoogste bezetting als fractie.
	Days map[time.Time]float64
}

// Usage leest de datastores van elke PBS die ClusterForge kan lezen. Een
// PBS die niet antwoordt, slaat hij over: de volgende ronde probeert opnieuw.
func (s *Service) Usage(ctx context.Context) ([]StoreUsage, error) {
	servers, err := s.Servers(ctx)
	if err != nil {
		return nil, err
	}
	var out []StoreUsage
	for _, v := range servers {
		if v.Why != "" || !v.Online {
			continue
		}
		var list []Datastore
		if err := s.GetInto(ctx, v.NodeID, "/status/datastore-usage", nil, &list); err != nil {
			s.log.Warn("datastores van PBS lezen voor capaciteit", "pbs", v.Hostname, "err", err)
			continue
		}
		for _, d := range list {
			if d.Total <= 0 || d.Error != "" {
				continue
			}
			out = append(out, StoreUsage{Server: v, Store: d.Store, Total: d.Total, Used: d.Used, Days: dailyPeaks(d)})
		}
	}
	return out, nil
}

// dailyPeaks zet de geschiedenis van PBS (een fractie per HistoryDelta
// seconden) om in de hoogste waarde per dag.
func dailyPeaks(d Datastore) map[time.Time]float64 {
	if d.HistoryDelta <= 0 || d.HistoryStart <= 0 {
		return nil
	}
	out := map[time.Time]float64{}
	for i, v := range d.History {
		if v == nil {
			continue
		}
		day := time.Unix(d.HistoryStart+int64(i)*d.HistoryDelta, 0).UTC().Truncate(24 * time.Hour)
		if cur, ok := out[day]; !ok || *v > cur {
			out[day] = *v
		}
	}
	return out
}

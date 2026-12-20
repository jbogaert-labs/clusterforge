package monproxy

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// diskStats reads the data size and free disk space from the /metrics of
// a VictoriaMetrics (prefix vm) or VictoriaLogs (prefix vl); nil when the
// store is not set or does not answer.
func (p *Proxy) diskStats(ctx context.Context, base, prefix string) *monitor.DiskStats {
	if base == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/metrics", nil)
	if err != nil {
		return nil
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	return parseDiskStats(resp.Body, prefix)
}

// parseDiskStats sums <prefix>_data_size_bytes over its types and takes
// the lowest <prefix>_free_disk_space_bytes.
func parseDiskStats(r io.Reader, prefix string) *monitor.DiskStats {
	var st monitor.DiskStats
	found := false
	free := int64(-1)
	sc := bufio.NewScanner(io.LimitReader(r, 16<<20))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		name, rest, ok := strings.Cut(line, " ")
		if !ok || strings.HasPrefix(line, "#") {
			continue
		}
		base, _, _ := strings.Cut(name, "{")
		if i := strings.LastIndexByte(line, '}'); i >= 0 {
			rest = strings.TrimSpace(line[i+1:])
		}
		v, err := strconv.ParseFloat(strings.Fields(rest + " 0")[0], 64)
		if err != nil {
			continue
		}
		switch base {
		case prefix + "_data_size_bytes":
			st.Data += int64(v)
			found = true
		case prefix + "_free_disk_space_bytes":
			if free < 0 || int64(v) < free {
				free = int64(v)
			}
			found = true
		}
	}
	if !found {
		return nil
	}
	if free > 0 {
		st.Free = free
	}
	return &st
}

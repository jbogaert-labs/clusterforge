package monproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// maxLogAnswer is the most bytes of VictoriaLogs output one answer reads;
// a NATS message stays below the default limit of 8 MiB.
const maxLogAnswer = 6 << 20

// queryLogs runs a LogsQL query on the VictoriaLogs next to the proxy
// (/select/logsql/query, one JSON object per line).
func (p *Proxy) queryLogs(ctx context.Context, q monitor.LogQuery) monitor.LogResult {
	res := monitor.LogResult{Proxy: p.opt.Name, Rows: []map[string]string{}}
	if p.opt.LogsURL == "" {
		res.Error = "geen VictoriaLogs (CF_MON_LOGS_URL)"
		return res
	}
	if strings.TrimSpace(q.Query) == "" {
		res.Error = "lege zoekvraag"
		return res
	}
	limit := q.Limit
	if limit <= 0 || limit > monitor.MaxLogRows {
		limit = monitor.MaxLogRows
	}
	form := url.Values{"query": {q.Query}, "limit": {strconv.Itoa(limit)}}
	if !q.Start.IsZero() {
		form.Set("start", q.Start.UTC().Format(time.RFC3339))
	}
	if !q.End.IsZero() {
		form.Set("end", q.End.UTC().Format(time.RFC3339))
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(c, http.MethodPost, p.opt.LogsURL+"/select/logsql/query", strings.NewReader(form.Encode()))
	if err != nil {
		res.Error = err.Error()
		return res
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.logsHTTP.Do(req)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer func() { _ = resp.Body.Close() }()
	body := io.LimitReader(resp.Body, maxLogAnswer)
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(body, 512))
		res.Error = fmt.Sprintf("VictoriaLogs: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
		return res
	}
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	read := 0
	for sc.Scan() {
		line := sc.Bytes()
		read += len(line) + 1
		if len(line) == 0 {
			continue
		}
		var row map[string]string
		if err := json.Unmarshal(line, &row); err != nil {
			continue
		}
		if len(res.Rows) >= limit {
			res.Truncated = true
			break
		}
		res.Rows = append(res.Rows, row)
	}
	if read >= maxLogAnswer {
		res.Truncated = true
	}
	return res
}

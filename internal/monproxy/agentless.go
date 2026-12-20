package monproxy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/netcheck"
)

// Agentless checks (step 18 of the monitoring plan): DNS, NTP, HTTP agent
// items and web scenarios, read by the proxy as Zabbix reads them without
// an agent.
//
// DNS and NTP live in package netcheck, which the agent uses too.

// --- DNS and NTP ---------------------------------------------------------------

func dnsCheck(ctx context.Context, name string, param func(int) string, _ string, to time.Duration) (string, error) {
	return netcheck.DNS(ctx, name, param, to)
}

func udpService(ctx context.Context, name string, param func(int) string, address string, to time.Duration) (string, error) {
	return netcheck.UDPService(ctx, name, param, address, to)
}

// --- HTTP agent items -------------------------------------------------------------

// httpRequest is the part of the item parameters an HTTP agent item and a
// web scenario step use, named as in the Zabbix export.
type httpRequest struct {
	URL            string
	Method         string
	Headers        map[string]string
	Query          [][2]string
	Body           string
	StatusCodes    string
	FollowRedirect bool
	Retrieve       string // BODY, HEADERS, BOTH
	Required       string
	Timeout        time.Duration
}

func str(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// pairs reads [{name, value}] as Zabbix exports headers, query fields and
// variables; a plain object works too.
func pairs(v any) [][2]string {
	var out [][2]string
	switch x := v.(type) {
	case []any:
		for _, e := range x {
			if m, ok := e.(map[string]any); ok {
				out = append(out, [2]string{str(m, "name"), str(m, "value")})
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if s, ok := x[k].(string); ok {
				out = append(out, [2]string{k, s})
			}
		}
	}
	return out
}

func requestFrom(m map[string]any, to time.Duration) httpRequest {
	r := httpRequest{URL: str(m, "url"), Method: strings.ToUpper(orDefault(str(m, "request_method"), "GET")),
		Headers: map[string]string{}, Body: str(m, "posts"), StatusCodes: orDefault(str(m, "status_codes"), "200"),
		FollowRedirect: str(m, "follow_redirects") != "NO", Retrieve: strings.ToUpper(orDefault(str(m, "retrieve_mode"), "BODY")),
		Required: str(m, "required"), Timeout: to}
	for _, h := range pairs(m["headers"]) {
		r.Headers[h[0]] = h[1]
	}
	r.Query = pairs(m["query_fields"])
	if t := str(m, "timeout"); t != "" {
		if d, err := zbxDuration(t); err == nil && d > 0 && d <= 60*time.Second {
			r.Timeout = d
		}
	}
	return r
}

// zbxDuration reads 15s, 1m or a plain number of seconds.
func zbxDuration(s string) (time.Duration, error) {
	if n, err := strconv.Atoi(s); err == nil {
		return time.Duration(n) * time.Second, nil
	}
	return time.ParseDuration(s)
}

// statusOK checks a status code against "200,201,300-399"; empty allows all.
func statusOK(code int, list string) bool {
	if strings.TrimSpace(list) == "" {
		return true
	}
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if a, b, ok := strings.Cut(part, "-"); ok {
			lo, e1 := strconv.Atoi(a)
			hi, e2 := strconv.Atoi(b)
			if e1 == nil && e2 == nil && code >= lo && code <= hi {
				return true
			}
		} else if n, err := strconv.Atoi(part); err == nil && n == code {
			return true
		}
	}
	return false
}

type httpResult struct {
	code    int
	body    []byte
	headers http.Header
	took    time.Duration
}

func doHTTP(ctx context.Context, r httpRequest, address string) (httpResult, error) {
	raw := strings.ReplaceAll(r.URL, "{HOST.CONN}", address)
	raw = strings.ReplaceAll(raw, "{HOST.IP}", address)
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return httpResult{}, fmt.Errorf("ongeldige URL %q", r.URL)
	}
	if len(r.Query) > 0 {
		q := u.Query()
		for _, kv := range r.Query {
			q.Add(kv[0], kv[1])
		}
		u.RawQuery = q.Encode()
	}
	c := &http.Client{Timeout: r.Timeout, CheckRedirect: func(_ *http.Request, via []*http.Request) error {
		if !r.FollowRedirect {
			return http.ErrUseLastResponse
		}
		if len(via) >= 10 {
			return errors.New("te veel omleidingen")
		}
		return nil
	}}
	var body io.Reader
	if r.Body != "" {
		body = strings.NewReader(r.Body)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, u.String(), body)
	if err != nil {
		return httpResult{}, err
	}
	req.Header.Set("User-Agent", "ClusterForge-monitor")
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return httpResult{}, shortNetErr(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	return httpResult{code: resp.StatusCode, body: b, headers: resp.Header, took: time.Since(start)}, nil
}

// httpAgent reads an HTTP agent item: the body, the headers or both, as
// the item asks.
func httpAgent(ctx context.Context, params map[string]any, address string, to time.Duration) (string, error) {
	r := requestFrom(params, to)
	res, err := doHTTP(ctx, r, address)
	if err != nil {
		return "", err
	}
	if !statusOK(res.code, r.StatusCodes) {
		return "", fmt.Errorf("antwoord %d, verwacht %s", res.code, r.StatusCodes)
	}
	var hdr strings.Builder
	if r.Retrieve != "BODY" {
		keys := make([]string, 0, len(res.headers))
		for k := range res.headers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&hdr, "%s: %s\r\n", k, strings.Join(res.headers[k], ", "))
		}
	}
	switch r.Retrieve {
	case "HEADERS":
		return hdr.String(), nil
	case "BOTH":
		return hdr.String() + "\r\n" + string(res.body), nil
	}
	return string(res.body), nil
}

// --- web scenarios ---------------------------------------------------------------

// runScenario runs the steps of a web scenario in order with one cookie
// jar, stops at the first failing step, and gives the result as JSON
// (monitor.ScenarioResult); the server turns it into the web.test.* items.
func runScenario(ctx context.Context, params map[string]any, address string, to time.Duration) (string, error) {
	sc, ok := params["scenario"].(map[string]any)
	if !ok {
		return "", errors.New("webscenario zonder stappen")
	}
	steps, _ := sc["steps"].([]any)
	if len(steps) == 0 {
		return "", errors.New("webscenario zonder stappen")
	}
	vars := map[string]string{}
	for _, kv := range pairs(sc["variables"]) {
		vars[kv[0]] = kv[1]
	}
	common := map[string]string{}
	for _, kv := range pairs(sc["headers"]) {
		common[kv[0]] = kv[1]
	}
	attempts := intParam(str(sc, "attempts"), 1, 1, 10)
	res := monitor.ScenarioResult{Steps: []monitor.ScenarioStep{}}
	var bytesIn int64
	var total time.Duration
	for i, raw := range steps {
		m, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		fill := func(s string) string {
			for k, v := range vars {
				s = strings.ReplaceAll(s, k, v)
			}
			return s
		}
		st := monitor.ScenarioStep{Name: orDefault(str(m, "name"), "stap "+strconv.Itoa(i+1))}
		req := requestFrom(m, to)
		req.URL = fill(req.URL)
		req.Body = fill(req.Body)
		req.Required = fill(req.Required)
		for k, v := range common {
			if _, set := req.Headers[k]; !set {
				req.Headers[k] = v
			}
		}
		for k, v := range req.Headers {
			req.Headers[k] = fill(v)
		}
		for j := range req.Query {
			req.Query[j][1] = fill(req.Query[j][1])
		}
		var out httpResult
		var err error
		for a := 0; a < attempts; a++ {
			if out, err = doHTTP(ctx, req, address); err == nil {
				break
			}
		}
		if err != nil {
			st.Error = err.Error()
		} else {
			st.Code, st.Seconds = out.code, out.took.Seconds()
			bytesIn += int64(len(out.body))
			total += out.took
			if out.took > 0 {
				st.Speed = float64(len(out.body)) / out.took.Seconds()
			}
			switch {
			case !statusOK(out.code, req.StatusCodes):
				st.Error = fmt.Sprintf("antwoord %d, verwacht %s", out.code, req.StatusCodes)
			case req.Required != "":
				re, rerr := regexp.Compile(req.Required)
				if rerr != nil {
					st.Error = "ongeldige reguliere expressie in vereiste tekst"
				} else if !re.Match(out.body) {
					st.Error = "vereiste tekst niet gevonden"
				}
			}
			// Variables taken from this answer for the next steps:
			// {name: "regex:<expression>"} takes the first group.
			for _, kv := range pairs(m["variables"]) {
				if expr, ok := strings.CutPrefix(kv[1], "regex:"); ok {
					if re, err := regexp.Compile(expr); err == nil {
						if g := re.FindSubmatch(out.body); len(g) > 1 {
							vars[kv[0]] = string(g[1])
						}
					}
				} else {
					vars[kv[0]] = fill(kv[1])
				}
			}
		}
		res.Steps = append(res.Steps, st)
		if st.Error != "" {
			res.Fail = i + 1
			res.Error = st.Name + ": " + st.Error
			break
		}
	}
	if total > 0 {
		res.Speed = float64(bytesIn) / total.Seconds()
	}
	b, err := json.Marshal(res)
	return string(b), err
}

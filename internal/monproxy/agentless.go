package monproxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/cookiejar"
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
	PostType       string // RAW, JSON or XML: the content type of the body
	StatusCodes    string
	FollowRedirect bool
	Retrieve       string // BODY, HEADERS, BOTH
	Required       string
	Timeout        time.Duration
	httpOptions
}

// httpOptions is how the requests of an item or a scenario reach their
// server: signed in or not, through which proxy, and how far the
// certificate of the server is checked.
type httpOptions struct {
	Auth httpAuth
	// Proxy is [scheme://][user[:password]@]host[:port]; without one the
	// request follows the environment of the monitoring proxy.
	Proxy string
	// VerifyPeer asks a certificate from an authority the monitoring proxy
	// trusts, VerifyHost one for the name in the address. An item checks
	// both unless it says NO, which is what an import writes for an item
	// that did not ask for the check in Zabbix.
	VerifyPeer bool
	VerifyHost bool
}

func optionsFrom(m map[string]any) httpOptions {
	return httpOptions{
		Auth:       httpAuth{Kind: authKind(str(m, "authtype")), User: str(m, "username"), Password: str(m, "password")},
		Proxy:      strings.TrimSpace(str(m, "http_proxy")),
		VerifyPeer: !strings.EqualFold(str(m, "verify_peer"), "NO"),
		VerifyHost: !strings.EqualFold(str(m, "verify_host"), "NO"),
	}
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
		Headers: map[string]string{}, Body: str(m, "posts"), PostType: strings.ToUpper(str(m, "post_type")), StatusCodes: "200",
		FollowRedirect: str(m, "follow_redirects") != "NO", Retrieve: strings.ToUpper(orDefault(str(m, "retrieve_mode"), "BODY")),
		Required: str(m, "required"), Timeout: to, httpOptions: optionsFrom(m)}
	// Without a list the answer has to be 200; an empty list takes any.
	if v, ok := m["status_codes"].(string); ok {
		r.StatusCodes = v
	}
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
			lo, e1 := strconv.Atoi(strings.TrimSpace(a))
			hi, e2 := strconv.Atoi(strings.TrimSpace(b))
			if e1 == nil && e2 == nil && code >= lo && code <= hi {
				return true
			}
		} else if n, err := strconv.Atoi(part); err == nil && n == code {
			return true
		}
	}
	return false
}

// contentType is the type a body goes out with when the item gives it no
// Content-Type header: what the item says its body is, else what the body
// looks like, else a form, which is what curl sends for Zabbix.
func contentType(postType, body string) string {
	switch postType {
	case "JSON":
		return "application/json"
	case "XML":
		return "application/xml"
	case "FORM":
		return "application/x-www-form-urlencoded"
	}
	switch b := strings.TrimLeft(body, " \t\r\n"); {
	case strings.HasPrefix(b, "{"), strings.HasPrefix(b, "["):
		return "application/json"
	case strings.HasPrefix(b, "<"):
		return "application/xml"
	}
	return "application/x-www-form-urlencoded"
}

// httpSession is what the requests of one check share: the cookies of the
// site, which a redirect and the next step of a scenario send back as a
// browser does.
type httpSession struct {
	jar http.CookieJar
}

func newHTTPSession() *httpSession {
	jar, _ := cookiejar.New(nil)
	return &httpSession{jar: jar}
}

// errProxy is the error of an HTTP proxy that cannot be used. Like errURL
// it never holds the address: a password can be part of it.
var errProxy = errors.New("ongeldige HTTP-proxy; geef [http://][gebruiker:wachtwoord@]host[:poort]")

// proxyURL reads the HTTP proxy of an item as curl does: http without a
// scheme and port 1080 without a port.
func proxyURL(raw string) (*url.URL, error) {
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil, errProxy
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("een HTTP-proxy van de soort %s kan de monitoringproxy niet gebruiken", u.Scheme)
	}
	if u.Port() == "" {
		u.Host = net.JoinHostPort(u.Hostname(), "1080")
	}
	return u, nil
}

// tlsRoots are the authorities a certificate may come from; nil stands for
// those of the system. A variable only so a test can name its own.
var tlsRoots *x509.CertPool

// verifyTLS gives how the certificate of the server is checked, or nil for
// the check Go does itself: an authority the proxy trusts and the name in
// the address. address is the host of the item when that is an IP
// address, which a connection does not name.
func verifyTLS(peer, host bool, address string) *tls.Config {
	if peer && host {
		return nil
	}
	// The check below replaces the one of Go, which cannot do one half.
	conf := &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12} //nolint:gosec // what the item asks; see VerifyConnection
	if !peer && !host {
		return conf
	}
	conf.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("de server gaf geen certificaat")
		}
		leaf := cs.PeerCertificates[0]
		if host {
			return leaf.VerifyHostname(orDefault(cs.ServerName, address))
		}
		opts := x509.VerifyOptions{Roots: tlsRoots, Intermediates: x509.NewCertPool()}
		for _, c := range cs.PeerCertificates[1:] {
			opts.Intermediates.AddCert(c)
		}
		_, err := leaf.Verify(opts)
		return err
	}
	return conf
}

// transport gives what carries the request, and what to call when the
// check is over. A request that asks nothing special shares the
// connections of the monitoring proxy; a proxy, a looser check of the
// certificate and NTLM, which signs a connection in, get their own.
func (o httpOptions) transport(u *url.URL) (http.RoundTripper, func(), error) {
	if err := o.Auth.check(); err != nil {
		return nil, nil, err
	}
	rt := http.DefaultTransport
	done := func() {}
	address := ""
	if net.ParseIP(u.Hostname()) != nil {
		address = u.Hostname()
	}
	conf := verifyTLS(o.VerifyPeer, o.VerifyHost, address)
	if o.Proxy != "" || conf != nil || o.Auth.Kind == "NTLM" {
		tr := &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSClientConfig:       conf,
			TLSHandshakeTimeout:   10 * time.Second,
			ExpectContinueTimeout: time.Second,
			MaxIdleConnsPerHost:   2,
			// HTTP/2 only where nothing stands in its way: NTLM signs one
			// HTTP/1.1 connection in.
			ForceAttemptHTTP2: o.Auth.Kind != "NTLM",
		}
		if o.Proxy != "" {
			u, err := proxyURL(o.Proxy)
			if err != nil {
				return nil, nil, err
			}
			tr.Proxy = http.ProxyURL(u)
		}
		rt, done = tr, tr.CloseIdleConnections
	}
	if o.Auth.Kind != "" {
		rt = &authTransport{next: rt, auth: o.Auth, origin: u.Scheme + "://" + u.Host}
	}
	return rt, done, nil
}

type httpResult struct {
	code    int
	body    []byte
	headers http.Header
	took    time.Duration
}

func (s *httpSession) do(ctx context.Context, r httpRequest, address string) (httpResult, error) {
	raw := strings.ReplaceAll(r.URL, "{HOST.CONN}", address)
	raw = strings.ReplaceAll(raw, "{HOST.IP}", address)
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return httpResult{}, errURL
	}
	if len(r.Query) > 0 {
		q := u.Query()
		for _, kv := range r.Query {
			q.Add(kv[0], kv[1])
		}
		u.RawQuery = q.Encode()
	}
	rt, done, err := r.transport(u)
	if err != nil {
		return httpResult{}, err
	}
	defer done()
	c := &http.Client{Timeout: r.Timeout, Transport: rt, Jar: s.jar, CheckRedirect: func(_ *http.Request, via []*http.Request) error {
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
		return httpResult{}, shortNetErr(err)
	}
	req.Header.Set("User-Agent", "ClusterForge-monitor")
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	if r.Body != "" && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", contentType(r.PostType, r.Body))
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
// the item asks, as text or as JSON.
func httpAgent(ctx context.Context, params map[string]any, address string, to time.Duration) (string, error) {
	r := requestFrom(params, to)
	res, err := newHTTPSession().do(ctx, r, address)
	if err != nil {
		return "", err
	}
	if !statusOK(res.code, r.StatusCodes) {
		return "", fmt.Errorf("antwoord %d, verwacht %s", res.code, r.StatusCodes)
	}
	if strings.EqualFold(str(params, "output_format"), "JSON") {
		return httpJSON(r.Retrieve, res)
	}
	return res.text(r.Retrieve), nil
}

// headerNames gives the names of the headers of an answer in order.
func (res httpResult) headerNames() []string {
	keys := make([]string, 0, len(res.headers))
	for k := range res.headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// text gives the part of an answer an item or a step asks: the body, the
// headers or both.
func (res httpResult) text(retrieve string) string {
	if retrieve != "HEADERS" && retrieve != "BOTH" {
		return string(res.body)
	}
	var hdr strings.Builder
	for _, k := range res.headerNames() {
		fmt.Fprintf(&hdr, "%s: %s\r\n", k, strings.Join(res.headers[k], ", "))
	}
	if retrieve == "HEADERS" {
		return hdr.String()
	}
	return hdr.String() + "\r\n" + string(res.body)
}

// httpJSON gives the answer as Zabbix does for "convert to JSON": the
// headers by name under header, and under body the JSON of an answer that
// says it is JSON, else the text.
func httpJSON(retrieve string, res httpResult) (string, error) {
	out := map[string]any{}
	if retrieve != "BODY" {
		hdr := map[string]string{}
		for _, k := range res.headerNames() {
			hdr[k] = strings.Join(res.headers[k], ", ")
		}
		out["header"] = hdr
	}
	if retrieve != "HEADERS" {
		var body any = string(res.body)
		if mt, _, _ := mime.ParseMediaType(res.headers.Get("Content-Type")); mt == "application/json" && json.Valid(res.body) {
			body = json.RawMessage(res.body)
		}
		out["body"] = body
	}
	b, err := json.Marshal(out)
	return string(b), err
}

// --- web scenarios ---------------------------------------------------------------

// runScenario runs the steps of a web scenario in order with one cookie
// jar, stops at the first failing step, and gives the result as JSON
// (monitor.ScenarioResult); the server turns it into the web.test.* items.
// How the scenario signs in and reaches its site stands next to the
// scenario in the parameters, under the names of an HTTP agent item.
func runScenario(ctx context.Context, params map[string]any, address string, to time.Duration) (string, error) {
	session, options := newHTTPSession(), optionsFrom(params)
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
		req.httpOptions = options
		req.URL = fill(req.URL)
		req.Body = fill(req.Body)
		// The fields of a form, each encoded after its variables are
		// filled in: a value may hold a character that separates fields.
		if fields := pairs(m["post_fields"]); len(fields) > 0 && req.Body == "" {
			form := make([]string, 0, len(fields))
			for _, kv := range fields {
				form = append(form, url.QueryEscape(fill(kv[0]))+"="+url.QueryEscape(fill(kv[1])))
			}
			req.Body, req.PostType = strings.Join(form, "&"), "FORM"
		}
		// A step has no method of its own: one with a body posts it.
		if req.Body != "" && str(m, "request_method") == "" {
			req.Method = http.MethodPost
		}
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
			if out, err = session.do(ctx, req, address); err == nil {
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
				} else if !re.MatchString(out.text(req.Retrieve)) {
					st.Error = "vereiste tekst niet gevonden"
				}
			}
			// Variables taken from this answer for the next steps:
			// {name: "regex:<expression>"} takes the first group.
			for _, kv := range pairs(m["variables"]) {
				if expr, ok := strings.CutPrefix(kv[1], "regex:"); ok {
					if re, err := regexp.Compile(expr); err == nil {
						if g := re.FindStringSubmatch(out.text(req.Retrieve)); len(g) > 1 {
							vars[kv[0]] = g[1]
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

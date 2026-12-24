package monproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// JMX items: the proxy reads MBean attributes of a Java application
// through a Jolokia agent (JMX over HTTP), with the keys of Zabbix:
//
//	jmx[object,attribute]           one attribute; Attr.key reads a field of a composite value
//	jmx.discovery[beans|attributes,<pattern>]  low-level discovery
//	jmx.get[beans|attributes,<pattern>]        the same data as JSON
//
// Zabbix talks RMI through its Java gateway; ClusterForge has no Java, so
// the application needs the Jolokia agent (-javaagent:jolokia-agent.jar).
// The endpoint of the item (params.jmx_endpoint) is used when it is an
// http(s) URL; otherwise {$JMX.JOLOKIA.URL} from the host, or
// http://<host address>:8778/jolokia. User and password come from
// params.username and params.password.

const jolokiaDefaultPort = "8778"

type jolokiaResponse struct {
	Status int             `json:"status"`
	Value  json.RawMessage `json:"value"`
	Error  string          `json:"error"`
}

func jolokiaURL(req monitor.CheckRequest) (string, error) {
	ep := strings.TrimSpace(str(req.Params, "jmx_endpoint"))
	if !strings.HasPrefix(ep, "http://") && !strings.HasPrefix(ep, "https://") {
		ep = strings.TrimSpace(str(req.Params, "jolokia_url"))
	}
	if ep == "" {
		if req.Address == "" {
			return "", errors.New("jmx: geen adres en geen Jolokia-URL")
		}
		ep = "http://" + net.JoinHostPort(req.Address, jolokiaDefaultPort) + "/jolokia"
	}
	ep = strings.ReplaceAll(ep, "{HOST.CONN}", req.Address)
	u, err := url.Parse(ep)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("jmx: ongeldige Jolokia-URL")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// jolokia posts one request and gives its value.
func jolokia(ctx context.Context, req monitor.CheckRequest, body map[string]any, to time.Duration) (json.RawMessage, error) {
	u, err := jolokiaURL(req)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(body)
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return nil, shortNetErr(err)
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("User-Agent", "ClusterForge-monitor")
	if user := str(req.Params, "username"); user != "" {
		hr.SetBasicAuth(user, str(req.Params, "password"))
	}
	resp, err := (&http.Client{Timeout: to}).Do(hr)
	if err != nil {
		return nil, shortNetErr(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("jmx: Jolokia antwoordt %d", resp.StatusCode)
	}
	var jr jolokiaResponse
	if err := json.Unmarshal(raw, &jr); err != nil {
		return nil, fmt.Errorf("jmx: geen Jolokia-antwoord: %w", err)
	}
	if jr.Status != http.StatusOK {
		return nil, fmt.Errorf("jmx: %s", cmpOr(jr.Error, strconv.Itoa(jr.Status)))
	}
	return jr.Value, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// splitAttribute splits Attr.field.sub into the attribute and the path in
// a composite value; \. is a dot in a name.
func splitAttribute(s string) (string, string) {
	var parts []string
	var cur strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '\\' && i+1 < len(s) && s[i+1] == '.':
			cur.WriteByte('.')
			i++
		case s[i] == '.':
			parts = append(parts, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(s[i])
		}
	}
	parts = append(parts, cur.String())
	return parts[0], strings.Join(parts[1:], "/")
}

func jmxCheck(ctx context.Context, name string, param func(int) string, req monitor.CheckRequest, to time.Duration) (string, error) {
	switch name {
	case "jmx":
		obj, attr := param(0), param(1)
		if obj == "" || attr == "" {
			return "", errors.New("jmx: geef object en attribuut")
		}
		a, path := splitAttribute(attr)
		body := map[string]any{"type": "read", "mbean": obj, "attribute": a}
		if path != "" {
			body["path"] = path
		}
		v, err := jolokia(ctx, req, body, to)
		if err != nil {
			return "", err
		}
		return jsonScalar(v), nil
	case "jmx.discovery", "jmx.get":
		mode := cmpOr(param(0), "beans")
		pattern := cmpOr(param(1), "*:*")
		rows, err := jmxDiscover(ctx, req, mode, pattern, to)
		if err != nil {
			return "", err
		}
		if name == "jmx.discovery" {
			for i, r := range rows {
				m := make(map[string]any, len(r))
				for k, v := range r {
					m["{#"+k+"}"] = v
				}
				rows[i] = m
			}
		}
		b, err := json.Marshal(rows)
		return string(b), err
	}
	return "", fmt.Errorf("%w: %s", errUnsupported, name)
}

// jsonScalar gives a JSON value as Zabbix shows it: strings without
// quotes, the rest as JSON.
func jsonScalar(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	return strings.TrimSpace(string(v))
}

var beanProp = regexp.MustCompile(`([^,=:]+)=([^,]*)`)

// jmxDiscover lists the beans matching a pattern, or their attributes,
// with the field names of the JMX discovery of Zabbix.
func jmxDiscover(ctx context.Context, req monitor.CheckRequest, mode, pattern string, to time.Duration) ([]map[string]any, error) {
	v, err := jolokia(ctx, req, map[string]any{"type": "search", "mbean": pattern}, to)
	if err != nil {
		return nil, err
	}
	var beans []string
	if err := json.Unmarshal(v, &beans); err != nil {
		return nil, fmt.Errorf("jmx: zoekresultaat: %w", err)
	}
	sort.Strings(beans)
	if len(beans) > 500 {
		beans = beans[:500]
	}
	out := []map[string]any{}
	switch mode {
	case "beans":
		for _, b := range beans {
			domain, props, _ := strings.Cut(b, ":")
			row := map[string]any{"JMXOBJ": b, "JMXDOMAIN": domain}
			for _, m := range beanProp.FindAllStringSubmatch(props, -1) {
				row[strings.ToUpper(strings.TrimSpace(m[1]))] = m[2]
			}
			out = append(out, row)
		}
	case "attributes":
		for _, b := range beans {
			raw, err := jolokia(ctx, req, map[string]any{"type": "read", "mbean": b}, to)
			if err != nil {
				continue
			}
			var attrs map[string]json.RawMessage
			if json.Unmarshal(raw, &attrs) != nil {
				continue
			}
			names := make([]string, 0, len(attrs))
			for k := range attrs {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, a := range names {
				val := attrs[a]
				typ := "java.lang.String"
				var x any
				_ = json.Unmarshal(val, &x)
				switch x.(type) {
				case float64:
					typ = "java.lang.Number"
				case bool:
					typ = "java.lang.Boolean"
				case map[string]any:
					typ = "javax.management.openmbean.CompositeData"
				case nil:
					typ = "null"
				}
				out = append(out, map[string]any{"JMXOBJ": b, "JMXATTR": a, "JMXTYPE": typ,
					"JMXVALUE": jsonScalar(val), "JMXDESC": b + "," + a})
				if len(out) >= 2000 {
					return out, nil
				}
			}
		}
	default:
		return nil, fmt.Errorf("jmx: modus %q onbekend (beans of attributes)", mode)
	}
	return out, nil
}

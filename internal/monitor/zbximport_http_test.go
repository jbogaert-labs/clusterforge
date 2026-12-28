package monitor

import (
	"reflect"
	"strings"
	"testing"
)

// How items, discovery rules and web scenarios sign in and reach their
// server, as Zabbix exports it.
const signInExport = `zabbix_export:
  version: '7.0'
  templates:
    - template: 'Appliance by HTTP'
      name: 'Appliance by HTTP'
      items:
        - name: Plain
          type: HTTP_AGENT
          key: app.plain
          url: 'https://{HOST.CONN}/api'
        - name: Digest
          type: HTTP_AGENT
          key: app.digest
          url: 'https://{HOST.CONN}/api'
          authtype: DIGEST
          username: '{$APP.USER}'
          password: '{$APP.PASSWORD}'
          http_proxy: '{$APP.PROXY}'
          verify_peer: 'YES'
          verify_host: 'YES'
          output_format: JSON
          post_type: JSON
          posts: '{"q": 1}'
          request_method: POST
          status_codes: ''
        - name: NTLM
          type: HTTP_AGENT
          key: app.ntlm
          url: 'https://{HOST.CONN}/api'
          authtype: NTLM
          username: 'LAB\monitor'
          password: secret
          status_codes: '200,401'
        - name: Kerberos
          type: HTTP_AGENT
          key: app.kerberos
          url: 'https://{HOST.CONN}/api'
          authtype: KERBEROS
          username: monitor
          password: secret
        - name: Client certificate
          type: HTTP_AGENT
          key: app.cert
          url: 'https://{HOST.CONN}/api'
          ssl_cert_file: monitor.crt
          ssl_key_file: monitor.key
        - name: Uptime
          key: system.uptime
      discovery_rules:
        - name: Volumes
          type: HTTP_AGENT
          key: app.volumes.discovery
          url: 'https://{HOST.CONN}/api/volumes'
          authtype: BASIC
          username: '{$APP.USER}'
          password: '{$APP.PASSWORD}'
          headers:
            - name: Accept
              value: application/json
          query_fields:
            - name: limit
              value: '100'
          status_codes: '200,404'
          item_prototypes:
            - name: 'Volume {#NAME}'
              type: DEPENDENT
              key: 'app.volume[{#NAME}]'
              master_item: { key: app.plain }
        - name: Beans
          type: JMX
          key: 'jmx.discovery[beans,"java.lang:type=GarbageCollector,name=*"]'
          jmx_endpoint: 'service:jmx:rmi:///jndi/rmi://{HOST.CONN}:{HOST.PORT}/jmxrmi'
          username: '{$JMX.USER}'
          password: '{$JMX.PASSWORD}'
        - name: Sites
          type: SCRIPT
          key: app.sites.discovery
          params: 'return "[]";'
          parameters:
            - name: token
              value: '{$APP.TOKEN}'
        - name: Disks
          type: DEPENDENT
          key: app.disks.discovery
          master_item: { key: app.plain }
      httptests:
        - name: Console
          agent: 'Mozilla/5.0 (monitor)'
          authentication: NTLM
          http_user: 'LAB\monitor'
          http_password: secret
          http_proxy: 'proxy.example.com:3128'
          verify_peer: 'YES'
          steps:
            - name: Sign in
              url: 'https://{HOST.CONN}/login'
              posts:
                - name: user
                  value: 'a&b'
                - name: token
                  value: '{token}'
            - name: Raw
              url: 'https://{HOST.CONN}/raw'
              posts: 'a=1&b=2'
        - name: Front page
          headers:
            - name: user-agent
              value: own
          agent: Zabbix
          steps:
            - name: Home
              url: 'https://{HOST.CONN}/'
`

func TestImportSignIn(t *testing.T) {
	x, err := parseExport(signInExport)
	if err != nil {
		t.Fatal(err)
	}
	plans := planImport(x)
	if len(plans) != 1 || len(plans[0].report.Skipped) != 0 {
		t.Fatalf("plans: %+v", plans)
	}
	p := plans[0]
	items := map[string]ItemInput{}
	for _, it := range p.items {
		items[it.Key] = it
	}
	// Zabbix checks the certificate only where the item asks, and takes
	// 200 unless the item names its codes; an empty list takes any.
	if got, want := items["app.plain"].Params, map[string]any{"url": "https://{HOST.CONN}/api", "verify_peer": "NO", "verify_host": "NO"}; !reflect.DeepEqual(got, want) {
		t.Errorf("plain item: %v", got)
	}
	if got, want := items["app.digest"].Params, map[string]any{"url": "https://{HOST.CONN}/api", "authtype": "DIGEST", "username": "{$APP.USER}",
		"password": "{$APP.PASSWORD}", "http_proxy": "{$APP.PROXY}", "verify_peer": "YES", "verify_host": "YES", "output_format": "JSON",
		"post_type": "JSON", "posts": `{"q": 1}`, "request_method": "POST", "status_codes": ""}; !reflect.DeepEqual(got, want) {
		t.Errorf("digest item: %v", got)
	}
	if got := items["app.ntlm"].Params; got["authtype"] != "NTLM" || got["username"] != `LAB\monitor` || got["status_codes"] != "200,401" {
		t.Errorf("ntlm item: %v", got)
	}
	if got := items["system.uptime"].Params; len(got) != 0 {
		t.Errorf("an agent item with parameters: %v", got)
	}

	// A discovery rule signs in and asks as an item does.
	rules := map[string]DiscoveryRuleInput{}
	for _, r := range p.rules {
		rules[r.Key] = r
	}
	if got, want := rules["app.volumes.discovery"].Params, map[string]any{"url": "https://{HOST.CONN}/api/volumes", "authtype": "BASIC",
		"username": "{$APP.USER}", "password": "{$APP.PASSWORD}", "status_codes": "200,404", "verify_peer": "NO", "verify_host": "NO",
		"headers":      []any{map[string]any{"name": "Accept", "value": "application/json"}},
		"query_fields": []any{map[string]any{"name": "limit", "value": "100"}}}; !reflect.DeepEqual(got, want) {
		t.Errorf("http rule: %v", got)
	}
	if got, want := rules[`jmx.discovery[beans,"java.lang:type=GarbageCollector,name=*"]`].Params, map[string]any{
		"jmx_endpoint": "service:jmx:rmi:///jndi/rmi://{HOST.CONN}:{HOST.PORT}/jmxrmi", "username": "{$JMX.USER}", "password": "{$JMX.PASSWORD}"}; !reflect.DeepEqual(got, want) {
		t.Errorf("jmx rule: %v", got)
	}
	if got, want := rules["app.sites.discovery"].Params, map[string]any{"params": `return "[]";`, "param.token": "{$APP.TOKEN}"}; !reflect.DeepEqual(got, want) {
		t.Errorf("script rule: %v", got)
	}
	if got := rules["app.disks.discovery"].Params; len(got) != 0 {
		t.Errorf("a dependent rule with parameters: %v", got)
	}

	// A scenario keeps how it signs in next to its steps, and the fields
	// of a form apart, for the proxy to encode.
	console := items["web.scenario[Console]"]
	sc, _ := console.Params["scenario"].(map[string]any)
	steps, _ := sc["steps"].([]any)
	if len(steps) != 2 {
		t.Fatalf("scenario: %v", console.Params)
	}
	signIn, raw := steps[0].(map[string]any), steps[1].(map[string]any)
	if want := []any{map[string]any{"name": "user", "value": "a&b"}, map[string]any{"name": "token", "value": "{token}"}}; !reflect.DeepEqual(signIn["post_fields"], want) || signIn["posts"] != nil {
		t.Errorf("form step: %v", signIn)
	}
	if raw["posts"] != "a=1&b=2" || raw["post_fields"] != nil {
		t.Errorf("raw step: %v", raw)
	}
	rest := map[string]any{}
	for k, v := range console.Params {
		if k != "scenario" {
			rest[k] = v
		}
	}
	if want := map[string]any{"authtype": "NTLM", "username": `LAB\monitor`, "password": "secret", "http_proxy": "proxy.example.com:3128",
		"verify_peer": "YES", "verify_host": "NO"}; !reflect.DeepEqual(rest, want) {
		t.Errorf("scenario sign-in: %v", rest)
	}
	if want := []any{map[string]any{"name": "User-Agent", "value": "Mozilla/5.0 (monitor)"}}; !reflect.DeepEqual(sc["headers"], want) {
		t.Errorf("scenario headers: %v", sc["headers"])
	}
	// A header of the scenario wins over the name it gives itself.
	front, _ := items["web.scenario[Front page]"].Params["scenario"].(map[string]any)
	if want := []any{map[string]any{"name": "user-agent", "value": "own"}}; !reflect.DeepEqual(front["headers"], want) {
		t.Errorf("own user agent: %v", front["headers"])
	}
	// The password of a scenario is kept as one.
	if got := (Item{Params: console.Params}).Masked().Params["password"]; got != SecretMask {
		t.Errorf("password of the scenario shown: %v", got)
	}

	// Only what the proxy cannot do is listed as not measured.
	unread := skipReasons(p.report.Unread)
	for name, part := range map[string]string{
		"item app.kerberos":             "KERBEROS",
		"item app.cert":                 "clientcertificaat",
		"discovery app.sites.discovery": "JavaScript",
	} {
		if !strings.Contains(unread[name], part) {
			t.Errorf("unread %s: reason %q, want it to name %q", name, unread[name], part)
		}
	}
	if len(unread) != 3 {
		t.Errorf("unread: %+v", p.report.Unread)
	}
}

// The address of an HTTP proxy is shown with the item, so a password in
// it comes from a macro.
func TestProxyPasswordFromMacro(t *testing.T) {
	for v, ok := range map[string]bool{
		"":                             true,
		"proxy.example.com:3128":       true,
		"{$APP.PROXY}":                 true,
		"http://jan@proxy.example.com": true,
		"jan:{$PROXY.PASSWORD}@proxy.example.com:3128": true,
		"socks5://jan:{$P}@proxy.example.com":          true,
		"[2001:db8::1]:3128":                           true,
		"http://[2001:db8::1]:3128":                    true,
		"jan:geheim@proxy.example.com":                 false,
		"http://jan:geheim@proxy.example.com:3128":     false,
		"https://:geheim@proxy.example.com":            false,
		" http://jan:geheim@proxy.example.com ":        false,
		"jan:x{$P}@proxy.example.com":                  false,
	} {
		item := ItemInput{Key: "app.status", Type: "http", Params: map[string]any{"url": "http://app.example.com", "http_proxy": v}}
		if err := item.normalize(); (err == nil) != ok {
			t.Errorf("item with proxy %q: %v", v, err)
		}
		rule := DiscoveryRuleInput{Key: "app.discovery", Type: "http", Params: map[string]any{"url": "http://app.example.com", "http_proxy": v}}
		if err := rule.normalize(); (err == nil) != ok {
			t.Errorf("rule with proxy %q: %v", v, err)
		}
	}
}

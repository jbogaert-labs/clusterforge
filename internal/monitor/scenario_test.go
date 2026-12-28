package monitor

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store/storetest"
)

func TestScenarioImport(t *testing.T) {
	x, err := parseExport(`zabbix_export:
  version: '6.0'
  templates:
    - template: Web
      httptests:
        - name: Main page
          delay: 5m
          steps:
            - name: Home, start
              url: 'https://{$WEB.HOST}/'
              required: Welcome
              status_codes: '200'
            - name: Login
              url: 'https://{$WEB.HOST}/login'
              posts:
                - name: user
                  value: monitor
      items:
        - name: Stub status
          type: HTTP_AGENT
          key: nginx.stub
          url: 'http://{HOST.CONN}/basic_status'
          headers:
            - name: Accept
              value: text/plain
          status_codes: '200'
  triggers:
    - name: Main page down
      expression: 'last(/Web/web.test.fail[Main page])<>0'
      priority: HIGH
    - name: Home slow
      expression: 'last(/Web/web.test.time[Main page,"Home, start",resp])>2'
      priority: WARNING
`)
	if err != nil {
		t.Fatal(err)
	}
	p := planImport(x)[0]
	if len(p.items) != 2 || len(p.triggers) != 2 || len(p.report.Skipped) != 0 {
		t.Fatalf("plan %+v", p.report)
	}
	var sc ItemInput
	for _, it := range p.items {
		if it.Type == "http" && it.Key == "web.scenario[Main page]" {
			sc = it
		}
		if it.Key == "nginx.stub" && it.Params["headers"] == nil {
			t.Fatalf("http agent params %+v", it.Params)
		}
	}
	steps := sc.Params["scenario"].(map[string]any)["steps"].([]any)
	fields, _ := steps[1].(map[string]any)["post_fields"].([]any)
	if len(steps) != 2 || len(fields) != 1 || fields[0].(map[string]any)["value"] != "monitor" || sc.Delay != "5m" {
		t.Fatalf("scenario %+v", sc)
	}
	if checkTimeout(sc.Key, sc.Params) != scenarioTimeout || checkTimeout("x", map[string]any{"timeout": "7s"}) != 7 {
		t.Fatal("timeouts")
	}
	// An item that asks for more than a check may take gets the most
	// there is, not the default.
	for in, want := range map[string]int{"30s": 30, "45s": 30, "2m": 30, "90": 30, "12": 12, "500ms": 5, "0": 5, "{$APP.TIMEOUT}": 5, "": 5} {
		if got := checkTimeout("x", map[string]any{"timeout": in}); got != want {
			t.Errorf("timeout %q: %d, want %d", in, got, want)
		}
	}
}

func TestRecordScenario(t *testing.T) {
	pool := storetest.DB(t)
	s := NewService(pool, nil, nil)
	var hostID uuid.UUID
	if err := pool.QueryRow(context.Background(), `INSERT INTO mon_hosts (name, address, kind) VALUES ('web', '192.0.2.40', 'device') RETURNING id`).Scan(&hostID); err != nil {
		t.Fatal(err)
	}
	h := &engHost{id: hostID}
	at := time.Now()
	s.recordScenario(context.Background(), h, "web.scenario[Main page]",
		`{"fail":2,"error":"Login: antwoord 500","speed":1000,"steps":[{"name":"Home, start","code":200,"seconds":0.25,"speed":2000},{"name":"Login","code":500,"seconds":0.1}]}`, "", at)
	hist := s.historyOf(h.id)
	want := map[string]string{
		"web.test.fail[Main page]":                    "2",
		"web.test.error[Main page]":                   "Login: antwoord 500",
		`web.test.time[Main page,"Home, start",resp]`: "0.2500",
		"web.test.rspcode[Main page,Login]":           "500",
	}
	for k, v := range want {
		if got, ok := hist(k); !ok || got[0].Value != v {
			t.Errorf("%s: %+v", k, got)
		}
	}
}

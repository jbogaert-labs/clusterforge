package monitor

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Web scenarios (step 18). A Zabbix web scenario runs steps (URL, expected
// status, required text, variables) with one cookie jar. ClusterForge keeps
// a scenario as an item of type http with key web.scenario[<name>] and the
// steps in its parameters; the proxy runs it and the engine records the
// result under the keys Zabbix uses, so imported triggers keep working:
//
//	web.test.fail[<scenario>]             failed step, 0 when all passed
//	web.test.error[<scenario>]            the error of the failed step
//	web.test.in[<scenario>,,bps]          download speed of the scenario
//	web.test.in[<scenario>,<step>,bps]    download speed of a step
//	web.test.time[<scenario>,<step>,resp] response time of a step
//	web.test.rspcode[<scenario>,<step>]   status code of a step

// ScenarioKeyName is the key name of a web scenario item.
const ScenarioKeyName = "web.scenario"

// ScenarioResult is what the proxy gives for a scenario.
type ScenarioResult struct {
	// Fail is the number of the failed step, 0 when all passed.
	Fail  int            `json:"fail"`
	Error string         `json:"error,omitempty"`
	Speed float64        `json:"speed"`
	Steps []ScenarioStep `json:"steps"`
}

// ScenarioStep is the result of one step.
type ScenarioStep struct {
	Name    string  `json:"name"`
	Code    int     `json:"code"`
	Seconds float64 `json:"seconds"`
	Speed   float64 `json:"speed"`
	Error   string  `json:"error,omitempty"`
}

// scenarioTimeout bounds a whole scenario.
const scenarioTimeout = 30

// checkTimeoutMax is the longest a proxy works on one check, in seconds.
const checkTimeoutMax = 30

// keyParam quotes a value for use as an item key parameter when needed.
func keyParam(v string) string {
	if needsQuote(v) {
		return `"` + strings.ReplaceAll(v, `"`, `\"`) + `"`
	}
	return v
}

// scenarioKeys gives the keys of the values a scenario with these steps
// writes.
func scenarioKeys(name string, steps []string) []string {
	s := keyParam(name)
	out := []string{"web.test.fail[" + s + "]", "web.test.error[" + s + "]", "web.test.in[" + s + ",,bps]"}
	for _, st := range steps {
		p := keyParam(st)
		out = append(out, "web.test.in["+s+","+p+",bps]", "web.test.time["+s+","+p+",resp]", "web.test.rspcode["+s+","+p+"]")
	}
	return out
}

// recordScenario turns the result of a scenario into its values. A
// scenario that could not run at all records the error on every key.
func (s *Service) recordScenario(ctx context.Context, h *engHost, key, value, errText string, at time.Time) {
	_, p := ParseKey(key)
	name := ""
	if len(p) > 0 {
		name = p[0]
	}
	sn := keyParam(name)
	if errText != "" {
		s.Record(ctx, h.id, "web.test.fail["+sn+"]", at, "", errText)
		s.Record(ctx, h.id, "web.test.error["+sn+"]", at, "", errText)
		return
	}
	var r ScenarioResult
	if err := json.Unmarshal([]byte(value), &r); err != nil {
		s.Record(ctx, h.id, "web.test.fail["+sn+"]", at, "", "onleesbaar antwoord van de proxy")
		return
	}
	s.Record(ctx, h.id, "web.test.fail["+sn+"]", at, strconv.Itoa(r.Fail), "")
	s.Record(ctx, h.id, "web.test.error["+sn+"]", at, r.Error, "")
	s.Record(ctx, h.id, "web.test.in["+sn+",,bps]", at, formatFloat(r.Speed), "")
	for _, st := range r.Steps {
		p := keyParam(st.Name)
		if st.Code == 0 {
			continue // the step did not get an answer
		}
		s.Record(ctx, h.id, "web.test.in["+sn+","+p+",bps]", at, formatFloat(st.Speed), "")
		s.Record(ctx, h.id, "web.test.time["+sn+","+p+",resp]", at, formatFloat(st.Seconds), "")
		s.Record(ctx, h.id, "web.test.rspcode["+sn+","+p+"]", at, strconv.Itoa(st.Code), "")
	}
}

// expandParams fills the user and host macros in the text parameters of
// an item (an HTTP agent URL, headers, scenario steps).
func (cfg *engConfig) expandParams(h *engHost, v any) any {
	switch x := v.(type) {
	case string:
		return cfg.expandKey(h, x)
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = cfg.expandParams(h, e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = cfg.expandParams(h, e)
		}
		return out
	}
	return v
}

// checkTimeout gives the timeout of a proxy check in seconds.
func checkTimeout(key string, params map[string]any) int {
	if name, _ := ParseKey(key); name == ScenarioKeyName {
		return scenarioTimeout
	}
	long := snmpLong(params)
	// A check gets at most checkTimeoutMax seconds, also when its item
	// asks for more.
	if t, ok := params["timeout"].(string); ok && !long {
		if d, err := time.ParseDuration(t); err == nil && d >= time.Second {
			return int(min(d, checkTimeoutMax*time.Second) / time.Second)
		}
		if n, err := strconv.Atoi(t); err == nil && n >= 1 {
			return min(n, checkTimeoutMax)
		}
	}
	if long {
		return snmpTimeout
	}
	return 5
}

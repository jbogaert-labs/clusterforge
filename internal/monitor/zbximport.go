package monitor

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.yaml.in/yaml/v3"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/zabbixpacks"
)

// Import of Zabbix templates (phase 1 PR 6). A Zabbix export (YAML or
// JSON, Zabbix 6.0 or newer) becomes templates with source "zabbix": items,
// dependent items with their preprocessing, triggers (also the ones at the
// top of the export that use one template), macros, value maps and tags.
// What ClusterForge cannot use yet is skipped and listed in the report
// with the reason: item types without support, items with a preprocessing
// step the engine cannot run, triggers whose expression does not parse or
// reads items of another template, and the parts of discovery rules
// ClusterForge does not have (graph and host prototypes). One prototype
// that cannot be used leaves the rest of its discovery rule in place. A
// dry run gives the same report and writes nothing.

// EventTemplateImported is written per imported template.
const EventTemplateImported = "monitor.template_imported"

// ImportInput is what a user sends to import.
type ImportInput struct {
	Content string `json:"content"`
	// Pack imports one of the template packs ClusterForge ships for Zabbix
	// (zabbixpacks) instead of Content; "all" imports every pack.
	Pack string `json:"pack,omitempty"`
	// DryRun reports what would happen and writes nothing.
	DryRun bool `json:"dry_run"`
	// Replace overwrites a template with the same name that came from an
	// earlier import (never a builtin or custom one).
	Replace bool `json:"replace"`
}

// ImportReport says per template what happened.
type ImportReport struct {
	DryRun    bool             `json:"dry_run"`
	Templates []TemplateReport `json:"templates"`
}

// TemplateReport is the part of the report for one template.
type TemplateReport struct {
	Name string `json:"name"`
	// Action: created, replaced or skipped.
	Action       string      `json:"action"`
	Reason       string      `json:"reason,omitempty"`
	ID           *uuid.UUID  `json:"id,omitempty"`
	Items        int         `json:"items"`
	Triggers     int         `json:"triggers"`
	Macros       int         `json:"macros"`
	ValueMaps    int         `json:"valuemaps"`
	Discovery    int         `json:"discovery_rules"`
	Skipped      []SkipEntry `json:"skipped"`
	ReadableNow  int         `json:"readable_now"`
	ReadableHint string      `json:"readable_hint,omitempty"`
	// Unread are the items, item prototypes and discovery rules that were
	// imported but that ClusterForge has no way to measure itself, with
	// why. They stay in the template without a value.
	Unread []SkipEntry `json:"unread"`
}

// SkipEntry is something left out, with why.
type SkipEntry struct {
	Kind   string `json:"kind"` // item or trigger
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// The Zabbix export, only the parts that are used.
type zbxExport struct {
	Export struct {
		Version   string        `yaml:"version"`
		Templates []zbxTemplate `yaml:"templates"`
		Triggers  []zbxTrigger  `yaml:"triggers"`
	} `yaml:"zabbix_export"`
}

type zbxTemplate struct {
	Template    string        `yaml:"template"`
	Name        string        `yaml:"name"`
	Description string        `yaml:"description"`
	Items       []zbxItem     `yaml:"items"`
	Discovery   []zbxRule     `yaml:"discovery_rules"`
	Macros      []Macro       `yaml:"macros"`
	ValueMaps   []zbxValueMap `yaml:"valuemaps"`
	Tags        []Tag         `yaml:"tags"`
	HTTPTests   []zbxHTTPTest `yaml:"httptests"`
	Linked      []struct {
		Name string `yaml:"name"`
	} `yaml:"templates"`
	Vendor struct {
		Version string `yaml:"version"`
	} `yaml:"vendor"`
}

type zbxItem struct {
	Name          string                 `yaml:"name"`
	Type          string                 `yaml:"type"`
	Key           string                 `yaml:"key"`
	Delay         string                 `yaml:"delay"`
	History       string                 `yaml:"history"`
	Trends        string                 `yaml:"trends"`
	ValueType     string                 `yaml:"value_type"`
	Units         string                 `yaml:"units"`
	Description   string                 `yaml:"description"`
	Status        string                 `yaml:"status"`
	Master        *struct{ Key string }  `yaml:"master_item"`
	Preprocessing []zbxStep              `yaml:"preprocessing"`
	ValueMap      *struct{ Name string } `yaml:"valuemap"`
	Tags          []Tag                  `yaml:"tags"`
	Triggers      []zbxTrigger           `yaml:"triggers"`
	// TriggerPrototypes is where an item prototype keeps its triggers; an
	// export only puts a prototype that reads several items at the rule.
	TriggerPrototypes []zbxTrigger `yaml:"trigger_prototypes"`
	zbxRequest        `yaml:",inline"`
	// InventoryLink fills an inventory field with the item's last value.
	InventoryLink string `yaml:"inventory_link"`
}

// zbxRequest is how an item or a discovery rule reaches what it reads: the
// fields of the export that become its parameters.
type zbxRequest struct {
	URL        string `yaml:"url"`
	SNMPOID    string `yaml:"snmp_oid"`
	Params     string `yaml:"params"`
	Timeout    string `yaml:"timeout"`
	Parameters []struct {
		Name  string `yaml:"name"`
		Value string `yaml:"value"`
	} `yaml:"parameters"`
	// HTTP agent items.
	RequestMethod string    `yaml:"request_method"`
	Posts         string    `yaml:"posts"`
	PostType      string    `yaml:"post_type"`
	Headers       []zbxPair `yaml:"headers"`
	QueryFields   []zbxPair `yaml:"query_fields"`
	// StatusCodes is nil for an item that takes the 200 of Zabbix and
	// empty for one that takes any answer.
	StatusCodes     *string `yaml:"status_codes"`
	FollowRedirects string  `yaml:"follow_redirects"`
	RetrieveMode    string  `yaml:"retrieve_mode"`
	OutputFormat    string  `yaml:"output_format"`
	HTTPProxy       string  `yaml:"http_proxy"`
	// AuthType is how an HTTP item logs in: NONE, BASIC, NTLM, KERBEROS or
	// DIGEST.
	AuthType string `yaml:"authtype"`
	// Zabbix checks the certificate of the server of an HTTP item only
	// where the item asks for it.
	VerifyPeer string `yaml:"verify_peer"`
	VerifyHost string `yaml:"verify_host"`
	// SSLCertFile names a client certificate in a folder of the Zabbix
	// server.
	SSLCertFile string `yaml:"ssl_cert_file"`
	// JMXEndpoint is the JMX service URL of a JMX item.
	JMXEndpoint string `yaml:"jmx_endpoint"`
	// IPMISensor is the sensor an IPMI item reads.
	IPMISensor string `yaml:"ipmi_sensor"`
	// SSH, Telnet, database, JMX, VMware and HTTP items log in with these.
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// params gives the parameters of an item or a discovery rule of type typ.
func (r zbxRequest) params(typ string) map[string]any {
	params := zbxParams(r.URL, r.SNMPOID, r.Params, r.Timeout)
	for _, pr := range r.Parameters {
		params["param."+pr.Name] = pr.Value
	}
	for k, v := range map[string]string{"jmx_endpoint": r.JMXEndpoint, "ipmi_sensor": r.IPMISensor, "username": r.Username, "password": r.Password,
		"request_method": r.RequestMethod, "posts": r.Posts, "post_type": r.PostType, "follow_redirects": r.FollowRedirects,
		"retrieve_mode": r.RetrieveMode, "output_format": r.OutputFormat, "http_proxy": r.HTTPProxy, "authtype": r.AuthType,
		"ssl_cert_file": r.SSLCertFile} {
		if v != "" {
			params[k] = v
		}
	}
	if r.StatusCodes != nil {
		params["status_codes"] = *r.StatusCodes
	}
	if len(r.Headers) > 0 {
		params["headers"] = pairList(r.Headers)
	}
	if len(r.QueryFields) > 0 {
		params["query_fields"] = pairList(r.QueryFields)
	}
	if typ == "http" {
		params["verify_peer"], params["verify_host"] = zbxYesNo(r.VerifyPeer), zbxYesNo(r.VerifyHost)
	}
	return params
}

// zbxYesNo writes a choice the export leaves out when it is no.
func zbxYesNo(v string) string {
	if strings.EqualFold(v, "YES") {
		return "YES"
	}
	return "NO"
}

type zbxStep struct {
	Type               string   `yaml:"type"`
	Parameters         []string `yaml:"parameters"`
	ErrorHandler       string   `yaml:"error_handler"`
	ErrorHandlerParams string   `yaml:"error_handler_params"`
}

func zbxSteps(in []zbxStep) []Step {
	var out []Step
	for _, st := range in {
		out = append(out, Step{Type: st.Type, Parameters: st.Parameters, ErrorHandler: st.ErrorHandler, ErrorHandlerParams: st.ErrorHandlerParams})
	}
	return out
}

type zbxPair struct {
	Name  string `yaml:"name" json:"name"`
	Value string `yaml:"value" json:"value"`
}

// zbxHTTPTest is a web scenario in the export.
type zbxHTTPTest struct {
	Name      string    `yaml:"name"`
	Delay     string    `yaml:"delay"`
	Attempts  string    `yaml:"attempts"`
	Status    string    `yaml:"status"`
	Agent     string    `yaml:"agent"`
	Variables []zbxPair `yaml:"variables"`
	Headers   []zbxPair `yaml:"headers"`
	Tags      []Tag     `yaml:"tags"`
	// How the scenario signs in and reaches its site, for every step.
	Authentication string `yaml:"authentication"`
	HTTPUser       string `yaml:"http_user"`
	HTTPPassword   string `yaml:"http_password"`
	HTTPProxy      string `yaml:"http_proxy"`
	VerifyPeer     string `yaml:"verify_peer"`
	VerifyHost     string `yaml:"verify_host"`
	SSLCertFile    string `yaml:"ssl_cert_file"`
	Steps          []struct {
		Name            string    `yaml:"name"`
		URL             string    `yaml:"url"`
		QueryFields     []zbxPair `yaml:"query_fields"`
		Posts           any       `yaml:"posts"`
		Variables       []zbxPair `yaml:"variables"`
		Headers         []zbxPair `yaml:"headers"`
		FollowRedirects string    `yaml:"follow_redirects"`
		RetrieveMode    string    `yaml:"retrieve_mode"`
		Timeout         string    `yaml:"timeout"`
		Required        string    `yaml:"required"`
		StatusCodes     string    `yaml:"status_codes"`
	} `yaml:"steps"`
}

type zbxRule struct {
	Name          string                `yaml:"name"`
	Type          string                `yaml:"type"`
	Key           string                `yaml:"key"`
	Delay         string                `yaml:"delay"`
	Lifetime      string                `yaml:"lifetime"`
	Description   string                `yaml:"description"`
	Status        string                `yaml:"status"`
	Preprocessing []zbxStep             `yaml:"preprocessing"`
	Master        *struct{ Key string } `yaml:"master_item"`
	Filter        struct {
		EvalType   string `yaml:"evaltype"`
		Formula    string `yaml:"formula"`
		Conditions []struct {
			Macro     string `yaml:"macro"`
			Value     string `yaml:"value"`
			Operator  string `yaml:"operator"`
			FormulaID string `yaml:"formulaid"`
		} `yaml:"conditions"`
	} `yaml:"filter"`
	MacroPaths []struct {
		Macro string `yaml:"lld_macro"`
		Path  string `yaml:"path"`
	} `yaml:"lld_macro_paths"`
	ItemPrototypes    []zbxItem     `yaml:"item_prototypes"`
	TriggerPrototypes []zbxTrigger  `yaml:"trigger_prototypes"`
	GraphPrototypes   []yaml.Node   `yaml:"graph_prototypes"`
	HostPrototypes    []yaml.Node   `yaml:"host_prototypes"`
	Overrides         []zbxOverride `yaml:"overrides"`
	zbxRequest        `yaml:",inline"`
}

type zbxTrigger struct {
	Name               string          `yaml:"name"`
	Expression         string          `yaml:"expression"`
	RecoveryMode       string          `yaml:"recovery_mode"`
	RecoveryExpression string          `yaml:"recovery_expression"`
	Priority           string          `yaml:"priority"`
	Description        string          `yaml:"description"`
	ManualClose        string          `yaml:"manual_close"`
	Status             string          `yaml:"status"`
	Dependencies       []zbxDependency `yaml:"dependencies"`
	Tags               []Tag           `yaml:"tags"`
}

// zbxDependency names the trigger another one waits for. Zabbix tells
// triggers apart by name and expression together.
type zbxDependency struct {
	Name       string `yaml:"name"`
	Expression string `yaml:"expression"`
}

type zbxValueMap struct {
	Name     string `yaml:"name"`
	Mappings []struct {
		Type     string `yaml:"type"`
		Value    string `yaml:"value"`
		NewValue string `yaml:"newvalue"`
	} `yaml:"mappings"`
}

var zbxItemTypes = map[string]string{
	"": "agent", "ZABBIX_PASSIVE": "agent", "ZABBIX_ACTIVE": "agent", "DEPENDENT": "dependent",
	"SIMPLE": "simple", "CALCULATED": "calculated", "HTTP_AGENT": "http", "SNMP_AGENT": "snmp",
	"TRAP": "trap", "SNMP_TRAP": "trap", "SCRIPT": "script", "SSH": "ssh", "TELNET": "telnet", "ODBC": "odbc", "IPMI": "ipmi", "JMX": "jmx",
}

var zbxValueTypes = map[string]string{
	"": "unsigned", "UNSIGNED": "unsigned", "FLOAT": "float", "CHAR": "char", "TEXT": "text", "LOG": "log",
}

var zbxPriorities = map[string]int{
	"": 0, "NOT_CLASSIFIED": 0, "INFO": 1, "WARNING": 2, "AVERAGE": 3, "HIGH": 4, "DISASTER": 5,
}

// refTemplates gives the template part of every /template/key in an
// expression.
func refTemplates(expr string) []string {
	var out []string
	for i := 0; i < len(expr); i++ {
		if expr[i] != '/' {
			continue
		}
		// A reference follows "(" or ","; a slash after an operand is a
		// division, as in min(/T/a,5m) / last(/T/b).
		k := i - 1
		for k >= 0 && (expr[k] == ' ' || expr[k] == '\t' || expr[k] == '\n' || expr[k] == '\r') {
			k--
		}
		if k < 0 || (expr[k] != '(' && expr[k] != ',') {
			continue
		}
		j := strings.IndexByte(expr[i+1:], '/')
		if j < 0 {
			break
		}
		// /*/key of a *_foreach function reads the hosts of a cluster.
		if h := expr[i+1 : i+1+j]; h != "*" {
			out = append(out, h)
		}
		i += j
	}
	return out
}

// parseExport reads a Zabbix export.
func parseExport(content string) (*zbxExport, error) {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil, invalid("lege export")
	}
	if strings.HasPrefix(content, "<") {
		return nil, invalid("XML wordt niet ondersteund; exporteer in Zabbix als YAML of JSON")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, invalid("export onleesbaar: %s", err.Error())
	}
	ownNamesNode(&doc)
	var x zbxExport
	if err := doc.Decode(&x); err != nil {
		return nil, invalid("export onleesbaar: %s", err.Error())
	}
	if len(x.Export.Templates) == 0 {
		return nil, invalid("geen templates in de export (zabbix_export.templates)")
	}
	return &x, nil
}

type plannedTemplate struct {
	report  TemplateReport
	input   TemplateInput
	version string
	// source is zabbix for an import, builtin for a shipped template.
	source   string
	items    []ItemInput
	triggers []TriggerInput
	rules    []DiscoveryRuleInput
}

// planImport turns the export into what will be written, and the report.
func planImport(x *zbxExport) []plannedTemplate {
	// Top-level triggers belong to the one template they read.
	topLevel := map[string][]zbxTrigger{}
	var plans []plannedTemplate
	byName := map[string]bool{}
	for _, t := range x.Export.Templates {
		byName[t.Template] = true
	}
	var orphanTop []zbxTrigger
	for _, tr := range x.Export.Triggers {
		refs := uniq(refTemplates(tr.Expression + " " + tr.RecoveryExpression))
		if len(refs) == 1 && byName[refs[0]] {
			topLevel[refs[0]] = append(topLevel[refs[0]], tr)
		} else {
			orphanTop = append(orphanTop, tr)
		}
	}
	for _, t := range x.Export.Templates {
		p := plannedTemplate{version: t.Vendor.Version}
		name := t.Template
		if name == "" {
			name = t.Name
		}
		p.report = TemplateReport{Name: name, Skipped: []SkipEntry{}, Unread: []SkipEntry{}}
		p.input = TemplateInput{Name: name, Description: t.Description, Macros: t.Macros, Tags: t.Tags}
		for _, l := range t.Linked {
			p.input.Linked = append(p.input.Linked, l.Name)
		}
		for _, vm := range t.ValueMaps {
			m := ValueMap{Name: vm.Name}
			for _, mp := range vm.Mappings {
				m.Mappings = append(m.Mappings, ValueMapMapping{Type: mp.Type, Value: mp.Value, NewValue: mp.NewValue})
			}
			p.input.ValueMaps = append(p.input.ValueMaps, m)
		}
		keys := map[string]bool{}
		var triggers []zbxTrigger
		for _, it := range t.Items {
			// The triggers of an item that is left out are listed too,
			// with that as their reason.
			triggers = append(triggers, it.Triggers...)
			in, err := zbxItemInput(it)
			if err != nil {
				p.report.Skipped = append(p.report.Skipped, SkipEntry{"item", it.Key, err.Error()})
				continue
			}
			keys[in.Key] = true
			p.items = append(p.items, in)
		}
		var dropped []SkipEntry
		p.items, dropped = withMasters(p.items, keys, nil)
		p.report.Skipped = append(p.report.Skipped, dropped...)
		for _, ht := range t.HTTPTests {
			in, derived, err := zbxScenarioInput(ht)
			if err != nil {
				p.report.Skipped = append(p.report.Skipped, SkipEntry{"item", "web.scenario[" + ht.Name + "]", err.Error()})
				continue
			}
			p.items = append(p.items, in)
			keys[in.Key] = true
			for _, k := range derived {
				keys[k] = true
			}
		}
		triggers = append(triggers, topLevel[t.Template]...)
		names := triggerNames(triggers)
		refs := triggerRefs(triggers, names)
		for i, tr := range triggers {
			in := zbxTriggerInput(tr)
			in.Name = names[i]
			for _, d := range tr.Dependencies {
				// Only on a trigger of this template: the editor of a
				// template knows no other.
				if n, ok := resolveDependency(d, in.Name, refs); ok {
					in.DependsOn = append(in.DependsOn, n)
				}
			}
			if why := zbxTriggerProblem(&in, tr, t.Template, keys, false); why != "" {
				p.report.Skipped = append(p.report.Skipped, SkipEntry{"trigger", in.Name, why})
				continue
			}
			p.triggers = append(p.triggers, in)
		}
		keepKnownDependencies(p.triggers)
		for _, r := range t.Discovery {
			in, skipped, err := zbxRuleInput(r, t.Template, keys, refs)
			p.report.Skipped = append(p.report.Skipped, skipped...)
			if err != nil {
				p.report.Skipped = append(p.report.Skipped, SkipEntry{"discovery", r.Key, err.Error()})
				continue
			}
			if in.MasterKey != "" && !keys[in.MasterKey] {
				p.report.Skipped = append(p.report.Skipped, SkipEntry{"discovery", r.Key, fmt.Sprintf("master-item %s ontbreekt", in.MasterKey)})
				continue
			}
			p.rules = append(p.rules, in)
		}
		p.report.Discovery = len(p.rules)
		p.report.Items, p.report.Triggers = len(p.items), len(p.triggers)
		p.report.Macros, p.report.ValueMaps = len(p.input.Macros), len(p.input.ValueMaps)
		p.report.Unread = unreadReport(p.items, p.rules)
		unread := unreadItems(p.items, nil)
		p.report.ReadableNow = len(p.items) - len(unread)
		if len(p.report.Unread) > 0 {
			p.report.ReadableHint = "wat ClusterForge niet zelf kan meten blijft zonder waarde; de lijst zegt waarom"
		}
		plans = append(plans, p)
	}
	for _, tr := range orphanTop {
		if len(plans) > 0 {
			plans[0].report.Skipped = append(plans[0].report.Skipped, SkipEntry{"trigger", tr.Name,
				fmt.Sprintf("leest items van meer dan één template: %s", strings.Join(uniq(refTemplates(tr.Expression)), ", "))})
		}
	}
	return plans
}

// zbxItemInput turns an exported item (or item prototype) into an item.
func zbxItemInput(it zbxItem) (ItemInput, error) {
	typ, ok := zbxItemTypes[it.Type]
	if it.Type == "INTERNAL" && isAvailabilityKey(it.Key) {
		// zabbix[host,<interface>,available]: ClusterForge answers it.
		typ, ok = "builtin", true
	}
	if !ok {
		return ItemInput{}, fmt.Errorf("itemtype %s niet ondersteund", it.Type)
	}
	if strings.HasPrefix(it.Key, "log[") || strings.HasPrefix(it.Key, "logrt[") || strings.HasPrefix(it.Key, "log.count[") {
		typ = "log"
	}
	vt, ok := zbxValueTypes[it.ValueType]
	if !ok {
		vt = "text"
	}
	in := ItemInput{Key: it.Key, Name: it.Name, Type: typ, ValueType: vt, Delay: it.Delay, History: it.History,
		Trends: it.Trends, Units: it.Units, Description: it.Description, Tags: it.Tags}
	if in.Delay == "" && typ != "dependent" && typ != "trap" {
		in.Delay = "1m"
	}
	if it.Master != nil {
		in.MasterKey = it.Master.Key
	}
	if it.ValueMap != nil {
		in.ValueMap = it.ValueMap.Name
	}
	in.Preprocessing = zbxSteps(it.Preprocessing)
	params := it.params(typ)
	if l := strings.ToLower(it.InventoryLink); l != "" && l != "none" {
		params["inventory_link"] = l
	}
	if len(params) > 0 {
		in.Params = params
	}
	if it.Status == "DISABLED" {
		f := false
		in.Enabled = &f
	}
	if err := in.normalize(); err != nil {
		return in, err
	}
	if why := stepsProblem(in.Preprocessing, false); why != "" {
		return in, errors.New(why)
	}
	return in, nil
}

func pairList(ps []zbxPair) []any {
	out := make([]any, 0, len(ps))
	for _, p := range ps {
		out = append(out, map[string]any{"name": p.Name, "value": p.Value})
	}
	return out
}

// zbxScenarioInput turns an exported web scenario into a web.scenario
// item, with the keys of the values it will write.
func zbxScenarioInput(ht zbxHTTPTest) (ItemInput, []string, error) {
	if len(ht.Steps) == 0 {
		return ItemInput{}, nil, errors.New("webscenario zonder stappen")
	}
	steps := []any{}
	names := []string{}
	for _, st := range ht.Steps {
		m := map[string]any{"name": st.Name, "url": st.URL, "required": st.Required, "status_codes": st.StatusCodes,
			"follow_redirects": st.FollowRedirects, "retrieve_mode": st.RetrieveMode, "timeout": st.Timeout,
			"query_fields": pairList(st.QueryFields), "variables": pairList(st.Variables), "headers": pairList(st.Headers)}
		switch p := st.Posts.(type) {
		case string:
			m["posts"] = p
		case []any:
			// The fields of a form. The proxy encodes them once the
			// variables of the scenario are filled in.
			fields := []any{}
			for _, e := range p {
				if f, ok := e.(map[string]any); ok {
					fields = append(fields, map[string]any{"name": fmt.Sprint(f["name"]), "value": fmt.Sprint(f["value"])})
				}
			}
			m["post_fields"] = fields
		}
		steps = append(steps, m)
		names = append(names, st.Name)
	}
	headers := ht.Headers
	// The name the scenario gives itself, unless a header already does.
	if ht.Agent != "" && !slices.ContainsFunc(headers, func(h zbxPair) bool { return strings.EqualFold(h.Name, "User-Agent") }) {
		headers = append(slices.Clone(headers), zbxPair{Name: "User-Agent", Value: ht.Agent})
	}
	// How the scenario signs in stands next to it under the names of an
	// HTTP agent item, where a password is kept as one.
	params := map[string]any{"scenario": map[string]any{"steps": steps, "attempts": ht.Attempts,
		"variables": pairList(ht.Variables), "headers": pairList(headers)},
		"verify_peer": zbxYesNo(ht.VerifyPeer), "verify_host": zbxYesNo(ht.VerifyHost)}
	for k, v := range map[string]string{"authtype": ht.Authentication, "username": ht.HTTPUser, "password": ht.HTTPPassword,
		"http_proxy": ht.HTTPProxy, "ssl_cert_file": ht.SSLCertFile} {
		if v != "" {
			params[k] = v
		}
	}
	in := ItemInput{Key: ScenarioKeyName + "[" + keyParam(ht.Name) + "]", Name: "Web scenario: " + ht.Name, Type: "http",
		ValueType: "text", Delay: ht.Delay, Tags: ht.Tags, Params: params}
	if in.Delay == "" {
		in.Delay = "1m"
	}
	if ht.Status == "DISABLED" {
		f := false
		in.Enabled = &f
	}
	return in, scenarioKeys(ht.Name, names), in.normalize()
}

func zbxParams(url, oid, params, timeout string) map[string]any {
	out := map[string]any{}
	if url != "" {
		out["url"] = url
	}
	if oid != "" {
		out["snmp_oid"] = oid
	}
	if params != "" {
		out["params"] = params
	}
	if timeout != "" {
		out["timeout"] = timeout
	}
	return out
}

// zbxTriggerInput turns an exported trigger (or prototype) into a trigger,
// without its name in ClusterForge and its dependencies: those need the
// other triggers around it (triggerNames, resolveDependency).
func zbxTriggerInput(tr zbxTrigger) TriggerInput {
	sev := zbxPriorities[tr.Priority]
	in := TriggerInput{Name: tr.Name, Expression: tr.Expression, Severity: &sev, Description: tr.Description,
		ManualClose: tr.ManualClose == "YES", Tags: tr.Tags, DependsOn: []string{}}
	switch tr.RecoveryMode {
	case "RECOVERY_EXPRESSION":
		in.RecoveryExpression = tr.RecoveryExpression
	case "NONE":
		// Zabbix never closes these by itself.
		in.ManualClose = true
		in.RecoveryExpression = "0=1"
	}
	if tr.Status == "DISABLED" {
		f := false
		in.Enabled = &f
	}
	return in
}

// zbxTriggerProblem checks a trigger, or a trigger prototype, against the
// items that were imported and gives why it has to be left out, or "".
func zbxTriggerProblem(in *TriggerInput, tr zbxTrigger, template string, keys map[string]bool, prototype bool) string {
	for _, ref := range uniq(refTemplates(tr.Expression + " " + tr.RecoveryExpression)) {
		if ref != template {
			return fmt.Sprintf("leest items van een andere template (%s)", ref)
		}
	}
	for _, expr := range []string{in.Expression, in.RecoveryExpression} {
		if missing := missingKeys(expr, keys, prototype); missing != "" {
			return fmt.Sprintf("item %s niet geïmporteerd", missing)
		}
	}
	normalize := in.normalize
	if prototype {
		normalize = in.normalizePrototype
	}
	if err := normalize(); err != nil {
		return err.Error()
	}
	return ""
}

// zbxSeverityLabels are the names Zabbix shows for severity 0 to 5.
var zbxSeverityLabels = []string{"Not classified", "Information", "Warning", "Average", "High", "Disaster"}

// triggerNames gives the triggers of one template, or the prototypes of one
// discovery rule, the name each gets in ClusterForge. Zabbix tells triggers
// apart by name and expression together, so two may share a name: usually
// the warning and the high step of one check. ClusterForge tells them apart
// by name alone. Triggers that share a name get their severity behind it,
// and a number when that is the same too.
func triggerNames(trs []zbxTrigger) []string {
	shared := map[string]int{}
	for _, tr := range trs {
		shared[tr.Name]++
	}
	out := make([]string, len(trs))
	used := map[string]int{}
	for i, tr := range trs {
		name := tr.Name
		if shared[name] > 1 {
			name += " (" + zbxSeverityLabels[zbxPriorities[tr.Priority]] + ")"
		}
		used[name]++
		if n := used[name]; n > 1 {
			name += " #" + strconv.Itoa(n)
		}
		out[i] = name
	}
	return out
}

// triggerRef links the name and expression of a trigger in the export to
// its name in ClusterForge.
type triggerRef struct{ orig, expr, name string }

func triggerRefs(trs []zbxTrigger, names []string) []triggerRef {
	out := make([]triggerRef, len(trs))
	for i, tr := range trs {
		out[i] = triggerRef{tr.Name, squash(tr.Expression), names[i]}
	}
	return out
}

// squash drops the white space of an expression, which an export may
// spread over lines.
func squash(s string) string { return strings.Join(strings.Fields(s), "") }

// resolveDependency finds the name ClusterForge gave the trigger that a
// dependency points at, in the scopes in order. Where several triggers have
// that name in Zabbix, the expression says which one. A trigger does not
// wait for itself.
func resolveDependency(d zbxDependency, self string, scopes ...[]triggerRef) (string, bool) {
	want := squash(d.Expression)
	for _, refs := range scopes {
		first, found := "", false
		for _, r := range refs {
			if r.orig != d.Name || r.name == self {
				continue
			}
			if want != "" && r.expr == want {
				return r.name, true
			}
			if !found {
				first, found = r.name, true
			}
		}
		if found {
			return first, true
		}
	}
	return "", false
}

// keepKnownDependencies drops the dependencies on triggers that were not
// imported.
func keepKnownDependencies(trs []TriggerInput) {
	names := map[string]bool{}
	for _, t := range trs {
		names[t.Name] = true
	}
	for i := range trs {
		kept := []string{}
		for _, d := range trs[i].DependsOn {
			if names[d] {
				kept = append(kept, d)
			}
		}
		trs[i].DependsOn = kept
	}
}

// withMasters drops the dependent items whose master is not among keys or
// more, and what depends on those in turn. keys loses what is dropped.
func withMasters(items []ItemInput, keys, more map[string]bool) ([]ItemInput, []SkipEntry) {
	var skipped []SkipEntry
	for {
		kept := items[:0:0]
		for _, in := range items {
			if in.MasterKey != "" && !keys[in.MasterKey] && !more[in.MasterKey] {
				skipped = append(skipped, SkipEntry{"item", in.Key, fmt.Sprintf("master-item %s ontbreekt", in.MasterKey)})
				delete(keys, in.Key)
				continue
			}
			kept = append(kept, in)
		}
		if len(kept) == len(items) {
			return kept, skipped
		}
		items = kept
	}
}

// zbxRuleInput turns an exported discovery rule into a rule, with what it
// had to leave out.
func zbxRuleInput(r zbxRule, template string, templateKeys map[string]bool, templateRefs []triggerRef) (DiscoveryRuleInput, []SkipEntry, error) {
	var skipped []SkipEntry
	typ, ok := zbxItemTypes[r.Type]
	if !ok || !slices.Contains(DiscoveryRuleTypes, typ) {
		return DiscoveryRuleInput{}, nil, fmt.Errorf("regeltype %s niet ondersteund", r.Type)
	}
	in := DiscoveryRuleInput{Key: r.Key, Name: r.Name, Type: typ, Delay: r.Delay, Lifetime: r.Lifetime, Description: r.Description,
		Params: r.params(typ)}
	if r.Master != nil {
		in.MasterKey = r.Master.Key
	}
	if r.Status == "DISABLED" {
		f := false
		in.Enabled = &f
	}
	in.Preprocessing = zbxSteps(r.Preprocessing)
	if why := stepsProblem(in.Preprocessing, true); why != "" {
		return in, nil, errors.New(why)
	}
	for _, mp := range r.MacroPaths {
		in.MacroPaths = append(in.MacroPaths, MacroPath{Macro: mp.Macro, Path: mp.Path})
	}
	in.Filter.EvalType, in.Filter.Formula = r.Filter.EvalType, r.Filter.Formula
	for _, c := range r.Filter.Conditions {
		in.Filter.Conditions = append(in.Filter.Conditions, LLDCondition{Macro: c.Macro, Value: c.Value, Operator: c.Operator, FormulaID: c.FormulaID})
	}
	// One prototype that cannot be used is left out with its reason; the
	// rule keeps the others.
	keys := map[string]bool{}
	var triggers []zbxTrigger
	for _, it := range r.ItemPrototypes {
		triggers = append(triggers, it.Triggers...)
		triggers = append(triggers, it.TriggerPrototypes...)
		p, err := zbxItemInput(it)
		if err == nil && !lldMacro.MatchString(p.Key) {
			err = invalid("de sleutel moet een LLD-macro bevatten")
		}
		if err != nil {
			skipped = append(skipped, SkipEntry{"item", it.Key, err.Error()})
			continue
		}
		keys[p.Key] = true
		in.ItemPrototypes = append(in.ItemPrototypes, p)
	}
	var dropped []SkipEntry
	in.ItemPrototypes, dropped = withMasters(in.ItemPrototypes, keys, templateKeys)
	skipped = append(skipped, dropped...)
	triggers = append(triggers, r.TriggerPrototypes...)
	names := triggerNames(triggers)
	refs := triggerRefs(triggers, names)
	readable := maps.Clone(templateKeys)
	maps.Copy(readable, keys)
	for i, tr := range triggers {
		t := zbxTriggerInput(tr)
		t.Name = names[i]
		for _, d := range tr.Dependencies {
			if n, ok := resolveDependency(d, t.Name, refs, templateRefs); ok {
				t.DependsOn = append(t.DependsOn, n)
			} else if d.Name != t.Name {
				// A trigger of another template: by name, on the host.
				t.DependsOn = append(t.DependsOn, d.Name)
			}
		}
		if why := zbxTriggerProblem(&t, tr, template, readable, true); why != "" {
			skipped = append(skipped, SkipEntry{"trigger", t.Name, why})
			continue
		}
		in.TriggerPrototypes = append(in.TriggerPrototypes, t)
	}
	for _, o := range r.Overrides {
		ov, dropped := zbxOverrideInput(o)
		in.Overrides = append(in.Overrides, ov)
		if dropped > 0 {
			skipped = append(skipped, SkipEntry{"discovery", r.Key, fmt.Sprintf("override %s: %d bewerkingen op grafiek- of hostprototypes niet nodig", o.Name, dropped)})
		}
	}
	if n := len(r.GraphPrototypes) + len(r.HostPrototypes); n > 0 {
		skipped = append(skipped, SkipEntry{"discovery", r.Key, fmt.Sprintf("%d grafiek- of hostprototypes niet nodig (ClusterForge tekent zelf)", n)})
	}
	if err := in.normalize(); err != nil {
		return in, skipped, err
	}
	return in, skipped, nil
}

// unreadReport lists what was imported but cannot be measured: the items,
// then per discovery rule either the rule itself or its item prototypes.
func unreadReport(items []ItemInput, rules []DiscoveryRuleInput) []SkipEntry {
	out := []SkipEntry{}
	unread := unreadItems(items, nil)
	for _, in := range items {
		if why := unread[in.Key]; why != "" {
			out = append(out, SkipEntry{"item", in.Key, why})
		}
	}
	for _, r := range rules {
		// The rule reads like an item; without its value nothing below it
		// is ever made.
		self := unreadItems([]ItemInput{{Key: r.Key, Type: r.Type, MasterKey: r.MasterKey, Params: r.Params}}, unread)
		if why := self[r.Key]; why != "" {
			out = append(out, SkipEntry{"discovery", r.Key, why})
			continue
		}
		protos := unreadItems(r.ItemPrototypes, unread)
		for _, in := range r.ItemPrototypes {
			if why := protos[in.Key]; why != "" {
				out = append(out, SkipEntry{"item", in.Key, why})
			}
		}
	}
	return out
}

func uniq(l []string) []string {
	sort.Strings(l)
	out := l[:0]
	for i, s := range l {
		if i == 0 || s != l[i-1] {
			out = append(out, s)
		}
	}
	return out
}

// missingKeys gives the first item key an expression reads that is not in
// keys.
func missingKeys(expr string, keys map[string]bool, prototype bool) string {
	e, err := parseExpression(expr, prototype)
	if err != nil {
		return ""
	}
	for _, r := range e.Refs {
		if !keys[r] {
			return r
		}
	}
	return ""
}

// Import imports a Zabbix export.
func (s *Service) Import(ctx context.Context, actor events.Actor, in ImportInput) (ImportReport, error) {
	var plans []plannedTemplate
	if in.Pack != "" {
		found := false
		for _, pk := range zabbixpacks.Builtin() {
			if in.Pack != "all" && pk.Key != in.Pack {
				continue
			}
			found = true
			x, err := parseExport(pk.TemplateYAML)
			if err != nil {
				return ImportReport{}, err
			}
			plans = append(plans, planImport(x)...)
		}
		if !found {
			return ImportReport{}, invalid("onbekend pakket %s", in.Pack)
		}
	} else {
		x, err := parseExport(in.Content)
		if err != nil {
			return ImportReport{}, err
		}
		plans = planImport(x)
	}
	rep := ImportReport{DryRun: in.DryRun, Templates: []TemplateReport{}}
	for i := range plans {
		p := &plans[i]
		if err := p.input.normalize(); err != nil {
			p.report.Action, p.report.Reason = "skipped", err.Error()
			rep.Templates = append(rep.Templates, p.report)
			continue
		}
		var existing uuid.UUID
		var source string
		err := s.pool.QueryRow(ctx, `SELECT id, source FROM mon_templates WHERE name = $1`, p.input.Name).Scan(&existing, &source)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			p.report.Action = "created"
		case err != nil:
			return rep, err
		case source != "zabbix":
			p.report.Action, p.report.Reason = "skipped", "er bestaat al een eigen template met deze naam"
		case !in.Replace:
			p.report.Action, p.report.Reason = "skipped", "al geïmporteerd; kies vervangen om bij te werken"
		default:
			p.report.Action = "replaced"
		}
		if in.DryRun || p.report.Action == "skipped" {
			rep.Templates = append(rep.Templates, p.report)
			continue
		}
		id, err := s.writeImport(ctx, p, existing)
		if err != nil {
			return rep, err
		}
		p.report.ID = &id
		s.audit(ctx, actor, "mon_template", id, EventTemplateImported, map[string]any{
			"name": p.input.Name, "items": p.report.Items, "triggers": p.report.Triggers, "skipped": len(p.report.Skipped), "action": p.report.Action,
		})
		rep.Templates = append(rep.Templates, p.report)
	}
	return rep, nil
}

// writeImport writes one template in a transaction. Replacing keeps the
// template (and its links) and renews its items and triggers.
func (s *Service) writeImport(ctx context.Context, p *plannedTemplate, existing uuid.UUID) (uuid.UUID, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in := p.input
	id := existing
	var stored []Macro
	current := map[string]uuid.UUID{}
	if id != uuid.Nil {
		var raw []byte
		if err := tx.QueryRow(ctx, `SELECT macros FROM mon_templates WHERE id = $1`, id).Scan(&raw); err != nil {
			return uuid.Nil, err
		}
		unjsMacros(raw, &stored)
	}
	in.Macros = keepSecretMacros(stored, in.Macros)
	if id == uuid.Nil {
		err = tx.QueryRow(ctx, `INSERT INTO mon_templates (name, description, source, version, macros, valuemaps, tags, linked)
			VALUES ($1, $2, $7, $3, $4, $5, $6, $8) RETURNING id`,
			in.Name, in.Description, p.version, jsMacros(in.Macros), js(in.ValueMaps), js(in.Tags), cmp.Or(p.source, "zabbix"), in.Linked).Scan(&id)
	} else {
		_, err = tx.Exec(ctx, `UPDATE mon_templates SET description = $2, version = $3, macros = $4, valuemaps = $5, tags = $6, linked = $7, updated_at = now() WHERE id = $1`,
			id, in.Description, p.version, jsMacros(in.Macros), js(in.ValueMaps), js(in.Tags), in.Linked)
		if err == nil {
			// Triggers are updated in place, by name: open problems and
			// mutes point at them and must survive a new version.
			current, err = templateTriggers(ctx, tx, id)
		}
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM mon_items WHERE template_id = $1`, id)
		}
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM mon_discovery_rules WHERE template_id = $1 AND NOT (key = ANY($2))`, id, ruleKeys(p.rules))
		}
	}
	if err != nil {
		return uuid.Nil, dbErr(err)
	}
	for _, it := range p.items {
		enabled := it.Enabled == nil || *it.Enabled
		if _, err := tx.Exec(ctx, `INSERT INTO mon_items (template_id, key, name, type, value_type, delay, history, trends, units, master_key, params, preprocessing, valuemap, tags, description, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
			id, it.Key, it.Name, it.Type, it.ValueType, it.Delay, it.History, it.Trends, it.Units, it.MasterKey,
			jsParams(it.Params), js(it.Preprocessing), it.ValueMap, js(it.Tags), it.Description, enabled); err != nil {
			return uuid.Nil, fmt.Errorf("item %s: %w", it.Key, dbErr(err))
		}
	}
	for _, t := range p.triggers {
		enabled := t.Enabled == nil || *t.Enabled
		if tid, ok := current[t.Name]; ok {
			delete(current, t.Name)
			if _, err := tx.Exec(ctx, `UPDATE mon_triggers SET expression = $2, recovery_expression = $3, severity = $4, scope = $5,
				depends_on = $6, manual_close = $7, tags = $8, description = $9, enabled = $10 WHERE id = $1`,
				tid, t.Expression, t.RecoveryExpression, *t.Severity, t.Scope, js(t.DependsOn), t.ManualClose, js(t.Tags), t.Description, enabled); err != nil {
				return uuid.Nil, fmt.Errorf("trigger %s: %w", t.Name, dbErr(err))
			}
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO mon_triggers (template_id, name, expression, recovery_expression, severity, scope, depends_on, manual_close, tags, description, enabled)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			id, t.Name, t.Expression, t.RecoveryExpression, *t.Severity, t.Scope, js(t.DependsOn), t.ManualClose, js(t.Tags), t.Description, enabled); err != nil {
			return uuid.Nil, fmt.Errorf("trigger %s: %w", t.Name, dbErr(err))
		}
	}
	gone := slices.Collect(maps.Values(current))
	if _, err := tx.Exec(ctx, `DELETE FROM mon_triggers WHERE id = ANY($1)`, gone); err != nil {
		return uuid.Nil, dbErr(err)
	}
	// Rules are updated in place, so what they discovered on the hosts
	// stays and is brought in line at their next run.
	for _, r := range p.rules {
		enabled := r.Enabled == nil || *r.Enabled
		if _, err := tx.Exec(ctx, `INSERT INTO mon_discovery_rules (template_id, key, name, type, delay, lifetime, master_key, params,
			preprocessing, macro_paths, filter, item_prototypes, trigger_prototypes, description, enabled, overrides)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)
			ON CONFLICT (template_id, key) WHERE template_id IS NOT NULL DO UPDATE SET name = $3, type = $4, delay = $5, lifetime = $6,
				master_key = $7, params = $8, preprocessing = $9, macro_paths = $10, filter = $11, item_prototypes = $12,
				trigger_prototypes = $13, description = $14, enabled = $15, overrides = $16`,
			id, r.Key, r.Name, r.Type, r.Delay, r.Lifetime, r.MasterKey, jsParams(r.Params), js(r.Preprocessing), js(r.MacroPaths),
			js(r.Filter), jsPrototypes(r.ItemPrototypes), js(r.TriggerPrototypes), r.Description, enabled, js(r.Overrides)); err != nil {
			return uuid.Nil, fmt.Errorf("ontdekkingsregel %s: %w", r.Key, dbErr(err))
		}
	}
	return id, tx.Commit(ctx)
}

// templateTriggers lists the triggers of a template by name.
func templateTriggers(ctx context.Context, tx pgx.Tx, id uuid.UUID) (map[string]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT name, id FROM mon_triggers WHERE template_id = $1`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]uuid.UUID{}
	for rows.Next() {
		var name string
		var tid uuid.UUID
		if err := rows.Scan(&name, &tid); err != nil {
			return nil, err
		}
		out[name] = tid
	}
	return out, rows.Err()
}

func ruleKeys(rs []DiscoveryRuleInput) []string {
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.Key)
	}
	return out
}

// --- test run ------------------------------------------------------------------------

// Packs lists the template packs that can be imported with Pack.
func Packs() []PackInfo {
	out := []PackInfo{}
	for _, pk := range zabbixpacks.Builtin() {
		out = append(out, PackInfo{Key: pk.Key, Name: pk.Name})
	}
	return out
}

// PackInfo names one importable pack.
type PackInfo struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

// TestRun is the result of trying a template on one host.
type TestRun struct {
	Host     string           `json:"host"`
	Items    []TestRunItem    `json:"items"`
	Triggers []TestRunTrigger `json:"triggers"`
}

// TestRunItem is one item read (or not) during a test run.
type TestRunItem struct {
	Key    string `json:"key"`
	Value  string `json:"value"`
	Error  string `json:"error,omitempty"`
	Status string `json:"status"` // ok, error, later
}

// TestRunTrigger is a trigger evaluated on the values of the test run.
type TestRunTrigger struct {
	Name   string `json:"name"`
	Result string `json:"result"` // problem, ok, unknown
}

// TestTemplate reads the items of a template on a host now and evaluates
// its triggers on the result, without storing anything: to see what an
// imported template would do before linking it.
func (s *Service) TestTemplate(ctx context.Context, templateID, hostID uuid.UUID) (TestRun, error) {
	h, err := s.host(ctx, hostID)
	if err != nil {
		return TestRun{}, err
	}
	d, err := s.GetTemplate(ctx, templateID)
	if err != nil {
		return TestRun{}, err
	}
	run := TestRun{Host: h.Name, Items: []TestRunItem{}, Triggers: []TestRunTrigger{}}
	values := map[string][]Sample{}
	now := time.Now()
	eh := &engHost{id: h.ID, name: h.Name, address: h.Address, nodeID: h.NodeID, macros: h.Macros, templates: []uuid.UUID{templateID}}
	tcfg := &engConfig{templates: map[uuid.UUID]*engTemplate{templateID: {id: templateID, macros: d.Macros}}}
	var builtin *builtinRun
	for _, it := range d.ItemList {
		r := TestRunItem{Key: it.Key}
		switch {
		case isBuiltin(it.Type, it.Key):
			if builtin == nil {
				builtin = s.newBuiltinRun(ctx, now)
			}
			v, err := builtin.value(eh, tcfg.expandKey(eh, it.Key))
			if err != nil {
				r.Status, r.Error = "error", err.Error()
			} else {
				r.Status, r.Value = "ok", v
				values[it.Key] = []Sample{{At: now, Value: v}}
			}
		case proxyTypes[it.Type]:
			res, err := s.Check(ctx, hostID, tcfg.expandKey(eh, it.Key))
			switch {
			case err != nil:
				r.Status, r.Error = "error", err.Error()
			case res.Error != "":
				r.Status, r.Error = "error", res.Error
			default:
				r.Status, r.Value = "ok", res.Value
				values[it.Key] = []Sample{{At: now, Value: res.Value}}
			}
		default:
			// Use what ClusterForge already has, if anything.
			var v string
			err := s.pool.QueryRow(ctx, `SELECT value FROM mon_item_values WHERE host_id = $1 AND key = $2 AND error = ''`, hostID, it.Key).Scan(&v)
			if err == nil {
				r.Status, r.Value = "ok", v
				values[it.Key] = []Sample{{At: now, Value: v}}
			} else {
				r.Status = "later"
			}
		}
		run.Items = append(run.Items, r)
	}
	hist := func(k string) ([]Sample, bool) { v, ok := values[k]; return v, ok }
	host := &engHost{id: h.ID, name: h.Name, macros: h.Macros, templates: []uuid.UUID{templateID}}
	cfg := &engConfig{templates: map[uuid.UUID]*engTemplate{templateID: {id: templateID, macros: d.Macros}}}
	for _, t := range d.TriggerList {
		e, err := ParseExpression(t.Expression)
		res := "unknown"
		if err == nil {
			fired, _, ok := e.Eval(now, now.Add(-24*time.Hour), hist, func(n, c string) (string, bool) { return cfg.macro(host, n, c) })
			if ok && fired {
				res = "problem"
			} else if ok {
				res = "ok"
			}
		}
		run.Triggers = append(run.Triggers, TestRunTrigger{Name: t.Name, Result: res})
	}
	return run, nil
}

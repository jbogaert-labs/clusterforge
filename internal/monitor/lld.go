package monitor

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Low-level discovery (step 17). A discovery rule is read like an item;
// its value is a JSON array of objects with LLD macros ({#FSNAME}: "/").
// For every object that passes the filter, the item and trigger prototypes
// become items and triggers on the host, with the macros filled in. Things
// that are no longer discovered keep their items for the lifetime of the
// rule and are then removed, as in Zabbix.

// Audit log actions of discovery.
const (
	EventDiscoverySaved   = "monitor.discovery_saved"
	EventDiscoveryDeleted = "monitor.discovery_deleted"
)

// lldMaxEntities bounds what one rule may create on a host.
const lldMaxEntities = 1000

// DiscoveryRuleTypes are the item types a rule can be read with.
var DiscoveryRuleTypes = []string{"builtin", "agent", "dependent", "script", "simple", "http", "snmp", "calculated", "ssh", "telnet", "odbc", "ipmi", "jmx"}

// DiscoveryRule makes items and triggers per discovered thing.
type DiscoveryRule struct {
	ID         uuid.UUID  `json:"id"`
	TemplateID *uuid.UUID `json:"template_id"`
	HostID     *uuid.UUID `json:"host_id"`
	DiscoveryRuleInput
	EnabledNow bool `json:"enabled"`
}

// DiscoveryRuleInput is what a user sends to create or change a rule.
type DiscoveryRuleInput struct {
	Key               string         `json:"key"`
	Name              string         `json:"name"`
	Type              string         `json:"type"`
	Delay             string         `json:"delay"`
	Lifetime          string         `json:"lifetime"`
	MasterKey         string         `json:"master_key"`
	Params            map[string]any `json:"params"`
	Preprocessing     []Step         `json:"preprocessing"`
	MacroPaths        []MacroPath    `json:"macro_paths"`
	Filter            LLDFilter      `json:"filter"`
	ItemPrototypes    []ItemInput    `json:"item_prototypes"`
	TriggerPrototypes []TriggerInput `json:"trigger_prototypes"`
	Overrides         []LLDOverride  `json:"overrides"`
	Description       string         `json:"description"`
	Enabled           *bool          `json:"enabled,omitempty"`
}

// MacroPath takes an LLD macro from a JSONPath instead of a field of the
// same name.
type MacroPath struct {
	Macro string `json:"lld_macro"`
	Path  string `json:"path"`
}

// LLDFilter keeps only the discovered things that match.
type LLDFilter struct {
	// EvalType: AND_OR (default: OR within one macro, AND between macros),
	// AND, OR, or FORMULA with Formula such as "A and (B or C)".
	EvalType   string         `json:"evaltype"`
	Formula    string         `json:"formula,omitempty"`
	Conditions []LLDCondition `json:"conditions"`
}

// LLDCondition is one condition of a filter.
type LLDCondition struct {
	Macro string `json:"macro"`
	Value string `json:"value"`
	// Operator: MATCHES_REGEX (default), NOT_MATCHES_REGEX, EXISTS,
	// NOT_EXISTS.
	Operator string `json:"operator"`
	// FormulaID is the letter in a custom formula.
	FormulaID string `json:"formulaid,omitempty"`
}

// DiscoveryState is the last run of a rule on a host.
type DiscoveryState struct {
	RuleID   uuid.UUID `json:"rule_id"`
	RuleName string    `json:"rule_name"`
	Key      string    `json:"key"`
	RanAt    time.Time `json:"ran_at"`
	Error    string    `json:"error"`
	Entities int       `json:"entities"`
	Items    int       `json:"items"`
	Triggers int       `json:"triggers"`
	Lost     int       `json:"lost"`
}

var lldMacro = regexp.MustCompile(`\{#[A-Z0-9_.]+\}`)

func (in *DiscoveryRuleInput) normalize() error {
	in.Key = strings.TrimSpace(in.Key)
	if err := validKey(in.Key); err != nil {
		return err
	}
	if in.Name == "" {
		in.Name = in.Key
	}
	if in.Type == "" {
		in.Type = "agent"
	}
	if err := oneOf("type", in.Type, DiscoveryRuleTypes); err != nil {
		return err
	}
	if (in.Type == "dependent") != (in.MasterKey != "") {
		return invalid("een afhankelijke regel heeft een master_key nodig, een andere geen")
	}
	if in.Delay == "" {
		in.Delay = "1h"
		if in.Type == "dependent" {
			in.Delay = "0"
		}
	}
	if err := validDuration("delay", in.Delay, in.Type == "dependent"); err != nil {
		return err
	}
	if in.Lifetime == "" {
		in.Lifetime = "7d"
	}
	if err := validDuration("lifetime", in.Lifetime, true); err != nil {
		return err
	}
	if in.Params == nil {
		in.Params = map[string]any{}
	}
	if err := validParams(in.Params); err != nil {
		return err
	}
	if in.Preprocessing == nil {
		in.Preprocessing = []Step{}
	}
	if in.MacroPaths == nil {
		in.MacroPaths = []MacroPath{}
	}
	for _, mp := range in.MacroPaths {
		if !lldMacro.MatchString(mp.Macro) || lldMacro.FindString(mp.Macro) != mp.Macro {
			return invalid("ongeldige LLD-macro %q: verwacht {#NAAM}", mp.Macro)
		}
		if _, err := compileJSONPath(mp.Path); err != nil {
			return invalid("%s", err.Error())
		}
	}
	if in.Filter.EvalType == "" {
		in.Filter.EvalType = "AND_OR"
	}
	if err := oneOf("filter.evaltype", in.Filter.EvalType, []string{"AND_OR", "AND", "OR", "FORMULA"}); err != nil {
		return err
	}
	if in.Filter.Conditions == nil {
		in.Filter.Conditions = []LLDCondition{}
	}
	for i := range in.Filter.Conditions {
		c := &in.Filter.Conditions[i]
		if c.Operator == "" {
			c.Operator = "MATCHES_REGEX"
		}
		if err := oneOf("filter.operator", c.Operator, []string{"MATCHES_REGEX", "NOT_MATCHES_REGEX", "EXISTS", "NOT_EXISTS"}); err != nil {
			return err
		}
		if !lldMacro.MatchString(c.Macro) {
			return invalid("filter: ongeldige macro %q", c.Macro)
		}
	}
	if in.Filter.EvalType == "FORMULA" {
		if _, err := parseFormula(in.Filter.Formula); err != nil {
			return err
		}
	}
	if in.ItemPrototypes == nil {
		in.ItemPrototypes = []ItemInput{}
	}
	keys := map[string]bool{}
	for i := range in.ItemPrototypes {
		p := &in.ItemPrototypes[i]
		if err := p.normalize(); err != nil {
			return invalid("item-prototype %s: %s", p.Key, err.Error())
		}
		if !lldMacro.MatchString(p.Key) {
			return invalid("item-prototype %s: de sleutel moet een LLD-macro bevatten", p.Key)
		}
		keys[p.Key] = true
	}
	if in.TriggerPrototypes == nil {
		in.TriggerPrototypes = []TriggerInput{}
	}
	if in.Overrides == nil {
		in.Overrides = []LLDOverride{}
	}
	for i := range in.Overrides {
		if err := in.Overrides[i].normalize(); err != nil {
			return err
		}
	}
	for i := range in.TriggerPrototypes {
		p := &in.TriggerPrototypes[i]
		if err := p.normalizePrototype(); err != nil {
			return invalid("trigger-prototype %s: %s", p.Name, err.Error())
		}
	}
	return nil
}

// --- store ----------------------------------------------------------------------------------

const ruleCols = `id, template_id, host_id, key, name, type, delay, lifetime, master_key, params, preprocessing, macro_paths, filter,
	item_prototypes, trigger_prototypes, overrides, description, enabled`

func scanRule(row pgx.Row) (DiscoveryRule, error) {
	var r DiscoveryRule
	var params, pre, paths, filter, items, triggers, overrides []byte
	if err := row.Scan(&r.ID, &r.TemplateID, &r.HostID, &r.Key, &r.Name, &r.Type, &r.Delay, &r.Lifetime, &r.MasterKey,
		&params, &pre, &paths, &filter, &items, &triggers, &overrides, &r.Description, &r.EnabledNow); err != nil {
		return r, err
	}
	r.Params, r.Preprocessing, r.MacroPaths = map[string]any{}, []Step{}, []MacroPath{}
	r.ItemPrototypes, r.TriggerPrototypes = []ItemInput{}, []TriggerInput{}
	r.Filter.Conditions = []LLDCondition{}
	r.Overrides = []LLDOverride{}
	unjs(overrides, &r.Overrides)
	unjsParams(params, &r.Params)
	unjs(pre, &r.Preprocessing)
	unjs(paths, &r.MacroPaths)
	unjs(filter, &r.Filter)
	unjsPrototypes(items, &r.ItemPrototypes)
	unjs(triggers, &r.TriggerPrototypes)
	return r, nil
}

// ListDiscoveryRules gives the rules of a template.
func (s *Service) ListDiscoveryRules(ctx context.Context, templateID uuid.UUID) ([]DiscoveryRule, error) {
	return s.rules(ctx, `template_id = $1`, templateID)
}

func (s *Service) rules(ctx context.Context, where string, args ...any) ([]DiscoveryRule, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+ruleCols+` FROM mon_discovery_rules WHERE `+where+` ORDER BY key`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DiscoveryRule{}
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CreateDiscoveryRule adds a rule to a template.
func (s *Service) CreateDiscoveryRule(ctx context.Context, actor events.Actor, templateID uuid.UUID, in DiscoveryRuleInput) (DiscoveryRule, error) {
	if err := in.normalize(); err != nil {
		return DiscoveryRule{}, err
	}
	enabled := in.Enabled == nil || *in.Enabled
	r, err := scanRule(s.pool.QueryRow(ctx, `INSERT INTO mon_discovery_rules (template_id, key, name, type, delay, lifetime, master_key, params,
		preprocessing, macro_paths, filter, item_prototypes, trigger_prototypes, description, enabled, overrides)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16) RETURNING `+ruleCols,
		templateID, in.Key, in.Name, in.Type, in.Delay, in.Lifetime, in.MasterKey, jsParams(in.Params), js(in.Preprocessing),
		js(in.MacroPaths), js(in.Filter), jsPrototypes(in.ItemPrototypes), js(in.TriggerPrototypes), in.Description, enabled, js(in.Overrides)))
	if err != nil {
		return r, dbErr(err)
	}
	s.touch(ctx, &templateID)
	s.audit(ctx, actor, "mon_discovery_rule", r.ID, EventDiscoverySaved, map[string]any{"key": r.Key, "new": true})
	return r, nil
}

// UpdateDiscoveryRule changes a rule. What it made stays and is brought in
// line at its next run.
func (s *Service) UpdateDiscoveryRule(ctx context.Context, actor events.Actor, id uuid.UUID, in DiscoveryRuleInput) (DiscoveryRule, error) {
	if err := in.normalize(); err != nil {
		return DiscoveryRule{}, err
	}
	old, err := scanRule(s.pool.QueryRow(ctx, `SELECT `+ruleCols+` FROM mon_discovery_rules WHERE id = $1`, id))
	if err != nil {
		return old, dbErr(err)
	}
	keepRuleSecrets(old.DiscoveryRuleInput, &in)
	enabled := in.Enabled == nil || *in.Enabled
	r, err := scanRule(s.pool.QueryRow(ctx, `UPDATE mon_discovery_rules SET key = $2, name = $3, type = $4, delay = $5, lifetime = $6,
		master_key = $7, params = $8, preprocessing = $9, macro_paths = $10, filter = $11, item_prototypes = $12,
		trigger_prototypes = $13, description = $14, enabled = $15, overrides = $16 WHERE id = $1 RETURNING `+ruleCols,
		id, in.Key, in.Name, in.Type, in.Delay, in.Lifetime, in.MasterKey, jsParams(in.Params), js(in.Preprocessing),
		js(in.MacroPaths), js(in.Filter), jsPrototypes(in.ItemPrototypes), js(in.TriggerPrototypes), in.Description, enabled, js(in.Overrides)))
	if err != nil {
		return r, dbErr(err)
	}
	s.touch(ctx, r.TemplateID)
	s.eng.mu.Lock()
	for ref := range s.eng.due {
		if ref.key == lldDueKey(id) {
			delete(s.eng.due, ref)
		}
	}
	s.eng.mu.Unlock()
	s.audit(ctx, actor, "mon_discovery_rule", r.ID, EventDiscoverySaved, map[string]any{"key": r.Key})
	return r, nil
}

// DeleteDiscoveryRule removes a rule and everything it made.
func (s *Service) DeleteDiscoveryRule(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var key string
	var tpl *uuid.UUID
	if err := s.pool.QueryRow(ctx, `DELETE FROM mon_discovery_rules WHERE id = $1 RETURNING key, template_id`, id).Scan(&key, &tpl); err != nil {
		return dbErr(err)
	}
	s.touch(ctx, tpl)
	s.audit(ctx, actor, "mon_discovery_rule", id, EventDiscoveryDeleted, map[string]any{"key": key})
	return nil
}

// HostDiscovery gives the discovery state of a host.
func (s *Service) HostDiscovery(ctx context.Context, hostID uuid.UUID) ([]DiscoveryState, error) {
	rows, err := s.pool.Query(ctx, `SELECT r.id, r.name, r.key, st.ran_at, st.error, st.entities,
		(SELECT count(*) FROM mon_items i WHERE i.discovered_by = r.id AND i.host_id = st.host_id),
		(SELECT count(*) FROM mon_triggers t WHERE t.discovered_by = r.id AND t.host_id = st.host_id),
		(SELECT count(*) FROM mon_items i WHERE i.discovered_by = r.id AND i.host_id = st.host_id AND i.lost_at IS NOT NULL)
		FROM mon_discovery_state st JOIN mon_discovery_rules r ON r.id = st.rule_id WHERE st.host_id = $1 ORDER BY r.name`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DiscoveryState{}
	for rows.Next() {
		var d DiscoveryState
		if err := rows.Scan(&d.RuleID, &d.RuleName, &d.Key, &d.RanAt, &d.Error, &d.Entities, &d.Items, &d.Triggers, &d.Lost); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// RunDiscoveryNow makes the rules of a host run in the next round.
func (s *Service) RunDiscoveryNow(hostID uuid.UUID) {
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	for ref := range s.eng.due {
		if ref.host == hostID && strings.HasPrefix(ref.key, "lld:") {
			delete(s.eng.due, ref)
		}
	}
}

// --- engine -------------------------------------------------------------------------------

type engRule struct {
	DiscoveryRule
}

func lldDueKey(id uuid.UUID) string { return "lld:" + id.String() }

func (s *Service) loadRules(ctx context.Context, cfg *engConfig) error {
	rules, err := s.rules(ctx, `enabled`)
	if err != nil {
		return err
	}
	for _, r := range rules {
		cfg.rules = append(cfg.rules, &engRule{r})
	}
	return nil
}

// collectDiscovery runs the rules that are due. A dependent rule runs when
// its master item has a new value.
func (s *Service) collectDiscovery(ctx context.Context, cfg *engConfig, now time.Time) {
	type job struct {
		h *engHost
		r *engRule
	}
	var jobs []job
	s.eng.mu.Lock()
	for _, h := range cfg.hosts {
		if h.isCluster || h.mode == "zabbix" {
			continue
		}
		for _, r := range cfg.rules {
			if !applies(h, r.TemplateID, r.HostID) {
				continue
			}
			ref := itemRef{h.id, lldDueKey(r.ID)}
			if d, ok := s.eng.due[ref]; ok && now.Before(d) {
				continue
			}
			delay := cfg.delay(h, r.Delay)
			if r.Type == "dependent" || (r.Type == "agent" && h.monAgent && h.nodeID == nil) {
				delay = time.Minute // look at the master or the sent value every minute
			}
			s.eng.due[ref] = now.Add(delay)
			jobs = append(jobs, job{h, r})
		}
	}
	s.eng.mu.Unlock()
	for _, j := range jobs {
		value, err := s.readRule(ctx, cfg, j.h, j.r, now)
		if errors.Is(err, errNoNewValue) {
			continue
		}
		var n int
		if err == nil {
			n, err = s.applyDiscovery(ctx, cfg, j.h, j.r, value, now)
		}
		errText := ""
		if err != nil {
			errText = err.Error()
			// Not only after the delay (often an hour): a new device has no
			// proxy yet in its first round, and a node may just restart.
			wait := discoveryRetry
			var silent proxySilent
			if errors.As(err, &silent) || errors.Is(err, errNoProxyYet) || errors.Is(err, errAgentTooOld) {
				wait = time.Minute
			}
			s.retryWithin(itemRef{j.h.id, lldDueKey(j.r.ID)}, now, wait)
			s.log.Debug("monitoring: discovery failed", "rule", j.r.Key, "host", j.h.name, "err", err)
		}
		_, _ = s.pool.Exec(ctx, `INSERT INTO mon_discovery_state (rule_id, host_id, ran_at, error, entities) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (rule_id, host_id) DO UPDATE SET ran_at = $3, error = $4, entities = CASE WHEN $4 = '' THEN $5 ELSE mon_discovery_state.entities END`,
			j.r.ID, j.h.id, now, errText, n)
	}
}

var errNoNewValue = errors.New("geen nieuwe waarde")

var errNoProxyYet = errors.New("geen proxy voor deze host")

// proxySilent is the error of a proxy, by name, that does not answer.
type proxySilent string

func (p proxySilent) Error() string { return "proxy " + string(p) + " antwoordt niet" }

// discoveryRetry is how soon a discovery that failed runs again.
const discoveryRetry = 5 * time.Minute

// readRule reads the value of a rule like an item, then applies its
// preprocessing.
func (s *Service) readRule(ctx context.Context, cfg *engConfig, h *engHost, r *engRule, now time.Time) (string, error) {
	key := cfg.expandKey(h, r.Key)
	var raw string
	switch {
	case r.Type == "dependent":
		s.eng.mu.Lock()
		hist := s.eng.history[h.id][r.MasterKey]
		ref := itemRef{h.id, "lldmaster:" + r.ID.String()}
		seen := s.eng.due[ref]
		var latest Sample
		if len(hist) > 0 {
			latest = hist[0]
		}
		if len(hist) == 0 || !latest.At.After(seen) {
			s.eng.mu.Unlock()
			return "", errNoNewValue
		}
		s.eng.due[ref] = latest.At
		s.eng.mu.Unlock()
		raw = latest.Value
	case isBuiltin(r.Type, key) || (r.Type == "builtin"):
		v, err := s.newBuiltinRun(ctx, now).value(h, key)
		if err != nil {
			return "", err
		}
		raw = v
	case r.Type == "agent" && h.nodeID == nil && h.monAgent:
		v, err := s.sentDiscovery(h.id, r.ID)
		if err != nil {
			return "", err
		}
		raw = v
	case r.Type == "agent":
		if h.nodeID == nil {
			return "", errors.New("agent-regel op een host zonder ClusterForge-agent")
		}
		if s.agentItems == nil {
			return "", errAgentTooOld
		}
		c, cancel := context.WithTimeout(ctx, agentItemsTimeout)
		res, err := s.agentItems(c, *h.nodeID, protocolItems(key))
		cancel()
		switch {
		case err != nil:
			return "", agentItemsError(err)
		case res.Error != "":
			return "", errors.New(res.Error)
		case len(res.Results) != 1:
			return "", errors.New("geen antwoord voor dit item")
		case res.Results[0].Error != "":
			// A key an older agent does not know yet: say what helps.
			if why := agentNA(key, res.Results[0]); why != "" {
				return "", errors.New(why)
			}
			return "", errors.New(res.Results[0].Error)
		}
		raw = res.Results[0].Value
	case proxyTypes[r.Type]:
		nc := s.conn()
		if nc == nil || h.proxy == "" {
			return "", errNoProxyYet
		}
		var params map[string]any
		if len(r.Params) > 0 {
			params, _ = cfg.expandParams(h, r.Params).(map[string]any)
		}
		switch r.Type {
		case "snmp":
			params = cfg.withSNMP(h, params)
		case "ipmi":
			params = cfg.withIPMI(h, params)
		case "jmx":
			params = cfg.withJMX(h, params)
		case "simple":
			if strings.HasPrefix(key, "vmware.") {
				params = cfg.withVMware(h, params)
			}
		}
		res, err := s.checkWith(ctx, nc, h.proxy, CheckRequest{Key: key, Address: h.address, Timeout: checkTimeout(key, params), Params: params})
		if err != nil {
			return "", err
		}
		if res.Error != "" {
			return "", errors.New(res.Error)
		}
		raw = res.Value
	default:
		return "", fmt.Errorf("regeltype %s wordt nog niet gelezen", r.Type)
	}
	return lldPreprocess(r.Preprocessing, raw, func(n string) string { return expandMacros(cfg, h, n) })
}

// expandMacros fills user macros in a preprocessing parameter.
func expandMacros(cfg *engConfig, h *engHost, s string) string {
	return userMacro.ReplaceAllStringFunc(s, func(m string) string {
		sm := macroRe.FindStringSubmatch(m)
		if sm == nil {
			return m
		}
		if v, ok := cfg.macro(h, "{$"+sm[1]+"}", sm[2]); ok {
			return v
		}
		return m
	})
}

// lldPreprocess applies the preprocessing a discovery rule may have. The
// full set of steps comes with the item preprocessing (step 20); here the
// ones discovery rules use.
func lldPreprocess(steps []Step, v string, expand func(string) string) (string, error) {
	for _, st := range steps {
		p := func(i int) string {
			if i < len(st.Parameters) {
				return expand(st.Parameters[i])
			}
			return ""
		}
		var err error
		switch st.Type {
		case "JSONPATH":
			v, err = queryJSON(v, p(0))
		case "DISCARD_UNCHANGED_HEARTBEAT", "DISCARD_UNCHANGED":
			// Discovery runs on its own interval; nothing to discard.
		case "CHECK_NOT_SUPPORTED":
			// Only for a read that failed, and this one gave a value.
		case "STR_REPLACE":
			v = strings.ReplaceAll(v, p(0), p(1))
		case "TRIM":
			v = strings.Trim(v, p(0))
		case "REGEX":
			var re *regexp.Regexp
			if re, err = regexp.Compile(p(0)); err == nil {
				m := re.FindStringSubmatch(v)
				if m == nil {
					err = errors.New("reguliere expressie vindt niets")
				} else {
					v = expandGroups(p(1), m)
				}
			}
		default:
			if pre, ok := preprocessors[st.Type]; ok {
				v, err = pre(st, v, expand)
			} else {
				err = fmt.Errorf("preprocessing %s wordt nog niet ondersteund", st.Type)
			}
		}
		if err != nil {
			if st.ErrorHandler == "DISCARD_VALUE" {
				return "", errNoNewValue
			}
			return "", fmt.Errorf("preprocessing %s: %w", st.Type, err)
		}
	}
	return v, nil
}

// preprocessors are extra preprocessing steps (step 20 adds them).
var preprocessors = map[string]func(st Step, v string, expand func(string) string) (string, error){}

// expandGroups fills \0..\9 with the groups of a match.
func expandGroups(tpl string, m []string) string {
	var b strings.Builder
	for i := 0; i < len(tpl); i++ {
		if tpl[i] == '\\' && i+1 < len(tpl) && tpl[i+1] >= '0' && tpl[i+1] <= '9' {
			if k := int(tpl[i+1] - '0'); k < len(m) {
				b.WriteString(m[k])
			}
			i++
			continue
		}
		b.WriteByte(tpl[i])
	}
	return b.String()
}

// parseLLD reads a discovery value: an array of objects, or the older
// {"data": [...]} form. The macros come from fields with the macro name and
// from the macro paths.
func parseLLD(value string, paths []MacroPath) ([]map[string]string, error) {
	root, err := decodeJSON(value)
	if err != nil {
		return nil, err
	}
	if m, ok := root.(map[string]any); ok {
		if d, ok := m["data"]; ok {
			root = d
		}
	}
	arr, ok := root.([]any)
	if !ok {
		return nil, errors.New("ontdekking verwacht een JSON-array van objecten")
	}
	compiled := make([]*jsonPath, len(paths))
	for i, mp := range paths {
		if compiled[i], err = compileJSONPath(mp.Path); err != nil {
			return nil, err
		}
	}
	out := make([]map[string]string, 0, len(arr))
	for _, row := range arr {
		obj, ok := row.(map[string]any)
		if !ok {
			continue
		}
		macros := map[string]string{}
		for k, v := range obj {
			if strings.HasPrefix(k, "{#") && strings.HasSuffix(k, "}") {
				macros[k] = jsonText(v)
			}
		}
		for i, mp := range paths {
			if v, err := compiled[i].eval(obj); err == nil {
				macros[mp.Macro] = jsonText(v)
			}
		}
		out = append(out, macros)
	}
	return out, nil
}

// --- filter -------------------------------------------------------------------------------

// globalRegexps are the Zabbix global regular expressions templates refer
// to with @name: each line must match (true) or must not match (false).
var globalRegexps = map[string][]struct {
	re   string
	want bool
}{
	"File systems for discovery": {{`^(btrfs|ext2|ext3|ext4|reiser|xfs|ffs|ufs|jfs|jfs2|vxfs|hfs|apfs|refs|ntfs|fat32|zfs)$`, true}},
	"Network interfaces for discovery": {
		{`^Software Loopback Interface`, false}, {`^(In)?[Ll]oop[Bb]ack[0-9._]*$`, false}, {`^NULL[0-9.]*$`, false},
		{`^[Ll]o[0-9.]*$`, false}, {`^[Ss]ystem$`, false}, {`^Nu[0-9.]*$`, false},
	},
	"Storage devices for SNMP discovery":           {{`^(Physical memory|Virtual memory|Memory buffers|Cached memory|Swap space)$`, false}},
	"Windows service names for discovery":          {{`^(MMCSS|gupdate|SysmonLog|clr_optimization_v2.0.50727_32|clr_optimization_v4.0.30319_32)$`, false}},
	"Windows service startup states for discovery": {{`^(automatic|automatic delayed)$`, true}},
}

// regexMatch matches a value against a regular expression or an @global
// expression.
func regexMatch(pattern, v string) (bool, error) {
	if name, ok := strings.CutPrefix(pattern, "@"); ok {
		g, ok := globalRegexps[name]
		if !ok {
			return false, fmt.Errorf("globale reguliere expressie %q is onbekend", name)
		}
		for _, e := range g {
			if regexp.MustCompile(e.re).MatchString(v) != e.want {
				return false, nil
			}
		}
		return true, nil
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return false, fmt.Errorf("ongeldige reguliere expressie %q", pattern)
	}
	return re.MatchString(v), nil
}

// matches says whether a discovered thing passes the filter.
func (f LLDFilter) matches(macros map[string]string, expand func(string) string) (bool, error) {
	if len(f.Conditions) == 0 {
		return true, nil
	}
	results := make([]bool, len(f.Conditions))
	for i, c := range f.Conditions {
		v, ok := macros[c.Macro]
		switch c.Operator {
		case "EXISTS":
			results[i] = ok
		case "NOT_EXISTS":
			results[i] = !ok
		default:
			if !ok {
				// Zabbix: a condition on a macro the row lacks fails the row.
				results[i] = false
				continue
			}
			m, err := regexMatch(expand(c.Value), v)
			if err != nil {
				return false, err
			}
			results[i] = m == (c.Operator != "NOT_MATCHES_REGEX")
		}
	}
	switch f.EvalType {
	case "AND":
		for _, r := range results {
			if !r {
				return false, nil
			}
		}
		return true, nil
	case "OR":
		for _, r := range results {
			if r {
				return true, nil
			}
		}
		return false, nil
	case "FORMULA":
		e, err := parseFormula(f.Formula)
		if err != nil {
			return false, err
		}
		byID := map[string]bool{}
		for i, c := range f.Conditions {
			byID[c.FormulaID] = results[i]
		}
		return e.eval(byID), nil
	}
	// AND_OR: OR within the conditions on one macro, AND between macros.
	groups := map[string]bool{}
	for i, c := range f.Conditions {
		groups[c.Macro] = groups[c.Macro] || results[i]
	}
	for _, ok := range groups {
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// formula is a parsed custom filter formula: A and (B or not C).
type formula struct {
	op          string // and, or, not, id
	id          string
	left, right *formula
}

func parseFormula(s string) (*formula, error) {
	toks := strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ").Replace(s))
	if len(toks) == 0 {
		return nil, invalid("filter: formule ontbreekt")
	}
	pos := 0
	var parseOr, parseAnd, parseUnary func() (*formula, error)
	parseUnary = func() (*formula, error) {
		if pos >= len(toks) {
			return nil, invalid("filter: formule %q is onvolledig", s)
		}
		t := toks[pos]
		pos++
		switch {
		case t == "not":
			x, err := parseUnary()
			return &formula{op: "not", left: x}, err
		case t == "(":
			x, err := parseOr()
			if err != nil {
				return nil, err
			}
			if pos >= len(toks) || toks[pos] != ")" {
				return nil, invalid("filter: formule %q: ) ontbreekt", s)
			}
			pos++
			return x, nil
		case regexp.MustCompile(`^[A-Z]+$`).MatchString(t):
			return &formula{op: "id", id: t}, nil
		}
		return nil, invalid("filter: formule %q: onverwacht %q", s, t)
	}
	parseAnd = func() (*formula, error) {
		x, err := parseUnary()
		for err == nil && pos < len(toks) && toks[pos] == "and" {
			pos++
			var y *formula
			y, err = parseUnary()
			x = &formula{op: "and", left: x, right: y}
		}
		return x, err
	}
	parseOr = func() (*formula, error) {
		x, err := parseAnd()
		for err == nil && pos < len(toks) && toks[pos] == "or" {
			pos++
			var y *formula
			y, err = parseAnd()
			x = &formula{op: "or", left: x, right: y}
		}
		return x, err
	}
	f, err := parseOr()
	if err == nil && pos != len(toks) {
		err = invalid("filter: formule %q: onverwacht %q", s, toks[pos])
	}
	return f, err
}

func (f *formula) eval(v map[string]bool) bool {
	switch f.op {
	case "and":
		return f.left.eval(v) && f.right.eval(v)
	case "or":
		return f.left.eval(v) || f.right.eval(v)
	case "not":
		return !f.left.eval(v)
	}
	return v[f.id]
}

// --- macros in prototypes -----------------------------------------------------------------

// fillLLD replaces the LLD macros in a text.
func fillLLD(s string, macros map[string]string) string {
	return lldMacro.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := macros[m]; ok {
			return v
		}
		return m
	})
}

// fillLLDKey replaces the LLD macros in an item key or an expression. A
// value that stands as a whole key parameter and holds a comma, a bracket,
// a quote or leading spaces is quoted, as Zabbix does; inside quotes only
// the quotes of the value are escaped.
func fillLLDKey(s string, macros map[string]string) string {
	var b strings.Builder
	depth, quoted := 0, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '{' && i+1 < len(s) && s[i+1] == '#' {
			if end := strings.IndexByte(s[i:], '}'); end > 0 {
				name := s[i : i+end+1]
				if v, ok := macros[name]; ok && lldMacro.MatchString(name) {
					switch {
					case quoted:
						b.WriteString(strings.ReplaceAll(v, `"`, `\"`))
					case depth > 0 && wholeParam(s, i, i+end+1) && needsQuote(v):
						b.WriteString(`"` + strings.ReplaceAll(v, `"`, `\"`) + `"`)
					default:
						b.WriteString(v)
					}
					i += end
					continue
				}
			}
		}
		switch {
		case c == '\\' && quoted && i+1 < len(s):
			b.WriteByte(c)
			i++
			c = s[i]
		case c == '"':
			quoted = !quoted
		case !quoted && c == '[':
			depth++
		case !quoted && c == ']' && depth > 0:
			depth--
		}
		b.WriteByte(c)
	}
	return b.String()
}

func wholeParam(s string, start, end int) bool {
	before := strings.TrimRight(s[:start], " ")
	after := strings.TrimLeft(s[end:], " ")
	return (strings.HasSuffix(before, "[") || strings.HasSuffix(before, ",")) &&
		(strings.HasPrefix(after, "]") || strings.HasPrefix(after, ","))
}

func needsQuote(v string) bool {
	return strings.ContainsAny(v, `,]"[`) || strings.HasPrefix(v, " ")
}

func fillTags(ts []Tag, macros map[string]string) []Tag {
	out := make([]Tag, 0, len(ts))
	for _, t := range ts {
		out = append(out, Tag{Tag: fillLLD(t.Tag, macros), Value: fillLLD(t.Value, macros)})
	}
	return out
}

func fillSteps(st []Step, macros map[string]string) []Step {
	out := make([]Step, 0, len(st))
	for _, s := range st {
		ps := make([]string, len(s.Parameters))
		for i, p := range s.Parameters {
			ps[i] = fillLLD(p, macros)
		}
		out = append(out, Step{Type: s.Type, Parameters: ps, ErrorHandler: s.ErrorHandler})
	}
	return out
}

func fillParams(p map[string]any, macros map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range p {
		if s, ok := v.(string); ok {
			out[k] = fillLLD(s, macros)
		} else {
			out[k] = v
		}
	}
	return out
}

// lldLifetime resolves the lifetime of a rule; 0 removes lost things at
// once, a value that cannot be read keeps them for seven days.
func lldLifetime(cfg *engConfig, h *engHost, v string) time.Duration {
	if m := macroRe.FindStringSubmatch(v); m != nil {
		if x, ok := cfg.macro(h, "{$"+m[1]+"}", m[2]); ok {
			v = x
		}
	}
	f, ok := parseNumber(v)
	if !ok || f < 0 {
		return 7 * 24 * time.Hour
	}
	return time.Duration(f * float64(time.Second))
}

func protocolItems(key string) protocol.ItemsRequest {
	return protocol.ItemsRequest{Items: []protocol.ItemQuery{{Key: key}}}
}

// --- applying -------------------------------------------------------------------------------

// applyDiscovery makes the items and triggers for the discovered things
// and marks or removes what is gone. It gives the number of things kept.
func (s *Service) applyDiscovery(ctx context.Context, cfg *engConfig, h *engHost, r *engRule, value string, now time.Time) (int, error) {
	rows, err := parseLLD(value, r.MacroPaths)
	if err != nil {
		return 0, err
	}
	expand := func(v string) string { return expandMacros(cfg, h, v) }
	var kept []map[string]string
	for _, m := range rows {
		ok, err := r.Filter.matches(m, expand)
		if err != nil {
			return 0, err
		}
		if ok {
			kept = append(kept, m)
		}
	}
	if len(kept) > lldMaxEntities {
		return 0, fmt.Errorf("%d dingen ontdekt; meer dan %d per regel wordt niet aangemaakt", len(kept), lldMaxEntities)
	}

	items := map[string]ItemInput{}
	triggers := map[string]TriggerInput{}
	for _, m := range kept {
		ops := overridesFor(r.Overrides, m, expand)
		for _, p := range r.ItemPrototypes {
			it := p
			if !overrideItem(ops, p.Name, &it, expand) {
				continue
			}
			it.Key = fillLLDKey(p.Key, m)
			if lldMacro.MatchString(it.Key) {
				continue // a macro this thing does not have
			}
			it.Name = fillLLD(p.Name, m)
			it.Description = fillLLD(p.Description, m)
			it.Units = fillLLD(p.Units, m)
			if p.MasterKey != "" {
				it.MasterKey = fillLLDKey(p.MasterKey, m)
			}
			it.Tags = fillTags(p.Tags, m)
			it.Preprocessing = fillSteps(p.Preprocessing, m)
			it.Params = fillParams(p.Params, m)
			if err := validKey(it.Key); err != nil {
				continue
			}
			items[it.Key] = it
		}
		for _, p := range r.TriggerPrototypes {
			t := p
			if !overrideTrigger(ops, p.Name, &t, expand) {
				continue
			}
			t.Name = fillLLD(p.Name, m)
			t.Expression = fillLLDKey(p.Expression, m)
			t.RecoveryExpression = fillLLDKey(p.RecoveryExpression, m)
			t.Description = fillLLD(p.Description, m)
			t.Tags = fillTags(p.Tags, m)
			deps := make([]string, 0, len(p.DependsOn))
			for _, d := range p.DependsOn {
				deps = append(deps, fillLLD(d, m))
			}
			t.DependsOn = deps
			if lldMacro.MatchString(t.Name + t.Expression) {
				continue
			}
			if _, err := ParseExpression(t.Expression); err != nil {
				continue
			}
			triggers[t.Name] = t
		}
	}
	return len(kept), s.writeDiscovered(ctx, cfg, h, r, items, triggers, now)
}

// writeDiscovered brings the host in line with what the rule found, in one
// transaction. An item or trigger with the same key or name that the user
// made on the host stays untouched.
func (s *Service) writeDiscovered(ctx context.Context, cfg *engConfig, h *engHost, r *engRule, items map[string]ItemInput, triggers map[string]TriggerInput, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	keys := make([]string, 0, len(items))
	for k := range items {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	// Dependent items need their master first.
	sort.SliceStable(keys, func(i, j int) bool { return items[keys[i]].MasterKey == "" && items[keys[j]].MasterKey != "" })
	for _, k := range keys {
		it := items[k]
		enabled := it.Enabled == nil || *it.Enabled
		if _, err := tx.Exec(ctx, `INSERT INTO mon_items (host_id, key, name, type, value_type, delay, history, trends, units, master_key,
			params, preprocessing, valuemap, tags, description, enabled, discovered_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
			ON CONFLICT (host_id, key) WHERE host_id IS NOT NULL DO UPDATE SET name = $3, type = $4, value_type = $5, delay = $6, history = $7,
				trends = $8, units = $9, master_key = $10, params = $11, preprocessing = $12, valuemap = $13, tags = $14,
				description = $15, enabled = $16, lost_at = NULL
				WHERE mon_items.discovered_by = $17`,
			h.id, it.Key, it.Name, it.Type, it.ValueType, it.Delay, it.History, it.Trends, it.Units, it.MasterKey,
			jsParams(it.Params), js(it.Preprocessing), it.ValueMap, js(it.Tags), it.Description, enabled, r.ID); err != nil {
			return fmt.Errorf("item %s: %w", it.Key, dbErr(err))
		}
	}
	for name, t := range triggers {
		enabled := t.Enabled == nil || *t.Enabled
		if _, err := tx.Exec(ctx, `INSERT INTO mon_triggers (host_id, name, expression, recovery_expression, severity, scope, depends_on,
			manual_close, tags, description, enabled, discovered_by)
			VALUES ($1, $2, $3, $4, $5, 'host', $6, $7, $8, $9, $10, $11)
			ON CONFLICT (host_id, name) WHERE host_id IS NOT NULL DO UPDATE SET expression = $3, recovery_expression = $4, severity = $5,
				depends_on = $6, manual_close = $7, tags = $8, description = $9, enabled = $10, lost_at = NULL
				WHERE mon_triggers.discovered_by = $11`,
			h.id, name, t.Expression, t.RecoveryExpression, *t.Severity, js(t.DependsOn), t.ManualClose, js(t.Tags), t.Description, enabled, r.ID); err != nil {
			return fmt.Errorf("trigger %s: %w", name, dbErr(err))
		}
	}
	// What was not found this time is lost; after the lifetime it goes.
	lifetime := lldLifetime(cfg, h, r.Lifetime)
	for _, tbl := range []struct{ table, col string }{{"mon_items", "key"}, {"mon_triggers", "name"}} {
		found := keys
		if tbl.table == "mon_triggers" {
			found = make([]string, 0, len(triggers))
			for n := range triggers {
				found = append(found, n)
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE `+tbl.table+` SET lost_at = $3 WHERE host_id = $1 AND discovered_by = $2 AND lost_at IS NULL
			AND NOT (`+tbl.col+` = ANY($4))`, h.id, r.ID, now, found); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM `+tbl.table+` WHERE host_id = $1 AND discovered_by = $2 AND lost_at IS NOT NULL
			AND lost_at <= $3`, h.id, r.ID, now.Add(-lifetime)); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

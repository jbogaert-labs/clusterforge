package monitor

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// LLDOverride changes prototypes for the discovered things that match its
// filter, as Zabbix overrides do. Overrides run in Step order; Stop ends
// the list for a thing once this override matched.
type LLDOverride struct {
	Name       string         `json:"name"`
	Step       int            `json:"step"`
	Stop       bool           `json:"stop"`
	Filter     LLDFilter      `json:"filter"`
	Operations []LLDOperation `json:"operations"`
}

// LLDOperation selects prototypes by name and changes them. Object is
// item_prototype or trigger_prototype; Operator is EQUAL, NOT_EQUAL, LIKE,
// NOT_LIKE, REGEXP or NOT_REGEXP on the prototype name.
type LLDOperation struct {
	Object   string `json:"object"`
	Operator string `json:"operator"`
	Value    string `json:"value"`
	// Discover false skips the prototype for this thing.
	Discover *bool `json:"discover,omitempty"`
	Enabled  *bool `json:"enabled,omitempty"`
	// Severity of a trigger prototype, 0-5.
	Severity *int   `json:"severity,omitempty"`
	Delay    string `json:"delay,omitempty"`
	History  string `json:"history,omitempty"`
	Tags     []Tag  `json:"tags,omitempty"`
}

var lldOperators = map[string]bool{"": true, "EQUAL": true, "NOT_EQUAL": true, "LIKE": true, "NOT_LIKE": true, "REGEXP": true, "NOT_REGEXP": true}

func (o *LLDOverride) normalize() error {
	if o.Filter.Conditions == nil {
		o.Filter.Conditions = []LLDCondition{}
	}
	if o.Filter.EvalType == "" {
		o.Filter.EvalType = "AND_OR"
	}
	if err := oneOf("override filter.evaltype", o.Filter.EvalType, []string{"AND_OR", "AND", "OR", "FORMULA"}); err != nil {
		return err
	}
	if o.Filter.EvalType == "FORMULA" {
		if _, err := parseFormula(o.Filter.Formula); err != nil {
			return invalid("override %s: %s", o.Name, err.Error())
		}
	}
	if o.Operations == nil {
		o.Operations = []LLDOperation{}
	}
	for i := range o.Operations {
		op := &o.Operations[i]
		if op.Object != "item_prototype" && op.Object != "trigger_prototype" {
			return invalid("override %s: object moet item_prototype of trigger_prototype zijn", o.Name)
		}
		if !lldOperators[op.Operator] {
			return invalid("override %s: onbekende operator %s", o.Name, op.Operator)
		}
		if strings.HasSuffix(op.Operator, "REGEXP") && !strings.HasPrefix(op.Value, "@") {
			if _, err := regexp.Compile(op.Value); err != nil {
				return invalid("override %s: %s", o.Name, err.Error())
			}
		}
		if op.Severity != nil && (*op.Severity < 0 || *op.Severity > 5) {
			return invalid("override %s: ernst moet 0-5 zijn", o.Name)
		}
	}
	return nil
}

// selects says whether an operation applies to a prototype name.
func (op LLDOperation) selects(name string, expand func(string) string) bool {
	switch op.Operator {
	case "", "EQUAL":
		return name == op.Value
	case "NOT_EQUAL":
		return name != op.Value
	case "LIKE":
		return strings.Contains(name, op.Value)
	case "NOT_LIKE":
		return !strings.Contains(name, op.Value)
	case "REGEXP", "NOT_REGEXP":
		ok, err := regexMatch(expand(op.Value), name)
		if err != nil {
			return false
		}
		return ok == (op.Operator == "REGEXP")
	}
	return false
}

// overridesFor gives the operations that apply to one discovered thing.
func overridesFor(ovs []LLDOverride, macros map[string]string, expand func(string) string) []LLDOperation {
	if len(ovs) == 0 {
		return nil
	}
	sorted := append([]LLDOverride(nil), ovs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Step < sorted[j].Step })
	var out []LLDOperation
	for _, o := range sorted {
		if len(o.Filter.Conditions) > 0 {
			ok, err := o.Filter.matches(macros, expand)
			if err != nil || !ok {
				continue
			}
		}
		out = append(out, o.Operations...)
		if o.Stop {
			break
		}
	}
	return out
}

// overrideItem applies the operations to an item prototype; false means
// the item is not made for this thing. Later operations win.
func overrideItem(ops []LLDOperation, protoName string, it *ItemInput, expand func(string) string) bool {
	keep := true
	for _, op := range ops {
		if op.Object != "item_prototype" || !op.selects(protoName, expand) {
			continue
		}
		if op.Discover != nil {
			keep = *op.Discover
		}
		if op.Enabled != nil {
			e := *op.Enabled
			it.Enabled = &e
		}
		if op.Delay != "" {
			it.Delay = op.Delay
		}
		if op.History != "" {
			it.History = op.History
		}
		it.Tags = append(it.Tags, op.Tags...)
	}
	return keep
}

// overrideTrigger is overrideItem for a trigger prototype.
func overrideTrigger(ops []LLDOperation, protoName string, t *TriggerInput, expand func(string) string) bool {
	keep := true
	for _, op := range ops {
		if op.Object != "trigger_prototype" || !op.selects(protoName, expand) {
			continue
		}
		if op.Discover != nil {
			keep = *op.Discover
		}
		if op.Enabled != nil {
			e := *op.Enabled
			t.Enabled = &e
		}
		if op.Severity != nil {
			sv := *op.Severity
			t.Severity = &sv
		}
		t.Tags = append(t.Tags, op.Tags...)
	}
	return keep
}

// zbxOverride is an override in a Zabbix export.
type zbxOverride struct {
	Name   string `yaml:"name"`
	Step   string `yaml:"step"`
	Stop   string `yaml:"stop"`
	Filter struct {
		EvalType   string `yaml:"evaltype"`
		Formula    string `yaml:"formula"`
		Conditions []struct {
			Macro     string `yaml:"macro"`
			Value     string `yaml:"value"`
			Operator  string `yaml:"operator"`
			FormulaID string `yaml:"formulaid"`
		} `yaml:"conditions"`
	} `yaml:"filter"`
	Operations []struct {
		Object   string `yaml:"operationobject"`
		Operator string `yaml:"operator"`
		Value    string `yaml:"value"`
		Discover string `yaml:"discover"`
		Status   string `yaml:"status"`
		Severity string `yaml:"severity"`
		Delay    string `yaml:"delay"`
		History  string `yaml:"history"`
		Tags     []Tag  `yaml:"tags"`
	} `yaml:"operations"`
}

// zbxOverrideInput turns an exported override into one of ClusterForge;
// dropped counts operations on graph and host prototypes.
func zbxOverrideInput(o zbxOverride) (LLDOverride, int) {
	step, _ := strconv.Atoi(o.Step)
	out := LLDOverride{Name: o.Name, Step: step, Stop: o.Stop == "STOP_FILTER_MATCHED", Operations: []LLDOperation{}}
	out.Filter.EvalType, out.Filter.Formula = o.Filter.EvalType, o.Filter.Formula
	out.Filter.Conditions = []LLDCondition{}
	for _, c := range o.Filter.Conditions {
		out.Filter.Conditions = append(out.Filter.Conditions, LLDCondition{Macro: c.Macro, Value: c.Value, Operator: c.Operator, FormulaID: c.FormulaID})
	}
	dropped := 0
	for _, op := range o.Operations {
		var obj string
		switch op.Object {
		case "", "ITEM_PROTOTYPE":
			obj = "item_prototype"
		case "TRIGGER_PROTOTYPE":
			obj = "trigger_prototype"
		default:
			dropped++
			continue
		}
		x := LLDOperation{Object: obj, Operator: op.Operator, Value: op.Value, Delay: op.Delay, History: op.History, Tags: op.Tags}
		switch op.Discover {
		case "DISCOVER":
			x.Discover = new(true)
		case "NO_DISCOVER":
			x.Discover = new(false)
		}
		switch op.Status {
		case "ENABLED":
			x.Enabled = new(true)
		case "DISABLED":
			x.Enabled = new(false)
		}
		if p, ok := zbxPriorities[op.Severity]; ok && op.Severity != "" {
			x.Severity = &p
		}
		out.Operations = append(out.Operations, x)
	}
	return out, dropped
}

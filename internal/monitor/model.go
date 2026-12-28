// Package monitor is the monitoring plugin (plan 20/12): ClusterForge's own
// Zabbix-style monitoring. Phase 1 runs next to Zabbix: templates with items
// and triggers, hosts (ClusterForge nodes and devices without an agent),
// problems, and later the cf-monproxy containers that store the values.
//
// The model follows the Zabbix export format (key, delay, history,
// value_type, expression, severity 0-5) so an imported template keeps its
// meaning. Values never go into PostgreSQL: numbers go to VictoriaMetrics
// and text and logs to VictoriaLogs.
package monitor

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Plugin is the key in the plugin catalog.
const Plugin = "clusterforge-monitoring"

// Audit log actions of the plugin.
const (
	EventTemplateSaved      = "monitor.template_saved"
	EventTemplateDeleted    = "monitor.template_deleted"
	EventItemSaved          = "monitor.item_saved"
	EventItemDeleted        = "monitor.item_deleted"
	EventTriggerSaved       = "monitor.trigger_saved"
	EventTriggerDeleted     = "monitor.trigger_deleted"
	EventLinkSaved          = "monitor.link_saved"
	EventLinkDeleted        = "monitor.link_deleted"
	EventHostSaved          = "monitor.host_saved"
	EventHostDeleted        = "monitor.host_deleted"
	EventProxyDeleted       = "monitor.proxy_deleted"
	EventProxyLost          = "monitor.proxy_lost"
	EventProxyKeyEnrolled   = "monitor.proxy_key_enrolled"
	EventProxyKeyPending    = "monitor.proxy_key_pending"
	EventProxyKeyApproved   = "monitor.proxy_key_approved"
	EventProxyKeyRevoked    = "monitor.proxy_key_revoked"
	EventProxySecuritySaved = "monitor.proxy_security_saved"
	EventSSHHostKeyChanged  = "monitor.ssh_host_key_changed"
	EventSSHHostKeyTrusted  = "monitor.ssh_host_key_trusted"
	EventSenderCertIssued   = "monitor.sender_cert_issued"
	EventSenderCertRevoked  = "monitor.sender_cert_revoked"
	EventSenderTLSSaved     = "monitor.sender_tls_saved"
	EventProxyBack          = "monitor.proxy_back"
)

var (
	// ErrNotFound: no such template, item, trigger, link or host.
	ErrNotFound = errors.New("niet gevonden")
	// ErrConflict: the name or key is already in use.
	ErrConflict = errors.New("bestaat al")
	// ErrBuiltin: built-in templates and node hosts cannot be deleted.
	ErrBuiltin = errors.New("ingebouwd: kan niet verwijderd worden")
)

// ValidationError is input that cannot be stored; the message says why.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

// StaleError is an approval of something that changed after it was shown.
type StaleError struct{ Msg string }

func (e *StaleError) Error() string { return e.Msg }

func stale(format string, a ...any) error { return &StaleError{Msg: fmt.Sprintf(format, a...)} }

func invalid(format string, a ...any) error { return &ValidationError{Msg: fmt.Sprintf(format, a...)} }

// Tag is a Zabbix-style tag.
type Tag struct {
	Tag   string `json:"tag"`
	Value string `json:"value"`
}

// Macro is a user macro such as {$DISK.PFREE.MIN}.
type Macro struct {
	Macro       string `json:"macro"`
	Value       string `json:"value"`
	Description string `json:"description"`
	// Secret hides the value in the API and the web interface (passwords
	// of SSH, Telnet, database, IPMI and VMware items); the engine still
	// uses it. Saving a secret macro with an empty value keeps the old one.
	Secret bool `json:"secret,omitempty" yaml:"-"`
	// Type is the macro type of an import (SECRET_TEXT marks a secret).
	Type string `json:"-" yaml:"type"`
}

// ValueMap turns raw values into words (1 = up).
type ValueMap struct {
	Name     string            `json:"name"`
	Mappings []ValueMapMapping `json:"mappings"`
}

// ValueMapMapping is one value of a ValueMap.
type ValueMapMapping struct {
	// Type as in Zabbix 6: EQUAL (empty), GREATER_OR_EQUAL,
	// LESS_OR_EQUAL, IN_RANGE, REGEXP or DEFAULT.
	Type     string `json:"type,omitempty"`
	Value    string `json:"value"`
	NewValue string `json:"newvalue"`
}

// Step is one preprocessing step (type as in Zabbix: MULTIPLIER,
// CHANGE_PER_SECOND, REGEX, JSONPATH, JAVASCRIPT, ...).
type Step struct {
	Type         string   `json:"type"`
	Parameters   []string `json:"parameters"`
	ErrorHandler string   `json:"error_handler,omitempty"`
	// ErrorHandlerParams is the value or error of a CUSTOM_* handler.
	ErrorHandlerParams string `json:"error_handler_params,omitempty"`
}

// Template groups items and triggers.
type Template struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Source      string     `json:"source"`
	Version     string     `json:"version"`
	Macros      []Macro    `json:"macros"`
	ValueMaps   []ValueMap `json:"valuemaps"`
	Tags        []Tag      `json:"tags"`
	Linked      []string   `json:"linked"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	// Counts, filled in lists.
	Items    int `json:"items"`
	Triggers int `json:"triggers"`
	Links    int `json:"links"`
}

// TemplateDetail is a template with everything in it.
type TemplateDetail struct {
	Template
	ItemList    []Item    `json:"item_list"`
	TriggerList []Trigger `json:"trigger_list"`
	LinkList    []Link    `json:"link_list"`
}

// TemplateInput is what a user sends to create or change a template.
type TemplateInput struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Macros      []Macro    `json:"macros"`
	ValueMaps   []ValueMap `json:"valuemaps"`
	Tags        []Tag      `json:"tags"`
	// Linked names templates that come along with this one on every host
	// it is linked to, as linked templates in Zabbix.
	Linked []string `json:"linked"`
}

// Item is one thing to measure.
type Item struct {
	ID            uuid.UUID      `json:"id"`
	TemplateID    *uuid.UUID     `json:"template_id"`
	HostID        *uuid.UUID     `json:"host_id"`
	Key           string         `json:"key"`
	Name          string         `json:"name"`
	Type          string         `json:"type"`
	ValueType     string         `json:"value_type"`
	Delay         string         `json:"delay"`
	History       string         `json:"history"`
	Trends        string         `json:"trends"`
	Units         string         `json:"units"`
	MasterKey     string         `json:"master_key"`
	Params        map[string]any `json:"params"`
	Preprocessing []Step         `json:"preprocessing"`
	ValueMap      string         `json:"valuemap"`
	Tags          []Tag          `json:"tags"`
	Description   string         `json:"description"`
	Enabled       bool           `json:"enabled"`
}

// ItemInput is what a user sends to create or change an item.
type ItemInput struct {
	Key           string         `json:"key"`
	Name          string         `json:"name"`
	Type          string         `json:"type"`
	ValueType     string         `json:"value_type"`
	Delay         string         `json:"delay"`
	History       string         `json:"history"`
	Trends        string         `json:"trends"`
	Units         string         `json:"units"`
	MasterKey     string         `json:"master_key"`
	Params        map[string]any `json:"params"`
	Preprocessing []Step         `json:"preprocessing"`
	ValueMap      string         `json:"valuemap"`
	Tags          []Tag          `json:"tags"`
	Description   string         `json:"description"`
	Enabled       *bool          `json:"enabled"`
}

// Trigger fires a problem when its expression is true.
type Trigger struct {
	ID                 uuid.UUID  `json:"id"`
	TemplateID         *uuid.UUID `json:"template_id"`
	HostID             *uuid.UUID `json:"host_id"`
	Name               string     `json:"name"`
	Expression         string     `json:"expression"`
	RecoveryExpression string     `json:"recovery_expression"`
	Severity           int        `json:"severity"`
	Scope              string     `json:"scope"`
	DependsOn          []string   `json:"depends_on"`
	ManualClose        bool       `json:"manual_close"`
	Tags               []Tag      `json:"tags"`
	Description        string     `json:"description"`
	Enabled            bool       `json:"enabled"`
}

// TriggerInput is what a user sends to create or change a trigger.
type TriggerInput struct {
	Name               string   `json:"name"`
	Expression         string   `json:"expression"`
	RecoveryExpression string   `json:"recovery_expression"`
	Severity           *int     `json:"severity"`
	Scope              string   `json:"scope"`
	DependsOn          []string `json:"depends_on"`
	ManualClose        bool     `json:"manual_close"`
	Tags               []Tag    `json:"tags"`
	Description        string   `json:"description"`
	Enabled            *bool    `json:"enabled"`
}

// Link applies a template to a host, a cluster, a role or a kind of node.
type Link struct {
	ID         uuid.UUID  `json:"id"`
	TemplateID uuid.UUID  `json:"template_id"`
	HostID     *uuid.UUID `json:"host_id"`
	ClusterID  *uuid.UUID `json:"cluster_id"`
	Role       *string    `json:"role"`
	// NodeKind is one of the kinds of kinds.go: every node of that kind,
	// also one that joins later.
	NodeKind *string `json:"node_kind"`
	// Target is the name of the host, the cluster, the role or the kind.
	Target string `json:"target"`
}

// LinkInput is what a user sends to link a template; exactly one is set.
type LinkInput struct {
	HostID    *uuid.UUID `json:"host_id"`
	ClusterID *uuid.UUID `json:"cluster_id"`
	Role      *string    `json:"role"`
	NodeKind  *string    `json:"node_kind"`
}

// Host is a monitored host.
type Host struct {
	ID          uuid.UUID  `json:"id"`
	NodeID      *uuid.UUID `json:"node_id"`
	Name        string     `json:"name"`
	Address     string     `json:"address"`
	Kind        string     `json:"kind"`
	Mode        string     `json:"mode"`
	Macros      []Macro    `json:"macros"`
	Tags        []Tag      `json:"tags"`
	Enabled     bool       `json:"enabled"`
	CreatedAt   time.Time  `json:"created_at"`
	ClusterID   *uuid.UUID `json:"cluster_id"`
	ClusterName string     `json:"cluster_name"`
	// Templates are the names of the templates that apply, directly or
	// through the cluster or a role.
	Templates []string `json:"templates"`
	// Proxy is the monitoring proxy that checks this host ("" = none yet);
	// ProxyFixed says it was chosen by hand.
	Proxy      string `json:"proxy"`
	ProxyFixed bool   `json:"proxy_fixed"`
	// ProxyNetwork is the network that chose the proxy ("" = spread).
	ProxyNetwork string `json:"proxy_network"`
}

// HostInput is what a user sends to create or change a host. For a node
// host only mode, enabled, macros and tags can change.
type HostInput struct {
	Name    string  `json:"name"`
	Address string  `json:"address"`
	Mode    string  `json:"mode"`
	Macros  []Macro `json:"macros"`
	Tags    []Tag   `json:"tags"`
	Enabled *bool   `json:"enabled"`
	// Proxy fixes the proxy for this host; "" lets ClusterForge choose.
	Proxy *string `json:"proxy"`
}

// Problem is a trigger that fires (or fired) for a host or cluster.
type Problem struct {
	ID             uuid.UUID  `json:"id"`
	TriggerID      *uuid.UUID `json:"trigger_id"`
	HostID         *uuid.UUID `json:"host_id"`
	HostName       string     `json:"host_name"`
	ClusterID      *uuid.UUID `json:"cluster_id"`
	ClusterName    string     `json:"cluster_name"`
	Name           string     `json:"name"`
	Severity       int        `json:"severity"`
	OpenedAt       time.Time  `json:"opened_at"`
	ResolvedAt     *time.Time `json:"resolved_at"`
	AcknowledgedAt *time.Time `json:"acknowledged_at"`
	AcknowledgedBy string     `json:"acknowledged_by"`
	Suppressed     string     `json:"suppressed"`
	LastValue      string     `json:"last_value"`
	// ManualClose says the trigger allows closing the problem by hand; a
	// problem without a trigger of its own (Source) always can be.
	ManualClose bool             `json:"manual_close"`
	Comments    []ProblemComment `json:"comments"`
	// Tags are those of the host with role, cluster and environment.
	Tags []Tag `json:"tags"`
	// Source is empty for a problem of a trigger, "core" for one that an
	// alert of ClusterForge itself opened (plugin kernproblemen), "cause"
	// for an outage that other problems follow from (plugin
	// oorzaakgevolg) and "drill" for the weekly drill of the alert chain
	// and the problem a missed drill leaves (plugin meldoefening).
	Source string `json:"source"`
	// CauseID is the problem of the outage that this problem follows from:
	// it hangs below that one in the list. Consequences is how many
	// problems hang below this one.
	CauseID      *uuid.UUID `json:"cause_id"`
	Consequences int        `json:"consequences"`
	// SnoozedUntil: until then no step or reminder of an alert action goes
	// out for the problem (SnoozeProblem). Nil or in the past: not quiet.
	SnoozedUntil *time.Time `json:"snoozed_until"`
	// noEnd: an alarm of a source that never says it is over; sourceKey is
	// the key of the problem at its source.
	noEnd     bool
	sourceKey string
}

// ProblemComment is a message added when acknowledging a problem.
type ProblemComment struct {
	At      time.Time `json:"at"`
	User    string    `json:"user"`
	Message string    `json:"message"`
	Closed  bool      `json:"closed"`
}

// Item types, value types, scopes and host modes.
var (
	ItemTypes  = []string{"builtin", "agent", "dependent", "script", "log", "simple", "http", "snmp", "trap", "calculated", "cluster", "syslog", "ssh", "telnet", "odbc", "ipmi", "jmx"}
	ValueTypes = []string{"float", "unsigned", "char", "text", "log"}
	Scopes     = []string{"host", "cluster"}
	HostModes  = []string{"zabbix", "both", "cf"}
)

// SeverityNames are the Zabbix names of severity 0-5, used by the import.
var SeverityNames = []string{"NOT_CLASSIFIED", "INFO", "WARNING", "AVERAGE", "HIGH", "DISASTER"}

var (
	// itemKey: a Zabbix item key, name[params]. The name is letters,
	// digits, _ - and dots; the parameters are checked for balance only.
	itemKeyName = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,255}$`)
	// duration: Zabbix time suffixes, or a user macro.
	duration  = regexp.MustCompile(`^(\d+[smhdw]?|\{\$[A-Z0-9_.]+(:[^}]*)?\})$`)
	macroName = regexp.MustCompile(`^\{\$[A-Z0-9_.]+(:[^}]*)?\}$`)
)

// validKey checks a Zabbix item key such as vfs.fs.size[/,pfree].
func validKey(key string) error {
	name, params, hasParams := strings.Cut(key, "[")
	if !itemKeyName.MatchString(name) {
		return invalid("ongeldige item-sleutel %q", key)
	}
	if hasParams {
		if !strings.HasSuffix(params, "]") {
			return invalid("item-sleutel %q: ] ontbreekt", key)
		}
		depth, quoted := 1, false
		for i, r := range params {
			switch {
			case r == '"' && (i == 0 || params[i-1] != '\\'):
				quoted = !quoted
			case quoted:
			case r == '[':
				depth++
			case r == ']':
				depth--
				if depth == 0 && i != len(params)-1 {
					return invalid("item-sleutel %q: tekst na ]", key)
				}
			}
		}
		if depth != 0 || quoted {
			return invalid("item-sleutel %q: haakjes of aanhalingstekens kloppen niet", key)
		}
	}
	return nil
}

func validDuration(field, v string, zeroOK bool) error {
	if v == "0" && zeroOK {
		return nil
	}
	if !duration.MatchString(v) {
		return invalid("%s %q: verwacht bijvoorbeeld 30s, 1m, 1h, 90d of een macro", field, v)
	}
	return nil
}

func validMacros(ms []Macro) error {
	seen := map[string]bool{}
	for _, m := range ms {
		if !macroName.MatchString(m.Macro) {
			return invalid("ongeldige macro %q: verwacht {$NAAM}", m.Macro)
		}
		if seen[m.Macro] {
			return invalid("macro %s staat er twee keer", m.Macro)
		}
		seen[m.Macro] = true
	}
	return nil
}

func validTags(ts []Tag) error {
	for _, t := range ts {
		if strings.TrimSpace(t.Tag) == "" {
			return invalid("een tag heeft geen naam")
		}
	}
	return nil
}

func oneOf(field, v string, allowed []string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return invalid("%s %q: kies uit %s", field, v, strings.Join(allowed, ", "))
}

// normalize fills defaults and checks an item.
func (in *ItemInput) normalize() error {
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
	if err := oneOf("type", in.Type, ItemTypes); err != nil {
		return err
	}
	if name, _ := ParseKey(in.Key); in.Type == "builtin" && builtins[name].fn == nil {
		return invalid("%s is geen ingebouwde sleutel van ClusterForge", name)
	}
	if in.ValueType == "" {
		in.ValueType = "float"
	}
	if err := oneOf("value_type", in.ValueType, ValueTypes); err != nil {
		return err
	}
	if in.Delay == "" {
		in.Delay = "1m"
		if in.Type == "dependent" || in.Type == "trap" || in.Type == "syslog" {
			in.Delay = "0"
		}
	}
	zeroOK := in.Type == "dependent" || in.Type == "trap" || in.Type == "syslog"
	if err := validDuration("delay", in.Delay, zeroOK); err != nil {
		return err
	}
	if in.History == "" {
		in.History = "90d"
	}
	if err := validDuration("history", in.History, true); err != nil {
		return err
	}
	if in.Trends == "" {
		in.Trends = "730d"
		if in.ValueType != "float" && in.ValueType != "unsigned" {
			in.Trends = "0"
		}
	}
	if err := validDuration("trends", in.Trends, true); err != nil {
		return err
	}
	in.MasterKey = strings.TrimSpace(in.MasterKey)
	if (in.Type == "dependent") != (in.MasterKey != "") {
		return invalid("een afhankelijk item (type dependent) heeft een master_key nodig, en alleen dat type")
	}
	if in.MasterKey != "" {
		if err := validKey(in.MasterKey); err != nil {
			return err
		}
		if in.MasterKey == in.Key {
			return invalid("een item kan niet van zichzelf afhangen")
		}
	}
	for _, s := range in.Preprocessing {
		if strings.TrimSpace(s.Type) == "" {
			return invalid("een stap van de voorbewerking heeft geen type")
		}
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
	if in.Tags == nil {
		in.Tags = []Tag{}
	}
	return validTags(in.Tags)
}

// proxyPassword finds the password in the address of an HTTP proxy:
// [scheme://]user:password@host.
var proxyPassword = regexp.MustCompile(`^(?:[a-zA-Z][a-zA-Z0-9+.-]*://)?[^/@:]*:([^/@]+)@`)

// validParams refuses what the parameters of an item or a discovery rule
// may not hold. The address of an HTTP proxy is shown to everyone who may
// see the item, so a password in it has to come from a macro, which can
// be secret.
func validParams(p map[string]any) error {
	v, _ := p["http_proxy"].(string)
	if m := proxyPassword.FindStringSubmatch(strings.TrimSpace(v)); m != nil && !(strings.HasPrefix(m[1], "{$") && strings.HasSuffix(m[1], "}")) {
		return invalid("het wachtwoord van een HTTP-proxy hoort in een geheime macro: http_proxy \"gebruiker:{$PROXY.PASSWORD}@proxy:3128\"")
	}
	return nil
}

// normalize fills defaults and checks a trigger. The expression syntax is
// checked by the trigger engine; here only that it refers to an item.
func (in *TriggerInput) normalize() error { return in.normalizeWith(ValidateExpression) }

// normalizePrototype is normalize for a trigger prototype of a discovery
// rule, where an LLD macro may stand for a value in the expression.
func (in *TriggerInput) normalizePrototype() error {
	return in.normalizeWith(validatePrototypeExpression)
}

func (in *TriggerInput) normalizeWith(validate func(string) error) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return invalid("een trigger heeft een naam nodig")
	}
	in.Expression = strings.TrimSpace(in.Expression)
	if in.Expression == "" {
		return invalid("een trigger heeft een expressie nodig")
	}
	if !strings.Contains(in.Expression, "(") {
		return invalid("expressie %q gebruikt geen functie, zoals last(/host/key)", in.Expression)
	}
	if err := validate(in.Expression); err != nil {
		return err
	}
	in.RecoveryExpression = strings.TrimSpace(in.RecoveryExpression)
	if err := validate(in.RecoveryExpression); err != nil {
		return err
	}
	if in.Severity == nil {
		s := 2
		in.Severity = &s
	}
	if *in.Severity < 0 || *in.Severity > 5 {
		return invalid("ernst %d: kies 0 tot 5", *in.Severity)
	}
	if in.Scope == "" {
		in.Scope = "host"
	}
	if err := oneOf("scope", in.Scope, Scopes); err != nil {
		return err
	}
	if in.DependsOn == nil {
		in.DependsOn = []string{}
	}
	for _, d := range in.DependsOn {
		if d == in.Name {
			return invalid("een trigger kan niet van zichzelf afhangen")
		}
	}
	if in.Tags == nil {
		in.Tags = []Tag{}
	}
	return validTags(in.Tags)
}

func (in *TemplateInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return invalid("een template heeft een naam nodig")
	}
	if in.Macros == nil {
		in.Macros = []Macro{}
	}
	if in.ValueMaps == nil {
		in.ValueMaps = []ValueMap{}
	}
	if in.Tags == nil {
		in.Tags = []Tag{}
	}
	linked := []string{}
	for _, l := range in.Linked {
		l = strings.TrimSpace(l)
		if l == "" || slices.Contains(linked, l) {
			continue
		}
		if l == in.Name {
			return invalid("een template kan zichzelf niet koppelen")
		}
		linked = append(linked, l)
	}
	in.Linked = linked
	for _, v := range in.ValueMaps {
		if strings.TrimSpace(v.Name) == "" {
			return invalid("een value map heeft geen naam")
		}
	}
	if err := validMacros(in.Macros); err != nil {
		return err
	}
	return validTags(in.Tags)
}

func (in *HostInput) normalize(device bool) error {
	in.Name = strings.TrimSpace(in.Name)
	in.Address = strings.TrimSpace(in.Address)
	if device {
		if in.Name == "" {
			return invalid("een host heeft een naam nodig")
		}
		if in.Address == "" {
			return invalid("een apparaat zonder agent heeft een adres nodig (IP of DNS-naam)")
		}
	}
	if err := oneOf("mode", in.Mode, HostModes); err != nil {
		return err
	}
	if in.Macros == nil {
		in.Macros = []Macro{}
	}
	if in.Tags == nil {
		in.Tags = []Tag{}
	}
	if err := validMacros(in.Macros); err != nil {
		return err
	}
	return validTags(in.Tags)
}

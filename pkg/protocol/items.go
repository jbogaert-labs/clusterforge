package protocol

import (
	"strings"
	"time"
)

// Monitoring items read by the agent (monitoring plan step 16): the server
// asks for a batch of Zabbix agent keys the agent answers itself, the
// UserParameters in the Zabbix agent configuration on the node, or scripts
// those call. system.run is never supported. The agent only reads: it runs
// a UserParameter as the zabbix user, as the Zabbix agent would.

// ItemsSince is the first protocol version with the subject items.
const ItemsSince = 72

// SubjectItems carries the item requests: cf.node.<id>.items.
const SubjectItems = "items"

const (
	TypeItemsRequest = "items_request"
	TypeItemsResult  = "items_result"
)

// MaxItemsPerRequest bounds one batch.
const MaxItemsPerRequest = 200

// ItemsRequestTimeout is how long the server waits for a batch.
const ItemsRequestTimeout = 30 * time.Second

// ItemsRequest asks for the values of item keys.
type ItemsRequest struct {
	ID    string      `json:"id"`
	Items []ItemQuery `json:"items"`
	// Deadline: after this the agent no longer answers.
	Deadline time.Time `json:"deadline"`
}

// ItemQuery is one key, such as proc.num[nginx] or a UserParameter.
type ItemQuery struct {
	Key string `json:"key"`
	// Timeout in seconds for a UserParameter; 0 means 3, at most 30.
	Timeout int `json:"timeout,omitempty"`
	// Script is the approved script for the key cf.script[<name>,...].
	Script *ItemScript `json:"script,omitempty"`
}

// ScriptItemsSince is the first protocol version that runs script items
// (cf.script with ItemQuery.Script).
const ScriptItemsSince = 74

// ScriptItemKey is the item key of a script item: cf.script[<name>,<args>].
const ScriptItemKey = "cf.script"

// ItemScript is a monitoring script that an administrator approved. The
// agent runs it only when the SHA-256 of Content matches SHA256, with the
// interpreter named here, as nobody unless Privileged, with Timeout and
// resource limits; its output is the item value.
type ItemScript struct {
	Name        string   `json:"name"`
	Interpreter string   `json:"interpreter"`
	Content     string   `json:"content"`
	SHA256      string   `json:"sha256"`
	Args        []string `json:"args,omitempty"`
	Timeout     int      `json:"timeout"`
	Privileged  bool     `json:"privileged,omitempty"`
}

// ScriptInterpreters are the interpreters a script item may use. sh and
// bash run on Linux only, powershell on the Windows monitoring agent only.
var ScriptInterpreters = []string{"sh", "bash", "python3", "node", "powershell"}

const (
	// MaxScriptBytes bounds the content of a script.
	MaxScriptBytes = 256 << 10
	// MaxScriptTimeout bounds the run time of a script in seconds.
	MaxScriptTimeout = 60
	// MaxScriptArgs bounds the arguments of a script item.
	MaxScriptArgs = 9
)

// ItemsResponse holds a value or an error per key, in the order asked.
type ItemsResponse struct {
	Results []ItemValue `json:"results"`
	Error   string      `json:"error,omitempty"`
}

// ItemValue is the answer for one key. Error is set when the key is not
// supported or could not be read.
type ItemValue struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Error string `json:"error,omitempty"`
	// NotApplicable: the item has no meaning on this node; Error says why
	// (protocol 75).
	NotApplicable bool `json:"not_applicable,omitempty"`
}

// ParseItemKey splits a Zabbix item key into its name and parameters:
// vfs.fs.size[/,pused] gives vfs.fs.size and [/ pused]. Quoted parameters
// keep their spaces and commas; nested brackets stay in one parameter.
func ParseItemKey(key string) (string, []string) {
	name, rest, ok := strings.Cut(key, "[")
	if !ok {
		return key, nil
	}
	rest = strings.TrimSuffix(rest, "]")
	var params []string
	var cur strings.Builder
	quoted, depth, wasQuoted := false, 0, false
	flush := func() {
		p := cur.String()
		if !wasQuoted {
			p = strings.TrimSpace(p)
		}
		params = append(params, p)
		cur.Reset()
		wasQuoted = false
	}
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		switch {
		case quoted && c == '\\' && i+1 < len(rest) && rest[i+1] == '"':
			cur.WriteByte('"')
			i++
		case c == '"' && depth == 0:
			quoted = !quoted
			wasQuoted = true
		case quoted:
			cur.WriteByte(c)
		case c == '[':
			depth++
			cur.WriteByte(c)
		case c == ']':
			depth--
			cur.WriteByte(c)
		case c == ',' && depth == 0:
			flush()
		case c == ' ' && cur.Len() == 0:
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return name, params
}

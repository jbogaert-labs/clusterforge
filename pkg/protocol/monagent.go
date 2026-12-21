package protocol

// The lightweight monitoring agent (cf-monagent) for hosts that do not run
// the ClusterForge agent, such as Windows machines. It has no NATS
// connection and is not a node: it signs in to the HTTPS API with a key of
// its own host, fetches the items it has to read and sends the values back.

// MonAgentKeyPrefix starts the key of a host with the monitoring agent.
const MonAgentKeyPrefix = "cfm_"

// Paths of the monitoring agent API, under /api/v1.
const (
	MonAgentConfigPath = "/monitor/agent/config"
	MonAgentValuesPath = "/monitor/agent/values"
)

// MonAgentConfig is what the monitoring agent has to read.
type MonAgentConfig struct {
	Host string `json:"host"`
	// Refresh is how often the agent fetches this again, in seconds.
	Refresh int            `json:"refresh"`
	Items   []MonAgentItem `json:"items"`
}

// MonAgentItem is one key to read on an interval. Discovery rules come in
// the same way; their ID starts with "lld:".
type MonAgentItem struct {
	// ID is what the value is sent back under.
	ID string `json:"id"`
	// Key is the key with the macros filled in.
	Key string `json:"key"`
	// Interval in seconds.
	Interval int `json:"interval"`
	// Script is the approved script of a cf.script key.
	Script *ItemScript `json:"script,omitempty"`
}

// MonAgentValues is a batch of values from the monitoring agent.
type MonAgentValues struct {
	Version  string          `json:"version"`
	OS       string          `json:"os"`
	Hostname string          `json:"hostname"`
	Values   []MonAgentValue `json:"values"`
}

// MonAgentValue is one value or error, at Clock (Unix seconds).
type MonAgentValue struct {
	ID    string `json:"id"`
	Value string `json:"value"`
	Error string `json:"error,omitempty"`
	Clock int64  `json:"clock"`
}

// MonAgentResult says how a batch went.
type MonAgentResult struct {
	Accepted int      `json:"accepted"`
	Rejected int      `json:"rejected"`
	Errors   []string `json:"errors,omitempty"`
}

// MaxMonAgentValues bounds a batch.
const MaxMonAgentValues = 1000

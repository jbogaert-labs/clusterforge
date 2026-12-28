package protocol

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"
)

// Outside watch: a few nodes that are not part of ClusterForge itself look
// whether ClusterForge still answers. When it does not for some minutes, the
// agent sends the alarm itself, straight to the notification channels. It
// has the ready-made requests on disk, so it needs nothing of ClusterForge
// at that moment.

// WatchSince is the first protocol version with the subject watch.
const WatchSince = 75

// SubjectWatch carries the watch requests: cf.node.<id>.watch.
const SubjectWatch = "watch"

const (
	TypeWatchRequest = "watch_request"
	TypeWatchResult  = "watch_result"
)

// Operations of a WatchRequest.
const (
	WatchOpSet    = "set"
	WatchOpClear  = "clear"
	WatchOpStatus = "status"
	// WatchOpTest checks ClusterForge once and sends the test messages.
	WatchOpTest = "test"
)

// WatchPath is what the agent asks of ClusterForge (relative to the server
// URL in agent.json): 200 when the server, its database, NATS and the
// monitoring work.
const WatchPath = "/api/v1/health/monitoring"

// Placeholders in the body of a watch message, filled in by the agent.
const (
	WatchVarMinutes = "{{minutes}}"
	WatchVarReason  = "{{reason}}"
	WatchVarNode    = "{{node}}"
	// WatchVarAt is when the message goes out (RFC 3339).
	WatchVarAt = "{{at}}"
)

// Reasons a check failed; WatchConfig.Reasons holds their texts. With an
// answer that is not 200 the server names its state, and the agent takes
// that as the reason when the configuration has a text for it: a server
// can name more than the agent knows.
const (
	WatchUnreachable = "unreachable"
	WatchHTTPError   = "http"
	WatchStalled     = "stalled"
	// The server answers and says what does not work.
	WatchDatabase    = "database"
	WatchReadOnly    = "read_only"
	WatchNATS        = "nats"
	WatchWriteFailed = "write_failed"
)

// WatchRequest is what the server asks the agent.
type WatchRequest struct {
	ID     string       `json:"id"`
	Op     string       `json:"op"`
	Config *WatchConfig `json:"config,omitempty"`
	// Deadline: after this the agent no longer answers.
	Deadline time.Time `json:"deadline"`
}

// WatchConfig is what a watching node keeps.
type WatchConfig struct {
	// AfterMinutes without a good answer before the alarm goes out.
	AfterMinutes int `json:"after_minutes"`
	// RepeatMinutes sends the alarm again while it lasts; 0 is once.
	RepeatMinutes int `json:"repeat_minutes"`
	// Reasons are the texts of the reasons, in the language of the server.
	Reasons map[string]string `json:"reasons"`
	// Down, Up and Test have one message per channel, in the same order.
	Down []WatchMessage `json:"down"`
	Up   []WatchMessage `json:"up"`
	Test []WatchMessage `json:"test"`
}

// WatchMessage is a ready-made POST to a notification channel. URL, headers
// and body hold the secrets of the channel.
type WatchMessage struct {
	Channel string            `json:"channel"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body"`
}

// WatchStatus is how the watch of a node is doing.
type WatchStatus struct {
	Active bool `json:"active"`
	// Hash is of the configuration the node has.
	Hash      string     `json:"hash,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	OK        bool       `json:"ok"`
	// Reason is one of the Watch reasons when the last check failed.
	Reason    string     `json:"reason,omitempty"`
	DownSince *time.Time `json:"down_since,omitempty"`
	AlertedAt *time.Time `json:"alerted_at,omitempty"`
}

// WatchDelivery is one message to one channel.
type WatchDelivery struct {
	Channel string `json:"channel"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

// WatchResponse answers every operation.
type WatchResponse struct {
	Status     WatchStatus     `json:"status"`
	Deliveries []WatchDelivery `json:"deliveries,omitempty"`
	Error      string          `json:"error,omitempty"`
}

// Hash identifies a configuration, so the server sees whether a node has
// the current one.
func (c *WatchConfig) Hash() string {
	b, _ := json.Marshal(c)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Outside watch (protocol.WatchConfig): this node checks whether
// ClusterForge answers and raises the alarm itself when it does not. The
// configuration and the state are in one file next to the agent state, only
// readable by root, because the messages hold the secrets of the channels.

const (
	watchEvery       = 30 * time.Second
	watchHTTPTimeout = 10 * time.Second
	// watchUpAfter good checks in a row end an outage.
	watchUpAfter = 2
	// watchUpTries bounds how often "works again" is tried.
	watchUpTries = 20
)

// watchFile is what the node keeps over a restart.
type watchFile struct {
	Hash      string                `json:"hash"`
	Config    *protocol.WatchConfig `json:"config"`
	DownSince *time.Time            `json:"down_since,omitempty"`
	AlertedAt *time.Time            `json:"alerted_at,omitempty"`
}

type watcher struct {
	mu     sync.Mutex
	loaded bool
	f      watchFile
	// last check.
	checkedAt time.Time
	ok        bool
	reason    string
	good      int
	upTries   int
	// client replaces the HTTP client of the channels in tests.
	client *http.Client
}

func (a *Agent) watchPath() string { return filepath.Join(filepath.Dir(a.statePath()), "watch.json") }

// watchLoad reads the file once. Call it with the lock held.
func (a *Agent) watchLoad() {
	w := &a.watch
	if w.loaded {
		return
	}
	w.loaded = true
	b, err := os.ReadFile(a.watchPath())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			a.Log.Warn("wacht op ClusterForge: bestand lezen mislukt", "err", err)
		}
		return
	}
	if err := json.Unmarshal(b, &w.f); err != nil {
		a.Log.Warn("wacht op ClusterForge: bestand lezen mislukt", "err", err)
		w.f = watchFile{}
	}
}

func (a *Agent) watchSave() error {
	b, err := json.Marshal(a.watch.f)
	if err != nil {
		return err
	}
	return writeFileAtomic(a.watchPath(), b, 0o600)
}

func (a *Agent) watchLoop(ctx context.Context) {
	t := time.NewTicker(watchEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.watchTick(ctx, time.Now())
		}
	}
}

// watchTick does one check and sends what is due.
func (a *Agent) watchTick(ctx context.Context, now time.Time) {
	w := &a.watch
	w.mu.Lock()
	a.watchLoad()
	cfg, hash := w.f.Config, w.f.Hash
	w.mu.Unlock()
	if cfg == nil {
		return
	}
	reason := a.watchProbe(ctx, cfg)
	if ctx.Err() != nil {
		return
	}
	w.mu.Lock()
	if w.f.Hash != hash {
		// Changed or cleared during the check.
		w.mu.Unlock()
		return
	}
	w.checkedAt, w.ok, w.reason = now, reason == "", reason
	var send []protocol.WatchMessage
	var since time.Time
	down := false
	if reason != "" {
		w.good = 0
		if w.f.DownSince == nil {
			t := now
			w.f.DownSince = &t
			_ = a.watchSave()
		}
		since = *w.f.DownSince
		due := w.f.AlertedAt == nil && now.Sub(since) >= time.Duration(cfg.AfterMinutes)*time.Minute
		if w.f.AlertedAt != nil && cfg.RepeatMinutes > 0 && now.Sub(*w.f.AlertedAt) >= time.Duration(cfg.RepeatMinutes)*time.Minute {
			due = true
		}
		if due {
			send, down = cfg.Down, true
		}
	} else if w.f.DownSince != nil {
		w.good++
		since = *w.f.DownSince
		switch {
		case w.good < watchUpAfter:
		case w.f.AlertedAt == nil:
			w.f.DownSince = nil
			_ = a.watchSave()
		default:
			send = cfg.Up
		}
	}
	w.mu.Unlock()
	if len(send) == 0 {
		return
	}
	res := a.watchSend(ctx, cfg, send, reason, now.Sub(since))
	delivered := false
	for _, d := range res {
		if d.OK {
			delivered = true
		} else {
			a.Log.Warn("wacht op ClusterForge: melding sturen mislukt", "channel", d.Channel, "err", d.Error)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f.Hash != hash {
		return
	}
	if down {
		// Nothing arrived: the next check tries again.
		if delivered {
			t := now
			w.f.AlertedAt, w.upTries = &t, 0
			a.Log.Warn("ClusterForge antwoordt niet; alarm verstuurd", "reason", reason, "since", since)
			_ = a.watchSave()
		}
		return
	}
	w.upTries++
	if delivered || w.upTries >= watchUpTries {
		w.f.DownSince, w.f.AlertedAt, w.upTries = nil, nil, 0
		_ = a.watchSave()
	}
}

// watchProbe asks ClusterForge how it is; "" is good, otherwise a reason.
// A server that answers but does not work says why (read-only, NATS down):
// that is the reason when the configuration has a text for it, so a newer
// server can name states this agent has never heard of.
func (a *Agent) watchProbe(ctx context.Context, cfg *protocol.WatchConfig) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(a.Config.ServerURL, "/")+protocol.WatchPath, nil)
	if err != nil {
		return protocol.WatchUnreachable
	}
	resp, err := a.Config.ServerClient(watchHTTPTimeout).Do(req)
	if err != nil {
		return protocol.WatchUnreachable
	}
	defer func() { _ = resp.Body.Close() }()
	var body struct {
		Monitoring string `json:"monitoring"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	switch {
	case resp.StatusCode == http.StatusOK:
		return ""
	case body.Monitoring == protocol.WatchUnreachable:
		// The server answered: not reaching it is never its own state.
	case body.Monitoring == protocol.WatchStalled, cfg != nil && cfg.Reasons[body.Monitoring] != "":
		return body.Monitoring
	}
	return protocol.WatchHTTPError
}

// watchSend posts messages with the placeholders filled in.
func (a *Agent) watchSend(ctx context.Context, cfg *protocol.WatchConfig, msgs []protocol.WatchMessage, reason string, down time.Duration) []protocol.WatchDelivery {
	client := a.watch.client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	host, _ := os.Hostname()
	text := cfg.Reasons[reason]
	if text == "" {
		text = reason
	}
	fill := strings.NewReplacer(
		protocol.WatchVarMinutes, strconv.Itoa(int(down.Minutes())),
		protocol.WatchVarReason, jsonInner(text),
		protocol.WatchVarNode, jsonInner(host),
		protocol.WatchVarAt, time.Now().UTC().Format(time.RFC3339))
	out := make([]protocol.WatchDelivery, len(msgs))
	var wg sync.WaitGroup
	for i, m := range msgs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = protocol.WatchDelivery{Channel: m.Channel, OK: true}
			if err := watchPost(ctx, client, m, fill.Replace(m.Body)); err != nil {
				out[i].OK, out[i].Error = false, err.Error()
			}
		}()
	}
	wg.Wait()
	return out
}

// jsonInner escapes s for use inside a JSON string.
func jsonInner(s string) string {
	b, _ := json.Marshal(s)
	return string(b[1 : len(b)-1])
}

// watchPost sends one message. The error never holds the address: a bot
// token can be part of it.
func watchPost(ctx context.Context, client *http.Client, m protocol.WatchMessage, body string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.URL, strings.NewReader(body))
	if err != nil {
		return errors.New("ongeldig adres")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ClusterForge")
	for k, v := range m.Headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

func (a *Agent) onWatch(m *nats.Msg) {
	go func() {
		data, err := envelope(protocol.TypeWatchResult, a.handleWatch(m.Data))
		if err != nil {
			return
		}
		if err := m.Respond(data); err != nil {
			a.Log.Warn("antwoord op wachtverzoek sturen mislukt", "err", err)
		}
	}()
}

func (a *Agent) handleWatch(data []byte) protocol.WatchResponse {
	var env protocol.Envelope
	var req protocol.WatchRequest
	if json.Unmarshal(data, &env) != nil || env.Type != protocol.TypeWatchRequest || json.Unmarshal(env.Body, &req) != nil {
		return protocol.WatchResponse{Error: "ongeldig wachtverzoek"}
	}
	if !req.Deadline.IsZero() && time.Now().After(req.Deadline) {
		return protocol.WatchResponse{Error: "wachtverzoek verlopen; klopt de klok van deze node?"}
	}
	w := &a.watch
	switch req.Op {
	case protocol.WatchOpSet:
		if req.Config == nil || req.Config.AfterMinutes < 1 || len(req.Config.Down) == 0 {
			return protocol.WatchResponse{Error: "ongeldig wachtverzoek"}
		}
		w.mu.Lock()
		a.watchLoad()
		w.f.Config, w.f.Hash = req.Config, req.Config.Hash()
		err := a.watchSave()
		w.mu.Unlock()
		if err != nil {
			return protocol.WatchResponse{Error: err.Error()}
		}
	case protocol.WatchOpClear:
		w.mu.Lock()
		a.watchLoad()
		w.f = watchFile{}
		w.checkedAt, w.good, w.upTries = time.Time{}, 0, 0
		err := os.Remove(a.watchPath())
		w.mu.Unlock()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return protocol.WatchResponse{Error: err.Error()}
		}
	case protocol.WatchOpTest:
		return a.watchTest(req)
	case protocol.WatchOpStatus:
	default:
		return protocol.WatchResponse{Error: "onbekend wachtverzoek " + strconv.Quote(req.Op)}
	}
	return protocol.WatchResponse{Status: a.watchStatus()}
}

// watchTest checks ClusterForge once and sends the test messages, as an
// alarm would go.
func (a *Agent) watchTest(req protocol.WatchRequest) protocol.WatchResponse {
	w := &a.watch
	w.mu.Lock()
	a.watchLoad()
	cfg, hash := w.f.Config, w.f.Hash
	w.mu.Unlock()
	if cfg == nil {
		return protocol.WatchResponse{Error: "deze node houdt geen wacht"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	if !req.Deadline.IsZero() {
		cancel()
		ctx, cancel = context.WithDeadline(context.Background(), req.Deadline.Add(-time.Second))
	}
	defer cancel()
	reason := a.watchProbe(ctx, cfg)
	w.mu.Lock()
	if w.f.Hash == hash {
		w.checkedAt, w.ok, w.reason = time.Now(), reason == "", reason
	}
	w.mu.Unlock()
	return protocol.WatchResponse{Deliveries: a.watchSend(ctx, cfg, cfg.Test, reason, 0), Status: a.watchStatus()}
}

func (a *Agent) watchStatus() protocol.WatchStatus {
	w := &a.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	a.watchLoad()
	st := protocol.WatchStatus{Active: w.f.Config != nil, Hash: w.f.Hash, OK: w.ok, Reason: w.reason, DownSince: w.f.DownSince, AlertedAt: w.f.AlertedAt}
	if !w.checkedAt.IsZero() {
		t := w.checkedAt.UTC()
		st.CheckedAt = &t
	}
	return st
}

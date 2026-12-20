package zfsops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/internal/pvehost"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Runner runs a script on a node.
type Runner interface {
	DoWith(ctx context.Context, log noderun.Log, ss noderun.StepState, nodeID uuid.UUID, spec protocol.RunSpec) (protocol.RunStatus, error)
}

// Hosts gives the Proxmox hosts with an agent.
type Hosts interface {
	Hosts(ctx context.Context) ([]pvehost.Host, []pvehost.Missing, error)
}

// ErrNoHost: no Proxmox host with that name has an agent.
var ErrNoHost = errors.New("no Proxmox host with an agent by that name")

// HostError: the host is known but cannot run anything now.
type HostError struct{ Msg string }

func (e *HostError) Error() string { return e.Msg }

// RunError: the command ran and failed on the host.
type RunError struct {
	Msg    string
	Output []string
}

func (e *RunError) Error() string { return e.Msg }

// Service reads the state of hosts and runs actions on them.
type Service struct {
	ev    *events.Writer
	log   *slog.Logger
	Run   Runner
	Hosts Hosts
	// One action at a time per host.
	mu    sync.Mutex
	locks map[uuid.UUID]*sync.Mutex
}

func NewService(ev *events.Writer, log *slog.Logger, run Runner, hosts Hosts) *Service {
	return &Service{ev: ev, log: log, Run: run, Hosts: hosts, locks: map[uuid.UUID]*sync.Mutex{}}
}

// HostInfo is a Proxmox host as a client sees it.
type HostInfo struct {
	Node   string `json:"node"`
	Online bool   `json:"online"`
	// Problem says why the host cannot run actions now ("" = it can).
	Problem string `json:"problem,omitempty"`
}

// List gives the Proxmox hosts with an agent, by Proxmox node name.
func (s *Service) List(ctx context.Context) ([]HostInfo, error) {
	hs, _, err := s.Hosts.Hosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HostInfo, 0, len(hs))
	for _, h := range hs {
		out = append(out, HostInfo{Node: h.PVENode, Online: h.Online, Problem: h.Ready()})
	}
	return out, nil
}

func (s *Service) host(ctx context.Context, node string) (pvehost.Host, error) {
	hs, _, err := s.Hosts.Hosts(ctx)
	if err != nil {
		return pvehost.Host{}, err
	}
	for _, h := range hs {
		if h.PVENode == node {
			if p := h.Ready(); p != "" {
				return h, &HostError{Msg: p}
			}
			return h, nil
		}
	}
	return pvehost.Host{}, ErrNoHost
}

func (s *Service) lock(id uuid.UUID) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks[id] == nil {
		s.locks[id] = &sync.Mutex{}
	}
	return s.locks[id]
}

func (s *Service) script(ctx context.Context, node uuid.UUID, title, script string, timeout int) ([]string, error) {
	c := &capture{}
	spec := protocol.RunSpec{ID: "cf-zfsops-" + uuid.NewString(), Kind: protocol.RunScript, Title: title, Script: script, TimeoutSeconds: timeout}
	res, err := s.Run.DoWith(ctx, c, &memState{}, node, spec)
	if err != nil {
		return c.lines, err
	}
	if res.State != protocol.RunOK {
		return c.lines, &RunError{Msg: noderun.Describe(res), Output: c.lines}
	}
	return c.lines, nil
}

// State reads the ZFS state of one host.
func (s *Service) State(ctx context.Context, node string) (State, error) {
	h, err := s.host(ctx, node)
	if err != nil {
		return State{}, err
	}
	return s.state(ctx, h)
}

func (s *Service) state(ctx context.Context, h pvehost.Host) (State, error) {
	lines, err := s.script(ctx, h.NodeID, "ZFS: read state", StateScript, 60)
	if err != nil {
		return State{}, err
	}
	return ParseState(lines), nil
}

// Result of an action.
type Result struct {
	Plan   Plan     `json:"plan"`
	DryRun bool     `json:"dry_run"`
	Output []string `json:"output"`
}

// Do checks an action against a fresh state of the host and, unless dryRun,
// runs it. who names the client for the event log (an API token name).
func (s *Service) Do(ctx context.Context, who, node, action string, p Params, dryRun bool) (Result, error) {
	h, err := s.host(ctx, node)
	if err != nil {
		return Result{}, err
	}
	l := s.lock(h.NodeID)
	l.Lock()
	defer l.Unlock()
	st, err := s.state(ctx, h)
	if err != nil {
		return Result{}, err
	}
	if !st.ZFS {
		return Result{}, &HostError{Msg: "no ZFS on " + node}
	}
	plan, err := Make(&st, action, p)
	if err != nil {
		return Result{}, err
	}
	res := Result{Plan: plan, DryRun: dryRun, Output: []string{}}
	if dryRun {
		return res, nil
	}
	lines, err := s.script(ctx, h.NodeID, "ZFS: "+plan.Command, plan.Script, plan.Timeout)
	res.Output = tail(lines, 200)
	payload := map[string]any{"node": node, "action": action, "command": plan.Command, "client": who}
	if err != nil {
		payload["error"] = err.Error()
		s.event(ctx, h, "zfs.action_failed", payload)
		var re *RunError
		if errors.As(err, &re) {
			re.Output = res.Output
			return res, re
		}
		return res, err
	}
	s.event(ctx, h, "zfs.action_done", payload)
	return res, nil
}

func (s *Service) event(ctx context.Context, h pvehost.Host, action string, payload map[string]any) {
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: h.NodeID.String(),
		Action: action, Payload: payload}); err != nil && s.log != nil {
		s.log.Warn("zfsops: event", "err", err)
	}
}

func tail(l []string, n int) []string {
	if len(l) > n {
		return l[len(l)-n:]
	}
	if l == nil {
		return []string{}
	}
	return l
}

type capture struct{ lines []string }

func (c *capture) Logf(format string, args ...any) {
	c.lines = append(c.lines, strings.Split(strings.TrimRight(fmt.Sprintf(format, args...), "\n"), "\n")...)
}
func (c *capture) Flush(context.Context) error { return nil }

type memState struct{ b []byte }

func (m *memState) State(v any) bool {
	if m.b == nil {
		return false
	}
	return json.Unmarshal(m.b, v) == nil
}

func (m *memState) SetState(_ context.Context, v any) error {
	b, err := json.Marshal(v)
	m.b = b
	return err
}

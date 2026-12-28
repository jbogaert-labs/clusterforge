package bootorder

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Jonasz1996/clusterforge/internal/deps"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/jobs"
	"github.com/Jonasz1996/clusterforge/internal/proxmox"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/topo"
)

// Plugin is the key of the plugin.
const Plugin = "opstartvolgorde"

// KindApply is the kind of task that writes the order of one host to Proxmox.
const KindApply = "bootorder.apply"

const (
	// DefaultDelay is the wait after a guest that others wait for, until an
	// administrator chooses another.
	DefaultDelay = 30
	// MaxDelay is the longest wait: with more, a host with many layers takes
	// too long to come up.
	MaxDelay = 600
)

// FieldError is a wrong value in a request.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// ConflictError: the request does not fit the state of things.
type ConflictError struct{ Msg string }

func (e *ConflictError) Error() string { return e.Msg }

// ErrNotFound: no such host or guest.
var ErrNotFound = errors.New("deze host of gast kent ClusterForge niet")

// Service works out the start order and applies it.
type Service struct {
	pool *pgxpool.Pool
	q    *store.Queries
	ev   *events.Writer
	log  *slog.Logger
	topo *topo.Service
	deps *deps.Service
	pve  *proxmox.Service
	jobs *jobs.Runner
}

// NewService makes the service and registers its task with the runner.
func NewService(pool *pgxpool.Pool, ev *events.Writer, log *slog.Logger, tp *topo.Service, dp *deps.Service, pve *proxmox.Service, runner *jobs.Runner) *Service {
	s := &Service{pool: pool, q: store.New(pool), ev: ev, log: log, topo: tp, deps: dp, pve: pve, jobs: runner}
	if runner != nil {
		runner.Register(KindApply, s.runApply)
		// Every guest is a step of its own, so a retry only does what failed.
		runner.Retryable(KindApply)
	}
	return s
}

// GuestView is one guest on the page.
type GuestView struct {
	VMID int    `json:"vmid"`
	Type string `json:"type"`
	Name string `json:"name"`
	// NodeID is the ClusterForge node on the guest.
	NodeID  *uuid.UUID `json:"node_id,omitempty"`
	Cluster string     `json:"cluster,omitempty"`
	OnBoot  bool       `json:"onboot"`
	State   string     `json:"state"`
	Pin     string     `json:"pin"`
	Current Startup    `json:"current"`
	// Proposed is the setting after applying.
	Proposed Startup  `json:"proposed"`
	Needs    []Link   `json:"needs"`
	NeededBy []Link   `json:"needed_by"`
	Notes    []string `json:"notes"`
}

// HostView is the plan of one host.
type HostView struct {
	ConnectionID uuid.UUID `json:"connection_id"`
	Connection   string    `json:"connection"`
	Host         string    `json:"host"`
	Online       bool      `json:"online"`
	// Changes is how many guests get another setting when the plan is
	// applied.
	Changes int         `json:"changes"`
	Guests  []GuestView `json:"guests"`
}

// View is what the page shows.
type View struct {
	DelaySeconds    int        `json:"delay_seconds"`
	MaxDelaySeconds int        `json:"max_delay_seconds"`
	Hosts           []HostView `json:"hosts"`
}

type guestKey struct {
	conn uuid.UUID
	vmid int
}

// Delay gives the wait after a guest that others wait for.
func (s *Service) Delay(ctx context.Context) (int, error) {
	var d int
	err := s.pool.QueryRow(ctx, `SELECT delay_seconds FROM startup_order_settings`).Scan(&d)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultDelay, nil
	}
	return d, err
}

func (s *Service) pins(ctx context.Context) (map[guestKey]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT connection_id, vmid, pin FROM startup_order_pins`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[guestKey]string{}
	for rows.Next() {
		var k guestKey
		var pin string
		if err := rows.Scan(&k.conn, &k.vmid, &pin); err != nil {
			return nil, err
		}
		out[k] = pin
	}
	return out, rows.Err()
}

// loaded is what the plan is made from, and the plan.
type loaded struct {
	model topo.Model
	plans []HostPlan
	delay int
}

func (s *Service) load(ctx context.Context) (loaded, error) {
	var w loaded
	var err error
	if w.delay, err = s.Delay(ctx); err != nil {
		return w, err
	}
	if w.model, err = s.topo.Load(ctx); err != nil {
		return w, err
	}
	graph, err := s.deps.Load(ctx)
	if err != nil {
		return w, err
	}
	pins, err := s.pins(ctx)
	if err != nil {
		return w, err
	}
	w.plans = Plan(guestsOf(w.model, graph, pins), EdgesOf(graph), w.delay)
	return w, nil
}

// guestsOf turns the guests of the model into the guests of the plan. A
// template and a temporary guest of a backup check are no part of it.
func guestsOf(m topo.Model, graph *deps.Graph, pins map[guestKey]string) []Guest {
	var out []Guest
	for _, g := range m.Guests {
		if g.Template || g.Pool == proxmox.SandboxPool {
			continue
		}
		name := cmp.Or(g.Hostname, g.Name, fmt.Sprintf("VM %d", g.VMID))
		pg := Guest{Conn: g.Conn, VMID: g.VMID, Type: g.Type, Label: name, Host: g.Host, NodeID: g.NodeID, HA: g.HA(), Pin: pins[guestKey{g.Conn, g.VMID}]}
		// A configuration from before ClusterForge read the start order
		// counts as not read: its guest may have an order in Proxmox.
		if g.Config != nil && g.Config.StartupRead {
			pg.Read, pg.OnBoot, pg.Current = true, g.Config.OnBoot, ParseStartup(g.Config.Startup)
		}
		if g.NodeID != nil {
			if n, ok := graph.Node(*g.NodeID); ok && n.ClusterID != nil {
				if c, ok := graph.Cluster(*n.ClusterID); ok {
					pg.Cluster = c.Name
				}
			}
		}
		out = append(out, pg)
	}
	return out
}

// EdgesOf reads from the dependencies which node needs which. A service of a
// cluster runs on every active node of that cluster. A need within one
// cluster or one node gives no edge: those services start together. Neither
// does a need for a service of a cluster on a node of that cluster itself:
// the service runs there too. A need that someone set to ignore does not
// count; a suggested one does, and says so.
func EdgesOf(g *deps.Graph) []Edge {
	byCluster := map[uuid.UUID][]uuid.UUID{}
	for _, n := range g.Nodes {
		if n.Active && n.ClusterID != nil {
			byCluster[*n.ClusterID] = append(byCluster[*n.ClusterID], n.ID)
		}
	}
	nodesOf := func(s deps.Svc) []uuid.UUID {
		switch {
		case s.NodeID != nil:
			return []uuid.UUID{*s.NodeID}
		case s.ClusterID != nil:
			return byCluster[*s.ClusterID]
		}
		return nil
	}
	var out []Edge
	for _, d := range g.Deps {
		from, ok := g.Service(d.From)
		to, ok2 := g.Service(d.To)
		if !ok || !ok2 || d.State == deps.StateIgnored || from.State == deps.StateIgnored || to.State == deps.StateIgnored {
			continue
		}
		fg, tg := g.GroupOf(from), g.GroupOf(to)
		if fg.Key == tg.Key {
			continue
		}
		what := fmt.Sprintf("%s → %s", where(from.Name, fg.Name), where(to.Name, tg.Name))
		if d.State == deps.StateSuggested {
			what = fmt.Sprintf("%s (voorgesteld)", what)
		}
		providers := nodesOf(to)
		for _, c := range nodesOf(from) {
			if slices.Contains(providers, c) {
				continue
			}
			for _, p := range providers {
				out = append(out, Edge{Consumer: c, Provider: p, Service: to.ID, What: what})
			}
		}
	}
	return out
}

// where names a service with the cluster or node it runs on; a service that
// is called like its node is said once.
func where(service, group string) string {
	if strings.EqualFold(service, group) {
		return service
	}
	return service + " in " + group
}

// View gives the plan of every host.
func (s *Service) View(ctx context.Context) (View, error) {
	w, err := s.load(ctx)
	if err != nil {
		return View{}, err
	}
	v := View{DelaySeconds: w.delay, MaxDelaySeconds: MaxDelay, Hosts: []HostView{}}
	online := map[topo.HostRef]bool{}
	for _, h := range w.model.Hosts {
		online[topo.HostRef{Conn: h.Conn, Name: h.Name}] = h.Online
	}
	for _, hp := range w.plans {
		hv := HostView{ConnectionID: hp.Conn, Connection: w.model.ConnName(hp.Conn), Host: hp.Host,
			Online: online[topo.HostRef{Conn: hp.Conn, Name: hp.Host}], Changes: hp.Changes, Guests: []GuestView{}}
		for _, it := range hp.Items {
			hv.Guests = append(hv.Guests, GuestView{VMID: it.VMID, Type: it.Type, Name: it.Label, NodeID: it.NodeID, Cluster: it.Cluster,
				OnBoot: it.OnBoot, State: it.State, Pin: it.Pin, Current: it.Current, Proposed: it.Proposed,
				Needs: it.Needs, NeededBy: it.NeededBy, Notes: it.Notes})
		}
		v.Hosts = append(v.Hosts, hv)
	}
	// By the name of the connection, then the host, as the other pages do.
	slices.SortStableFunc(v.Hosts, func(a, b HostView) int {
		return cmp.Or(cmp.Compare(a.Connection, b.Connection), cmp.Compare(a.Host, b.Host))
	})
	return v, nil
}

func userID(actor events.Actor) *uuid.UUID {
	if actor.Type != store.ActorTypeUser {
		return nil
	}
	if id, err := uuid.Parse(actor.ID); err == nil {
		return &id
	}
	return nil
}

// SetDelay saves the wait after a guest that others wait for.
func (s *Service) SetDelay(ctx context.Context, actor events.Actor, seconds int) error {
	if seconds < 0 || seconds > MaxDelay {
		return &FieldError{fmt.Sprintf("de wachttijd ligt tussen 0 en %d seconden", MaxDelay)}
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		was := DefaultDelay
		if err := tx.QueryRow(ctx, `SELECT delay_seconds FROM startup_order_settings FOR UPDATE`).Scan(&was); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO startup_order_settings (singleton, delay_seconds, updated_by) VALUES (true, $1, $2)
			ON CONFLICT (singleton) DO UPDATE SET delay_seconds = excluded.delay_seconds, updated_by = excluded.updated_by, updated_at = now()`,
			seconds, userID(actor)); err != nil {
			return err
		}
		if was == seconds {
			return nil
		}
		return s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "startup_order", SubjectID: "settings",
			Action: "startup_order.settings_changed", Payload: map[string]any{"delay_seconds": seconds, "was": was}})
	})
}

// SetPin fixes the place of one guest, or with PinAuto gives it back to the
// dependencies.
func (s *Service) SetPin(ctx context.Context, actor events.Actor, conn uuid.UUID, vmid int, pin string) error {
	if !KnownPin(pin) {
		return &FieldError{"kies vanzelf, eerst of met rust laten"}
	}
	m, err := s.topo.Load(ctx)
	if err != nil {
		return err
	}
	g, ok := m.Guest(conn, vmid)
	if !ok || g.Template {
		return ErrNotFound
	}
	name := cmp.Or(g.Hostname, g.Name, fmt.Sprintf("VM %d", g.VMID))
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var was string
		if err := tx.QueryRow(ctx, `SELECT pin FROM startup_order_pins WHERE connection_id = $1 AND vmid = $2 FOR UPDATE`, conn, vmid).Scan(&was); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if was == pin {
			return nil
		}
		if pin == PinAuto {
			if _, err := tx.Exec(ctx, `DELETE FROM startup_order_pins WHERE connection_id = $1 AND vmid = $2`, conn, vmid); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `INSERT INTO startup_order_pins (connection_id, vmid, pin, updated_by) VALUES ($1, $2, $3, $4)
			ON CONFLICT (connection_id, vmid) DO UPDATE SET pin = excluded.pin, updated_by = excluded.updated_by, updated_at = now()`,
			conn, vmid, pin, userID(actor)); err != nil {
			return err
		}
		return s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "startup_order", SubjectID: fmt.Sprintf("%s/%d", conn, vmid),
			Action: "startup_order.pin_changed", Payload: map[string]any{"guest": name, "vmid": vmid, "host": g.Host, "pin": pin, "was": was}})
	})
}

// change is what one guest gets, as the task carries it.
type change struct {
	VMID int    `json:"vmid"`
	Name string `json:"name"`
	// Type is qemu or lxc and Pool the resource pool of the guest: what
	// Proxmox looks at for the privileges of the token.
	Type string `json:"type"`
	Pool string `json:"pool,omitempty"`
	// Order is the place of the guest. Up is the wait after it; nil leaves
	// the wait the guest has.
	Order int  `json:"order"`
	Up    *int `json:"up,omitempty"`
	// Startup is the setting as the page proposed it.
	Startup string `json:"startup"`
}

type applyParams struct {
	ConnectionID uuid.UUID `json:"connection_id"`
	Host         string    `json:"host"`
	Changes      []change  `json:"changes"`
}

// Apply starts the task that writes the proposed order of one host to
// Proxmox. The task carries the settings as the administrator saw them.
func (s *Service) Apply(ctx context.Context, actor events.Actor, conn uuid.UUID, host string) (store.Job, error) {
	if s.jobs == nil || s.pve == nil || !s.pve.Enabled() {
		return store.Job{}, &ConflictError{"de Proxmox-koppeling is niet beschikbaar"}
	}
	w, err := s.load(ctx)
	if err != nil {
		return store.Job{}, err
	}
	i := slices.IndexFunc(w.plans, func(hp HostPlan) bool { return hp.Conn == conn && hp.Host == host })
	if i < 0 {
		return store.Job{}, ErrNotFound
	}
	p := applyParams{ConnectionID: conn, Host: host}
	for _, it := range w.plans[i].Items {
		if it.State == StateChange {
			c := change{VMID: it.VMID, Name: it.Label, Type: it.Type, Order: it.Proposed.Order, Startup: it.Proposed.String()}
			if g, ok := w.model.Guest(conn, it.VMID); ok {
				c.Pool = g.Pool
			}
			if it.SetsUp {
				c.Up = &it.Proposed.Up
			}
			p.Changes = append(p.Changes, c)
		}
	}
	if len(p.Changes) == 0 {
		return store.Job{}, &ConflictError{fmt.Sprintf("de opstartvolgorde van %s staat al goed", host)}
	}
	// A token without the privileges would fail on every guest: say so
	// here, with what to do. When Proxmox does not tell, the task finds out.
	if api, pc, err := s.pve.APIFor(ctx, conn); err == nil {
		if missing, err := missingPrivs(ctx, api, p.Changes); err == nil && len(missing) > 0 {
			return store.Job{}, &ConflictError{noPrivs(pc.Name, missing)}
		}
	}
	title := fmt.Sprintf("Opstartvolgorde toepassen op %s (%d gasten)", host, len(p.Changes))
	if len(p.Changes) == 1 {
		title = fmt.Sprintf("Opstartvolgorde toepassen op %s (1 gast)", host)
	}
	return s.jobs.Enqueue(ctx, jobs.Spec{Kind: KindApply, Title: title, Params: p, ProxmoxID: &conn, Actor: actor})
}

// The privileges Proxmox asks to change the start order of a guest:
// VM.Config.Options on the guest or on its pool, and for a VM also
// Sys.Modify on /, since the order changes what the host does at boot.
const (
	privOptions = "VM.Config.Options"
	privSys     = "Sys.Modify"
)

// missingPrivs says which of those privileges the token lacks for these
// guests. An error means Proxmox did not tell.
func missingPrivs(ctx context.Context, api proxmox.API, changes []change) ([]string, error) {
	seen := map[string]map[string]bool{}
	on := func(path string) (map[string]bool, error) {
		if p, ok := seen[path]; ok {
			return p, nil
		}
		p, err := api.Permissions(ctx, path)
		if err != nil {
			return nil, err
		}
		seen[path] = p
		return p, nil
	}
	var missing []string
	vm := false
	for _, c := range changes {
		vm = vm || c.Type == "qemu"
		if slices.Contains(missing, privOptions) {
			continue
		}
		p, err := on(fmt.Sprintf("/vms/%d", c.VMID))
		if err != nil {
			return nil, err
		}
		if !p[privOptions] && c.Pool != "" {
			if p, err = on("/pool/" + c.Pool); err != nil {
				return nil, err
			}
		}
		if !p[privOptions] {
			missing = append(missing, privOptions)
		}
	}
	if vm {
		p, err := on("/")
		if err != nil {
			return nil, err
		}
		if !p[privSys] {
			missing = append(missing, privSys)
		}
	}
	return missing, nil
}

// noPrivs says which privileges the token of a connection lacks and how to
// give them. ClusterForge is the role from the help of the connection page.
func noPrivs(conn string, missing []string) string {
	if len(missing) == 1 {
		return fmt.Sprintf("het API-token van %s mag de startvolgorde niet wijzigen: het recht %s ontbreekt. Geef het aan de rol van het token, op een Proxmox-host: pveum role modify ClusterForge --append 1 --privs \"%s\"",
			conn, missing[0], missing[0])
	}
	return fmt.Sprintf("het API-token van %s mag de startvolgorde niet wijzigen: de rechten %s ontbreken. Geef ze aan de rol van het token, op een Proxmox-host: pveum role modify ClusterForge --append 1 --privs \"%s\"",
		conn, strings.Join(missing, ", "), strings.Join(missing, " "))
}

// runApply writes the settings to Proxmox, one guest per step. A guest that
// fails does not stop the others; the task then fails at the end, and a
// retry does only what is left.
//
// Every step reads the setting the guest has in Proxmox at that moment and
// only changes the place and, for a guest others wait for, the wait. What
// someone set in Proxmox since the last read of the configurations, such as
// the wait at shutdown, stays.
func (s *Service) runApply(ctx context.Context, j *jobs.Job) error {
	var p applyParams
	if err := j.Decode(&p); err != nil {
		return err
	}
	api, pc, err := s.pve.APIFor(ctx, p.ConnectionID)
	if err != nil {
		return err
	}
	// Where the guests are now: one may have moved since the plan was made.
	res, err := api.Resources(ctx)
	if err != nil {
		return err
	}
	where := map[int]proxmox.Guest{}
	for _, r := range res {
		if r.Type == "qemu" || r.Type == "lxc" {
			where[r.VMID] = proxmox.Guest{Type: r.Type, Node: r.Node, VMID: r.VMID}
		}
	}
	var applied, failed []string
	for _, c := range p.Changes {
		// set is the setting the guest has after the step; it stays empty
		// for a step that an earlier attempt of this task already did.
		set := ""
		err := j.Step(ctx, fmt.Sprintf("%s (%d): %s", c.Name, c.VMID, c.Startup), func(ctx context.Context, st *jobs.Step) error {
			g, ok := where[c.VMID]
			switch {
			case !ok:
				return fmt.Errorf("gast %d bestaat niet meer in Proxmox", c.VMID)
			case g.Node != p.Host:
				// The order only counts on the host it was worked out for.
				return fmt.Errorf("gast %d staat intussen op %s; bekijk de volgorde opnieuw", c.VMID, g.Node)
			}
			raw, err := api.Config(ctx, g)
			if err != nil {
				return err
			}
			was := ParseStartup(proxmox.ParseGuestConfig(raw).Startup)
			next := Startup{Order: c.Order, Up: was.Up, Down: was.Down}
			if c.Up != nil {
				next.Up = *c.Up
			}
			if next != was {
				upid, err := api.SetConfig(ctx, g, url.Values{"startup": {next.String()}})
				var pe *proxmox.Error
				if errors.As(err, &pe) && pe.Code == http.StatusForbidden {
					// Say which privilege, and how to give it.
					missing, merr := missingPrivs(ctx, api, []change{c})
					if merr != nil || len(missing) == 0 {
						missing = []string{privOptions, privSys}
					}
					return errors.New(noPrivs(pc.Name, missing))
				}
				if err != nil {
					return err
				}
				if upid != "" {
					if err := s.pve.WaitTask(ctx, api, upid, st); err != nil {
						return err
					}
				}
			}
			// After the task of Proxmox, whose output replaces the lines of
			// the step.
			st.Logf("startup: %s → %s", cmp.Or(was.String(), "-"), next.String())
			set = next.String()
			// The page shows the new setting without waiting for the next
			// round that reads the configurations.
			return s.q.SetGuestConfigStartup(ctx, store.SetGuestConfigStartupParams{ConnectionID: p.ConnectionID, Vmid: int32(c.VMID), Startup: &set})
		})
		switch {
		case err == nil && set != "":
			applied = append(applied, fmt.Sprintf("%s (%d): %s", c.Name, c.VMID, set))
		case err == nil:
		case jobs.Interrupted(ctx) || jobs.Canceled(ctx):
			return err
		default:
			failed = append(failed, fmt.Sprintf("%s (%d)", c.Name, c.VMID))
		}
	}
	if len(applied) > 0 {
		actor := events.System()
		if j.RequestedBy != nil {
			actor = events.User(*j.RequestedBy)
		}
		_ = s.ev.Write(context.WithoutCancel(ctx), nil, events.Event{Actor: actor, SubjectType: "startup_order", SubjectID: fmt.Sprintf("%s/%s", p.ConnectionID, p.Host),
			Action: "startup_order.applied", Payload: map[string]any{"host": p.Host, "count": len(applied), "guests": applied, "failed": len(failed)}})
	}
	if len(failed) > 0 {
		return fmt.Errorf("niet gelukt voor %s; probeer de taak opnieuw", strings.Join(failed, ", "))
	}
	return nil
}

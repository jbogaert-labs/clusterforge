package pvehost

// Testronde 30/11, punt 13: spelmodus. Op een Proxmox-host die ook een
// werkplek is (I9) zet je tijdelijk gasten uit om hem vrij te maken. Je
// kiest zelf welke; ClusterForge stelt de vorige keuze voor, waarschuwt als
// een cluster daardoor onder zijn volle bezetting (bv. 3/3) zakt en weigert
// dat zonder uitdrukkelijk akkoord. Na het gekozen aantal uur komt er een
// herinnering; Spelmodus stoppen start de gasten weer (met bevestiging).
// Zolang de spelmodus loopt, tellen die gasten niet als "dienst plat".

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// GameModeMaxHours is de langste spelmodus vóór de herinnering.
const GameModeMaxHours = 72

// GameGuest is een gast op de host, met wat uitzetten betekent.
type GameGuest struct {
	VMID   int      `json:"vmid"`
	Type   string   `json:"type"`
	Name   string   `json:"name"`
	Status string   `json:"status"`
	OnBoot bool     `json:"onboot"`
	Tags   []string `json:"tags,omitempty"`
	// Cluster als de gast een node van een ClusterForge-cluster is.
	Cluster *GameCluster `json:"cluster,omitempty"`
	// Previous: de gast stond in de vorige spelmodus van deze host.
	Previous bool `json:"previous"`
}

// GameCluster is het cluster van een gast.
type GameCluster struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Env     string    `json:"environment"`
	Node    string    `json:"node"`
	Members int       `json:"members"`
	Running int       `json:"running"`
}

// GameMode is een lopende spelmodus.
type GameMode struct {
	ID        uuid.UUID `json:"id"`
	NodeID    uuid.UUID `json:"node_id"`
	Hostname  string    `json:"hostname"`
	PVENode   string    `json:"pve_node"`
	VMIDs     []int     `json:"vmids"`
	StartedAt time.Time `json:"started_at"`
	RemindAt  time.Time `json:"remind_at"`
}

// GameView is wat de pagina van een host toont.
type GameView struct {
	Host   Host        `json:"host"`
	Guests []GameGuest `json:"guests"`
	Active *GameMode   `json:"active,omitempty"`
}

func gameMode(g store.GameMode, hostname string) *GameMode {
	m := &GameMode{ID: g.ID, NodeID: g.NodeID, Hostname: hostname, PVENode: g.PveNode, StartedAt: g.StartedAt, RemindAt: g.RemindAt}
	for _, v := range g.Vmids {
		m.VMIDs = append(m.VMIDs, int(v))
	}
	return m
}

// GameView geeft de gasten van een host en de lopende spelmodus.
func (s *Service) GameView(ctx context.Context, nodeID uuid.UUID) (GameView, error) {
	h, err := s.Host(ctx, nodeID)
	if err != nil {
		return GameView{}, err
	}
	v := GameView{Host: h, Guests: []GameGuest{}}
	if g, err := s.q.ActiveGameMode(ctx, nodeID); err == nil {
		v.Active = gameMode(g, h.Hostname)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	var prev []int32
	if v.Active != nil {
		for _, id := range v.Active.VMIDs {
			prev = append(prev, int32(id))
		}
	} else if g, err := s.q.LastGameMode(ctx, nodeID); err == nil {
		prev = g.Vmids
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return v, err
	}
	inv, err := s.Inventory(ctx, nodeID)
	if err != nil {
		return v, err
	}
	clusters, err := s.guestClusters(ctx, h)
	if err != nil {
		return v, err
	}
	for _, g := range inv.Guests {
		if g.Template {
			continue
		}
		v.Guests = append(v.Guests, GameGuest{VMID: g.VMID, Type: g.Type, Name: g.Name, Status: g.Status, OnBoot: g.OnBoot, Tags: g.Tags,
			Cluster: clusters[g.VMID], Previous: slices.Contains(prev, int32(g.VMID))})
	}
	sort.Slice(v.Guests, func(i, j int) bool { return v.Guests[i].VMID < v.Guests[j].VMID })
	return v, nil
}

func (s *Service) guestClusters(ctx context.Context, h Host) (map[int]*GameCluster, error) {
	out := map[int]*GameCluster{}
	if h.ConnectionID == nil {
		return out, nil
	}
	rows, err := s.q.ListGuestClusterMembers(ctx, h.ConnectionID)
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[int(r.Vmid)] = &GameCluster{ID: r.ClusterID, Name: r.ClusterName, Env: string(r.ClusterEnv), Node: r.Hostname,
			Members: int(r.Members), Running: int(r.Running)}
	}
	return out, nil
}

// GameWarnings zegt welke clusters onder hun volle bezetting zakken als de
// gekozen gasten uitgaan.
func GameWarnings(guests []GameGuest, vmids []int) []string {
	type impact struct {
		c    *GameCluster
		stop int
	}
	by := map[uuid.UUID]*impact{}
	var order []uuid.UUID
	for _, g := range guests {
		if g.Cluster == nil || g.Status != "running" || !slices.Contains(vmids, g.VMID) {
			continue
		}
		im, ok := by[g.Cluster.ID]
		if !ok {
			im = &impact{c: g.Cluster}
			by[g.Cluster.ID] = im
			order = append(order, g.Cluster.ID)
		}
		im.stop++
	}
	var out []string
	for _, id := range order {
		im := by[id]
		after := max(im.c.Running-im.stop, 0)
		if after >= im.c.Members {
			continue
		}
		w := fmt.Sprintf("cluster %s zakt van %d/%d naar %d/%d", im.c.Name, im.c.Running, im.c.Members, after, im.c.Members)
		switch {
		case after == 0:
			w += " en ligt dan plat"
		case after*2 <= im.c.Members:
			w += " en verliest zijn meerderheid (quorum)"
		}
		if im.c.Env == "prod" {
			w += " (productie)"
		}
		out = append(out, w)
	}
	return out
}

// GameStart is een verzoek om de spelmodus te starten.
type GameStart struct {
	NodeID uuid.UUID
	VMIDs  []int
	Hours  int
	// AcceptDegraded: de gebruiker zag de waarschuwingen over clusters en
	// gaat akkoord.
	AcceptDegraded bool
}

// StartGameMode zet de gekozen gasten netjes uit en onthoudt de spelmodus.
func (s *Service) StartGameMode(ctx context.Context, actor events.Actor, userID *uuid.UUID, in GameStart) (*GameMode, []store.Job, error) {
	if len(in.VMIDs) == 0 {
		return nil, nil, ValidationError{"kies minstens één gast"}
	}
	if in.Hours < 1 || in.Hours > GameModeMaxHours {
		return nil, nil, ValidationError{fmt.Sprintf("kies tussen 1 en %d uur", GameModeMaxHours)}
	}
	v, err := s.GameView(ctx, in.NodeID)
	if err != nil {
		return nil, nil, err
	}
	if v.Active != nil {
		return nil, nil, ValidationError{"de spelmodus loopt al op " + v.Host.Hostname}
	}
	if why := v.Host.Ready(); why != "" {
		return nil, nil, ValidationError{why}
	}
	for _, id := range in.VMIDs {
		if !slices.ContainsFunc(v.Guests, func(g GameGuest) bool { return g.VMID == id }) {
			return nil, nil, ValidationError{fmt.Sprintf("%d staat niet op %s", id, v.Host.PVENode)}
		}
	}
	if w := GameWarnings(v.Guests, in.VMIDs); len(w) > 0 && !in.AcceptDegraded {
		return nil, nil, ValidationError{"let op: " + strings.Join(w, "; ") + ". Bevestig dat je dat wilt."}
	}
	ids := make([]int32, len(in.VMIDs))
	for i, id := range in.VMIDs {
		ids[i] = int32(id)
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)
	g, err := s.q.InsertGameMode(ctx, store.InsertGameModeParams{NodeID: in.NodeID, ConnectionID: v.Host.ConnectionID, PveNode: v.Host.PVENode,
		Vmids: ids, StartedBy: userID, RemindAt: time.Now().Add(time.Duration(in.Hours) * time.Hour)})
	if err != nil {
		return nil, nil, err
	}
	var jobs []store.Job
	for _, gu := range v.Guests {
		if !slices.Contains(ids, int32(gu.VMID)) || gu.Status != "running" {
			continue
		}
		j, err := s.Start(ctx, actor, Request{NodeID: in.NodeID, Op: protocol.PVERun{Action: protocol.PVEShutdown, Type: gu.Type, VMID: gu.VMID}})
		if err != nil {
			return gameMode(g, v.Host.Hostname), jobs, err
		}
		jobs = append(jobs, j)
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "node", SubjectID: in.NodeID.String(), Action: "game_mode.started",
		Payload: map[string]any{"host": v.Host.Hostname, "vmids": vmidList(ids), "count": len(ids), "hours": in.Hours}}); err != nil {
		s.log.Warn("event schrijven mislukt", "err", err)
	}
	return gameMode(g, v.Host.Hostname), jobs, nil
}

// EndGameMode stopt de spelmodus; met start gaan de gasten die nu uit
// staan weer aan.
func (s *Service) EndGameMode(ctx context.Context, actor events.Actor, userID *uuid.UUID, nodeID uuid.UUID, start bool) ([]store.Job, error) {
	cur, err := s.q.ActiveGameMode(ctx, nodeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ValidationError{"er loopt geen spelmodus op deze host"}
	}
	if err != nil {
		return nil, err
	}
	var jobs []store.Job
	if start {
		inv, err := s.Inventory(ctx, nodeID)
		if err != nil {
			return nil, err
		}
		for _, g := range inv.Guests {
			if !slices.Contains(cur.Vmids, int32(g.VMID)) || g.Status != "stopped" {
				continue
			}
			j, err := s.Start(ctx, actor, Request{NodeID: nodeID, Op: protocol.PVERun{Action: protocol.PVEStart, Type: g.Type, VMID: g.VMID}})
			if err != nil {
				return jobs, err
			}
			jobs = append(jobs, j)
		}
	}
	if _, err := s.q.EndGameMode(ctx, store.EndGameModeParams{ID: cur.ID, EndedBy: userID}); err != nil {
		return jobs, err
	}
	hostname := cur.PveNode
	if h, err := s.Host(ctx, nodeID); err == nil {
		hostname = h.Hostname
	}
	if err := s.ev.Write(ctx, nil, events.Event{Actor: actor, SubjectType: "node", SubjectID: nodeID.String(), Action: "game_mode.ended",
		Payload: map[string]any{"host": hostname, "vmids": vmidList(cur.Vmids), "started": start}}); err != nil {
		s.log.Warn("event schrijven mislukt", "err", err)
	}
	return jobs, nil
}

// ActiveGameModes geeft de lopende spelmodi.
func (s *Service) ActiveGameModes(ctx context.Context) ([]GameMode, error) {
	rows, err := s.q.ListActiveGameModes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]GameMode, 0, len(rows))
	for _, r := range rows {
		out = append(out, *gameMode(store.GameMode{ID: r.ID, NodeID: r.NodeID, PveNode: r.PveNode, Vmids: r.Vmids, StartedAt: r.StartedAt, RemindAt: r.RemindAt}, r.Hostname))
	}
	return out, nil
}

// GameModeReminders schrijft voor elke spelmodus waarvan de tijd om is één
// event game_mode.reminder; de meldingen sturen het door.
func (s *Service) GameModeReminders(ctx context.Context) error {
	rows, err := s.q.DueGameModes(ctx, time.Now())
	if err != nil {
		return err
	}
	for _, r := range rows {
		if err := s.ev.Write(ctx, nil, events.Event{Actor: events.System(), SubjectType: "node", SubjectID: r.NodeID.String(), Action: "game_mode.reminder",
			Payload: map[string]any{"host": r.Hostname, "vmids": vmidList(r.Vmids), "since": r.StartedAt.UTC().Format(time.RFC3339)}}); err != nil {
			return err
		}
	}
	return nil
}

func vmidList(ids []int32) string {
	out := make([]string, len(ids))
	for i, v := range ids {
		out[i] = strconv.Itoa(int(v))
	}
	return strings.Join(out, ", ")
}

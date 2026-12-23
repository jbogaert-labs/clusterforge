package selfhost

import (
	"context"
	"fmt"
	"golang.org/x/mod/semver"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/noderun"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Incident 6/12: één CF-node viel weg en geen enkele andere nam het VIP
// over (server gefaald, 25 MB vrij geheugen). Niemand wist het vooraf. De
// bewaking vraagt daarom elke paar minuten aan elke node van het eigen
// cluster of hij de server kan overnemen (clusterforge-ctl.sh klaar) en
// geeft een alarm als een node dat niet kan, en een melding als het weer
// goed is. Een node die offline is, valt onder de gewone node-alarmen.

// Readiness is wat clusterforge-ctl.sh klaar over een node zegt.
type Readiness struct {
	Ready  bool
	Reason string
	MemMB  int
	Fixed  string
	VIP    bool
	// Image is CF_IMAGE uit image.env op die node; HasImage zegt of de
	// template het al meldt (oudere clusterforge-ctl.sh niet).
	Image    string
	HasImage bool
}

func parseReadiness(lines []string) (Readiness, bool) {
	var r Readiness
	seen := false
	for _, l := range lines {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		switch k {
		case "klaar":
			r.Ready, seen = v == "1", true
		case "reden":
			r.Reason = v
		case "mem_mb":
			_, _ = fmt.Sscanf(v, "%d", &r.MemMB)
		case "hersteld":
			r.Fixed = v
		case "vip":
			r.VIP = v == "1"
		case "image":
			r.Image, r.HasImage = v, true
		}
	}
	return r, seen
}

// standbyWatch onthoudt per node de laatste toestand, zodat een alarm maar
// één keer komt.
type standbyWatch struct {
	mu    sync.Mutex
	state map[uuid.UUID]string // "" = klaar, anders de reden
}

// WatchStandbys controleert om de every of elke node van het eigen cluster
// klaar staat. paused (alleen-lezen) slaat een ronde over.
func (s *Service) WatchStandbys(ctx context.Context, every time.Duration, paused func() bool) {
	if s.Cluster == "" {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	// Bug 8/12 (tweede keer): na de noodweg bijwerken start de server
	// opnieuw; de eerste ronde kwam pas na every, en dan was het image op de
	// standbys al met de hand gelijkgezet. Nu een eerste ronde kort na de
	// start.
	first := time.NewTimer(s.firstCheck())
	defer first.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-first.C:
		case <-t.C:
		}
		if paused != nil && paused() {
			continue
		}
		if err := s.CheckStandbys(ctx); err != nil {
			s.log.Debug("standby-controle", "err", err)
		}
	}
}

// CheckStandbys doet één ronde.
func (s *Service) CheckStandbys(ctx context.Context) error {
	cluster, err := s.ownCluster(ctx)
	if err != nil {
		return err
	}
	agents, err := s.agents(ctx)
	if err != nil {
		return err
	}
	var all []seenNode
	for _, a := range agents {
		if a.Cluster == nil || *a.Cluster != cluster || !a.Online || isScanner(a) {
			continue
		}
		c := &capture{}
		rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
		spec := protocol.RunSpec{ID: "cf-klaar-" + uuid.NewString(), Kind: protocol.RunScript, Title: "klaar voor overname", Script: ctl("klaar"), TimeoutSeconds: 30}
		res, err := s.Run.DoWith(rctx, c, &memState{}, a.NodeID, spec)
		cancel()
		if err != nil {
			continue
		}
		r, ok := parseReadiness(c.lines)
		if !ok || res.State != protocol.RunOK {
			// Oude template zonder klaar, of de run faalde: geen oordeel.
			continue
		}
		s.noteReadiness(ctx, cluster, a.NodeID, a.Hostname, r)
		if !r.HasImage {
			// Oudere clusterforge-ctl.sh: het image staat wel in rol.
			rc := &capture{}
			rctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			spec := protocol.RunSpec{ID: "cf-rol-" + uuid.NewString(), Kind: protocol.RunScript, Title: "rol", Script: ctl("rol"), TimeoutSeconds: 30}
			res, err := s.Run.DoWith(rctx, rc, &memState{}, a.NodeID, spec)
			cancel()
			if err == nil && res.State == protocol.RunOK {
				r.Image, r.HasImage = parseRole(rc.lines).Image, true
			}
		}
		all = append(all, seenNode{a, r})
	}
	// Bug 8/12 (punt 1): de noodweg clusterforge-ctl.sh bijwerken zet het
	// image alleen op de VIP-node; een failover startte dan de oude versie
	// op een database die al gemigreerd was. Het image van de VIP-node is
	// de waarheid: elke standby met een ander image krijgt het ook.
	var vip []seenNode
	for _, x := range all {
		if x.r.VIP {
			vip = append(vip, x)
		}
	}
	// De VIP-node hoeft niet "klaar" te zijn (bv. weinig vrij geheugen): deze
	// server draait er, dus zijn image is wat er draait.
	if len(vip) != 1 || !imageRe.MatchString(vip[0].r.Image) {
		if len(vip) != 1 {
			s.log.Info("standby images: no single VIP node; nothing aligned", "vip_nodes", len(vip))
		}
		return nil
	}
	// A server that is behind runs the older version: its image is not the
	// truth. This also covers images without a version, such as a commit.
	if !s.mayAlign(ctx) {
		return nil
	}
	want := vip[0].r.Image
	// Never back: a node that was off during an update and then got the
	// VIP first runs the older version; the others keep the newer one.
	behind := slices.DeleteFunc(lagging(want, all), func(x standbyImage) bool {
		if olderImage(want, x.Image) {
			s.log.Warn("standby image is newer than that of the VIP node; not set back", "node", x.Hostname, "standby", x.Image, "vip", want)
			return true
		}
		return false
	})
	if len(behind) == 0 {
		return nil
	}
	if s.pool != nil {
		if err := s.busy(ctx); err != nil {
			s.log.Info("standby images: an update or move is running; it sets the images itself", "err", err)
			return nil
		}
	}
	for _, x := range behind {
		s.log.Info("aligning the standby image with the VIP node", "node", x.Hostname, "from", x.Image, "to", want)
		s.alignImage(ctx, cluster, x.NodeID, x.Hostname, x.Image, want)
	}
	return nil
}

// mayAlign says whether the image of this server may go to the standbys.
func (s *Service) mayAlign(ctx context.Context) bool {
	if s.pool == nil {
		return true
	}
	b, err := s.CheckSchema(ctx)
	if err != nil {
		s.log.Info("standby images: the database schema could not be checked; nothing aligned", "err", err)
		return false
	}
	if b != nil {
		s.log.Warn("standby images: this server is older than the database schema; nothing aligned", "schema", b.Schema, "known", b.Known)
	}
	return b == nil
}

// olderImage says whether image a is an older release than b (both with a
// version tag such as v0.22.0); false when either has no version.
func olderImage(a, b string) bool {
	va, vb := imageVersion(a), imageVersion(b)
	return va != "" && vb != "" && semver.Compare(va, vb) < 0
}

// imageVersion gives the tag of an image as a semantic version ("v1.2.3"),
// or "" when the tag is not one, such as a commit.
func imageVersion(image string) string {
	tag := image[strings.LastIndex(image, ":")+1:]
	tag = strings.TrimSuffix(tag, "-scanner")
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	if !semver.IsValid(tag) {
		return ""
	}
	return tag
}

// seenNode is een node met wat clusterforge-ctl.sh klaar erover zei.
type seenNode struct {
	a agentRow
	r Readiness
}

// standbyImage is een standby met zijn image.
type standbyImage struct {
	NodeID   uuid.UUID
	Hostname string
	Image    string
}

// lagging geeft de standbys (zonder VIP) waarvan het image afwijkt van want.
// Een node zonder image (nog niet verhuisd) blijft buiten schot.
func lagging(want string, all []seenNode) []standbyImage {
	var out []standbyImage
	for _, v := range all {
		if v.r.VIP || !v.r.HasImage || v.r.Image == "" || v.r.Image == want {
			continue
		}
		out = append(out, standbyImage{v.a.NodeID, v.a.Hostname, v.r.Image})
	}
	return out
}

// alignImage zet het image van de VIP-node op een standby en haalt het
// vooraf, zodat een failover meteen de juiste versie start.
func (s *Service) alignImage(ctx context.Context, cluster, node uuid.UUID, host, from, want string) {
	if s.alignHook != nil {
		s.alignHook(host, want)
		return
	}
	c := &capture{}
	rctx, cancel := context.WithTimeout(ctx, 20*time.Minute)
	defer cancel()
	script := alignScript(want)
	spec := protocol.RunSpec{ID: "cf-image-" + uuid.NewString(), Kind: protocol.RunScript, Title: "image gelijkzetten", Script: script, TimeoutSeconds: 1200}
	res, err := s.Run.DoWith(rctx, c, &memState{}, node, spec)
	payload := map[string]any{"hostname": host, "node_id": node.String(), "from_image": from, "image": want}
	if err != nil || res.State != protocol.RunOK {
		msg := ""
		if err != nil {
			msg = err.Error()
		} else {
			msg = noderun.Describe(res)
		}
		payload["error"] = msg
		s.write(ctx, cluster, "clusterforge.standby_image_failed", payload)
		return
	}
	s.write(ctx, cluster, "clusterforge.standby_image_aligned", payload)
}

func (s *Service) noteReadiness(ctx context.Context, cluster, node uuid.UUID, host string, r Readiness) {
	s.standby.mu.Lock()
	if s.standby.state == nil {
		s.standby.state = map[uuid.UUID]string{}
	}
	prev, known := s.standby.state[node]
	cur := ""
	if !r.Ready {
		cur = r.Reason
		if cur == "" {
			cur = "onbekend"
		}
	}
	s.standby.state[node] = cur
	s.standby.mu.Unlock()

	payload := map[string]any{"hostname": host, "node_id": node.String(), "reason": cur, "mem_mb": r.MemMB, "vip": r.VIP}
	if r.Fixed != "" {
		payload["fixed"] = r.Fixed
		s.write(ctx, cluster, "clusterforge.standby_fixed", payload)
	}
	switch {
	case cur != "" && (!known || prev != cur):
		s.write(ctx, cluster, "clusterforge.standby_not_ready", payload)
	case cur == "" && known && prev != "":
		s.write(ctx, cluster, "clusterforge.standby_ready", payload)
	}
}

func (s *Service) write(ctx context.Context, cluster uuid.UUID, action string, payload map[string]any) {
	if s.standbyHook != nil {
		s.standbyHook(action)
	}
	if s.ev == nil {
		return
	}
	if err := s.ev.Write(context.WithoutCancel(ctx), nil, events.Event{
		Actor: events.System(), SubjectType: "node", SubjectID: fmt.Sprint(payload["node_id"]), ClusterID: &cluster, Action: action, Payload: payload,
	}); err != nil {
		s.log.Warn("writing the audit log failed", "err", err)
	}
}

// alignScript zet het image op een standby en haalt het vooraf.
func alignScript(image string) string {
	return strings.Replace(ctl("set-image", image), "exec "+Ctl, Ctl, 1) +
		Ctl + " pull " + shq(image) + " || echo 'WAARSCHUWING: image vooraf halen mislukte; het gebeurt bij een failover' >&2\n"
}

// firstCheck is hoe lang na de start de eerste ronde komt: de agents moeten
// eerst terug verbonden zijn.
func (s *Service) firstCheck() time.Duration {
	if s.FirstStandbyCheck > 0 {
		return s.FirstStandbyCheck
	}
	return 45 * time.Second
}

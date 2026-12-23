package mailrelay

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/deploy"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/templates"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// ntfy op de Postfix-relay (template 1.1.0, plugin ntfy): de stand per node
// en de knop die de meldingen van ClusterForge erheen laat gaan.

// NtfyCtl is het script van ntfy op de nodes.
const NtfyCtl = "/usr/local/lib/clusterforge/ntfy-ctl.sh"

// Specs leest de gewenste staat en de geheimen van een cluster.
type Specs interface {
	Desired(ctx context.Context, clusterID uuid.UUID) (*deploy.Desired, error)
	OpenSecrets(ctx context.Context, clusterID uuid.UUID, names []string) (map[string]string, error)
}

// Notifier zet de meldingen van ClusterForge.
type Notifier interface {
	UseNtfy(ctx context.Context, actor events.Actor, userID *uuid.UUID, name, base, token, topic string, replace bool) ([]string, error)
	Test(ctx context.Context, channel string) (map[string]string, error)
}

// NtfyInfo is wat de kaart ntfy toont.
type NtfyInfo struct {
	// Available: de template van het cluster kent ntfy (1.1.0 of later).
	Available bool `json:"available"`
	// On: de parameter ntfy staat aan.
	On bool `json:"on"`
	// URL is waar de app ntfy opent; Internal waar ClusterForge naartoe
	// stuurt (het VIP).
	URL      string `json:"url"`
	Internal string `json:"internal"`
	Topic    string `json:"topic"`
	User     string `json:"user"`
	// Apps hebben elk een gebruiker app-<naam> met een eigen token.
	Apps []string `json:"apps"`
	// Readers hebben elk een gebruiker read-<naam> die alle app-topics mag
	// lezen (ntfy_readers, zoals het Meldingscentrum van media).
	Readers []string `json:"readers"`
}

func (s *Service) ntfyParams(ctx context.Context, cluster uuid.UUID) (NtfyInfo, *deploy.Desired, error) {
	var info NtfyInfo
	if s.Specs == nil {
		return info, nil, ErrNotFound
	}
	d, err := s.Specs.Desired(ctx, cluster)
	if err != nil {
		return info, nil, err
	}
	if d.Template.Name != Template {
		return info, nil, ErrNotFound
	}
	p := d.Spec.Params
	str := func(k string) string {
		if v, ok := p[k]; ok && v != nil {
			return fmt.Sprint(v)
		}
		return ""
	}
	_, info.Available = d.Template.Param("ntfy")
	info.On = str("ntfy") == "true"
	info.Internal = "http://" + str("vip")
	info.URL = info.Internal
	if u := str("ntfy_public_url"); u != "" {
		info.URL = u
	}
	info.Topic, info.User = str("ntfy_topic"), str("ntfy_user")
	info.Apps = templates.Names(p["ntfy_apps"])
	if info.Apps == nil {
		info.Apps = []string{}
	}
	info.Readers = templates.Names(p["ntfy_readers"])
	if info.Readers == nil {
		info.Readers = []string{}
	}
	return info, d, nil
}

// NtfyInfo geeft de instellingen van ntfy op het cluster.
func (s *Service) NtfyInfo(ctx context.Context, cluster uuid.UUID) (NtfyInfo, error) {
	info, _, err := s.ntfyParams(ctx, cluster)
	return info, err
}

// UseNtfy laat de meldingen van ClusterForge naar de ntfy van het cluster
// gaan en stuurt een testmelding. Geeft per kanaal de fout van de test
// ("" is gelukt).
func (s *Service) UseNtfy(ctx context.Context, actor events.Actor, userID *uuid.UUID, cluster uuid.UUID, replace bool) (map[string]string, error) {
	info, d, err := s.ntfyParams(ctx, cluster)
	if err != nil {
		return nil, err
	}
	if !info.Available {
		return nil, &FieldError{"de template van dit cluster heeft nog geen ntfy: zet de versie op 1.1.0 of later bij de parameters en kies Toepassen"}
	}
	if !info.On {
		return nil, &FieldError{"ntfy staat uit: zet de parameter ntfy aan en kies Toepassen"}
	}
	if s.Notify == nil {
		return nil, ErrNotFound
	}
	sec, err := s.Specs.OpenSecrets(ctx, cluster, []string{"ntfy_token"})
	if err != nil {
		return nil, err
	}
	name := "ntfy (" + d.Spec.Cluster.Name + ")"
	ids, err := s.Notify.UseNtfy(ctx, actor, userID, name, info.Internal, templates.NtfyToken(sec["ntfy_token"]), info.Topic, replace)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for _, id := range ids {
		res, err := s.Notify.Test(ctx, id)
		if err != nil {
			return nil, err
		}
		for k, v := range res {
			out[k] = strings.TrimSpace(v)
		}
	}
	return out, nil
}

// AppToken is het token van een app (gebruiker app-<naam>) op de ntfy van
// het cluster.
type AppToken struct {
	App string `json:"app"`
	// Read: het leestoken van read-<naam> (alle app-topics lezen).
	Read  bool   `json:"read"`
	User  string `json:"user"`
	Token string `json:"token"`
	Topic string `json:"topic"`
	URL   string `json:"url"`
}

// NtfyAppToken geeft het token van een app; de API vraagt eerst een
// bevestiging en zet het in het logboek.
func (s *Service) NtfyAppToken(ctx context.Context, cluster uuid.UUID, app string, read bool) (AppToken, error) {
	info, _, err := s.ntfyParams(ctx, cluster)
	if err != nil {
		return AppToken{}, err
	}
	if !info.On {
		return AppToken{}, &FieldError{"ntfy staat uit op dit cluster"}
	}
	if read && !slices.Contains(info.Readers, app) {
		return AppToken{}, &FieldError{"geen app " + app + " bij Apps die alle app-topics mogen lezen"}
	}
	if !read && !slices.Contains(info.Apps, app) {
		return AppToken{}, &FieldError{"geen app " + app + " bij Apps met een eigen ntfy-gebruiker"}
	}
	sec, err := s.Specs.OpenSecrets(ctx, cluster, []string{"ntfy_token"})
	if err != nil {
		return AppToken{}, err
	}
	if read {
		return AppToken{App: app, Read: true, User: "read-" + app, Token: templates.NtfyReadToken(sec["ntfy_token"], app), Topic: strings.Join(info.Apps, ","), URL: info.Internal}, nil
	}
	return AppToken{App: app, User: "app-" + app, Token: templates.NtfyAppToken(sec["ntfy_token"], app), Topic: app, URL: info.Internal}, nil
}

// AdminPassword is het wachtwoord van de ntfy-beheerder (ntfy_user); de API
// vraagt eerst een bevestiging en zet het in het logboek.
type AdminPassword struct {
	User     string `json:"user"`
	Password string `json:"password"`
	URL      string `json:"url"`
}

// NtfyAdminPassword geeft het wachtwoord van de ntfy-beheerder.
func (s *Service) NtfyAdminPassword(ctx context.Context, cluster uuid.UUID) (AdminPassword, error) {
	info, _, err := s.ntfyParams(ctx, cluster)
	if err != nil {
		return AdminPassword{}, err
	}
	if !info.On {
		return AdminPassword{}, &FieldError{"ntfy staat uit op dit cluster"}
	}
	sec, err := s.Specs.OpenSecrets(ctx, cluster, []string{"ntfy_password"})
	if err != nil {
		return AdminPassword{}, err
	}
	if sec["ntfy_password"] == "" {
		return AdminPassword{}, &FieldError{"nog geen wachtwoord: kies eerst Toepassen"}
	}
	return AdminPassword{User: info.User, Password: sec["ntfy_password"], URL: info.URL}, nil
}

// AppTemplates zijn de templates van ClusterForge waarvan de nodes
// NTFY_URL, NTFY_TOKEN en NTFY_TOPIC krijgen: de app-naam in ntfy_apps en
// de units die /etc/clusterforge/ntfy.env lezen (via een drop-in).
var AppTemplates = map[string]struct {
	App   string
	Units []string
}{
	"vaultx":         {"vaultx", []string{"cf-vaultx"}},
	"homepage":       {"homepage", []string{"cf-homepage-api", "cf-homepage-worker"}},
	"cssthema":       {"cssthema", []string{"cf-cssthema-api", "cf-cssthema-worker"}},
	"media-platform": {"media", []string{"cf-platform"}},
	"clusterforge":   {"clusterforge", []string{"cf-clusterforge"}},
	"zabbix":         {"zabbix", nil},
}

// EnvFile is waar de nodes van een app NTFY_URL, NTFY_TOKEN en NTFY_TOPIC
// vinden.
const EnvFile = "/etc/clusterforge/ntfy.env"

// EnvResult is wat het verdelen op één node deed.
type EnvResult struct {
	Cluster  string `json:"cluster"`
	App      string `json:"app"`
	Hostname string `json:"hostname"`
	// State is "nieuw" (geschreven), "gelijk" of "fout".
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// EnvScript schrijft ntfy.env en de drop-ins als ze anders zijn; de
// tokens komen nooit in de uitvoer. readToken (NTFY_READ_TOKEN) is leeg
// voor een app die geen lezer is.
func EnvScript(url, token, topic, readToken string, units []string) string {
	var b strings.Builder
	b.WriteString("set -eu\numask 077\nf=" + EnvFile + "\nchanged=0\nmkdir -p /etc/clusterforge\n")
	if readToken == "" {
		fmt.Fprintf(&b, "want=$(printf 'NTFY_URL=%%s\\nNTFY_TOKEN=%%s\\nNTFY_TOPIC=%%s' %s %s %s)\n", shellQuote(url), shellQuote(token), shellQuote(topic))
	} else {
		fmt.Fprintf(&b, "want=$(printf 'NTFY_URL=%%s\\nNTFY_TOKEN=%%s\\nNTFY_TOPIC=%%s\\nNTFY_READ_TOKEN=%%s' %s %s %s %s)\n",
			shellQuote(url), shellQuote(token), shellQuote(topic), shellQuote(readToken))
	}
	b.WriteString("if [ \"$(cat \"$f\" 2>/dev/null)\" != \"$want\" ]; then printf '%s\\n' \"$want\" > \"$f.tmp\" && mv -f \"$f.tmp\" \"$f\"; changed=1; fi\n")
	b.WriteString("reload=0\nunits=''\n")
	for _, u := range units {
		fmt.Fprintf(&b, "if systemctl cat %[1]s.service >/dev/null 2>&1; then d=/etc/systemd/system/%[1]s.service.d; "+
			"w=$(printf '# Beheerd door ClusterForge (plugin ntfy).\\n[Service]\\nEnvironmentFile=-%[2]s'); "+
			"if [ \"$(cat \"$d/cf-ntfy.conf\" 2>/dev/null)\" != \"$w\" ]; then umask 022; mkdir -p \"$d\"; printf '%%s\\n' \"$w\" > \"$d/cf-ntfy.conf\"; reload=1; changed=1; fi; units=\"$units %[1]s\"; fi\n", u, EnvFile)
	}
	b.WriteString("[ $reload = 0 ] || systemctl daemon-reload\n")
	b.WriteString("if [ $changed = 1 ]; then echo \"CFNTENV nieuw$units\"; else echo \"CFNTENV gelijk$units\"; fi\n")
	return b.String()
}

type relay struct {
	cluster uuid.UUID
	name    string
	info    NtfyInfo
	secret  string
}

// relays geeft de Postfix-relays met ntfy aan.
func (s *Service) relays(ctx context.Context) ([]relay, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name FROM clusters WHERE template_name = $1 ORDER BY lower(name)`, Template)
	if err != nil {
		return nil, err
	}
	type c struct {
		id   uuid.UUID
		name string
	}
	var cs []c
	for rows.Next() {
		var x c
		if err := rows.Scan(&x.id, &x.name); err != nil {
			rows.Close()
			return nil, err
		}
		cs = append(cs, x)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	var out []relay
	for _, x := range cs {
		info, _, err := s.ntfyParams(ctx, x.id)
		if err != nil || !info.On {
			continue
		}
		sec, err := s.Specs.OpenSecrets(ctx, x.id, []string{"ntfy_token"})
		if err != nil {
			s.log.Warn("reading the ntfy token", "cluster", x.name, "err", err)
			continue
		}
		out = append(out, relay{cluster: x.id, name: x.name, info: info, secret: sec["ntfy_token"]})
	}
	return out, nil
}

// DistributeEnv zet NTFY_URL, NTFY_TOKEN en NTFY_TOPIC op de nodes van de
// apps van ClusterForge (AppTemplates) die in ntfy_apps van de eerste
// Postfix-relay met ntfy staan. Apps lezen het bij hun volgende start.
func (s *Service) DistributeEnv(ctx context.Context) ([]EnvResult, error) {
	if s.Specs == nil {
		return nil, ErrNotFound
	}
	rs, err := s.relays(ctx)
	if err != nil {
		return nil, err
	}
	if len(rs) == 0 {
		return nil, &FieldError{"geen Postfix-relay met ntfy aan"}
	}
	r := rs[0]
	rows, err := s.pool.Query(ctx, `
SELECT c.name, c.template_name, n.id, n.hostname, coalesce(st.heartbeat_at > now() - interval '2 minutes', false)
FROM clusters c JOIN nodes n ON n.cluster_id = c.id LEFT JOIN node_status st ON st.node_id = n.id
WHERE c.template_name = ANY($1) ORDER BY lower(c.name), lower(n.hostname)`, appTemplateNames())
	if err != nil {
		return nil, err
	}
	type target struct {
		cluster, tpl, host string
		id                 uuid.UUID
		online             bool
	}
	var ts []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.cluster, &t.tpl, &t.id, &t.host, &t.online); err != nil {
			rows.Close()
			return nil, err
		}
		ts = append(ts, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	out := []EnvResult{}
	for _, t := range ts {
		at := AppTemplates[t.tpl]
		if !slices.Contains(r.info.Apps, at.App) {
			continue
		}
		res := EnvResult{Cluster: t.cluster, App: at.App, Hostname: t.host}
		if !t.online || s.Run == nil {
			res.State, res.Error = "fout", "agent niet verbonden"
			out = append(out, res)
			continue
		}
		c := &capture{}
		spec := protocol.RunSpec{ID: "cf-ntfyenv-" + uuid.NewString(), Kind: protocol.RunScript, Title: "ntfy-env",
			Script: EnvScript(r.info.Internal, templates.NtfyAppToken(r.secret, at.App), at.App, readToken(r, at.App), at.Units), TimeoutSeconds: 60}
		st, err := s.Run.DoWith(ctx, c, &memState{}, t.id, spec)
		switch {
		case err != nil:
			res.State, res.Error = "fout", err.Error()
		case st.State != protocol.RunOK:
			res.State, res.Error = "fout", "script: "+string(st.State)
		default:
			res.State = "fout"
			for _, l := range c.lines {
				if i := strings.Index(l, "CFNTENV "); i >= 0 {
					res.State = strings.Fields(l[i+8:])[0]
				}
			}
		}
		out = append(out, res)
	}
	return out, nil
}

// readToken is het leestoken van een app die in ntfy_readers staat, of "".
func readToken(r relay, app string) string {
	if !slices.Contains(r.info.Readers, app) {
		return ""
	}
	return templates.NtfyReadToken(r.secret, app)
}

func appTemplateNames() []string {
	out := make([]string, 0, len(AppTemplates))
	for k := range AppTemplates {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// WatchEnv verdeelt de ntfy-gegevens om het kwartier (plugin ntfy, lus
// ntfyenv).
func (s *Service) WatchEnv(ctx context.Context) {
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		res, err := s.DistributeEnv(ctx)
		var fe *FieldError
		switch {
		case errors.As(err, &fe):
		case err != nil && ctx.Err() == nil:
			s.log.Warn("ntfy-gegevens verdelen", "err", err)
		}
		for _, r := range res {
			if r.State == "nieuw" {
				s.log.Info("ntfy credentials set", "cluster", r.Cluster, "node", r.Hostname, "app", r.App)
			}
		}
		t.Reset(15 * time.Minute)
	}
}

// Central is de ntfy van de eerste Postfix-relay met ntfy aan, voor de
// centrale meldingen (plugin centrale-meldingen, 8/12): waar ClusterForge
// naartoe stuurt, de nodes (om ntfy en Postfix ook zonder VIP te bereiken)
// en de afzender en ontvanger van het mailvangnet.
type Central struct {
	Cluster uuid.UUID
	Name    string
	// Internal is http://VIP; Host is het VIP (zoals in de kanaal-URL).
	Internal, Host string
	// Nodes zijn de adressen van de nodes (zonder VIP).
	Nodes []string
	// Topic is het topic van ClusterForge.
	Topic string
	// Sender en TestTo komen uit de parameters van de relay.
	Sender, TestTo string
}

// CentralNtfy geeft de ntfy voor de centrale meldingen; ok is false zonder
// Postfix-relay met ntfy aan.
func (s *Service) CentralNtfy(ctx context.Context) (Central, bool, error) {
	if s.Specs == nil {
		return Central{}, false, nil
	}
	rs, err := s.relays(ctx)
	if err != nil || len(rs) == 0 {
		return Central{}, false, err
	}
	r := rs[0]
	c := Central{Cluster: r.cluster, Name: r.name, Internal: r.info.Internal, Topic: r.info.Topic}
	c.Host = strings.TrimPrefix(r.info.Internal, "http://")
	if d, err := s.Specs.Desired(ctx, r.cluster); err == nil {
		str := func(k string) string {
			if v, ok := d.Spec.Params[k]; ok && v != nil {
				return fmt.Sprint(v)
			}
			return ""
		}
		c.Sender, c.TestTo = str("sender"), str("test_to")
	}
	rows, err := s.pool.Query(ctx, `SELECT coalesce(host(primary_ip), '') FROM nodes WHERE cluster_id = $1 ORDER BY lower(hostname)`, r.cluster)
	if err != nil {
		return c, true, nil
	}
	defer rows.Close()
	for rows.Next() {
		var ip string
		if rows.Scan(&ip) == nil && ip != "" {
			c.Nodes = append(c.Nodes, ip)
		}
	}
	return c, true, rows.Err()
}

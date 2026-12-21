package monitor

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
)

// Adding a device without an agent in one step: a host with the macros of
// the chosen checks, linked to the shipped templates for ping, a website
// and SNMP. Everything else (thresholds, more templates) is set on the host
// and the templates afterwards, as for any host.

// The shipped templates for devices without an agent.
const (
	TemplatePing    = "ClusterForge ICMP-ping"
	TemplateWebsite = "ClusterForge website"
	TemplateSNMP    = "ClusterForge SNMP-apparaat"
)

// DeviceInput is a device with the checks to run on it.
type DeviceInput struct {
	Name string `json:"name"`
	// Address is an IP address or DNS name; with only a website check it
	// may be left out and comes from the URL.
	Address string     `json:"address"`
	Proxy   string     `json:"proxy"`
	Tags    []Tag      `json:"tags"`
	Ping    bool       `json:"ping"`
	Web     *WebCheck  `json:"web"`
	SNMP    *SNMPCheck `json:"snmp"`
	// Windows: the machine gets the monitoring agent (cf-monagent) and
	// its key.
	Windows bool `json:"windows"`
}

// WebCheck watches a website as a visitor sees it.
type WebCheck struct {
	URL string `json:"url"`
	// StatusOK lists the HTTP codes that are fine, such as "200-399,403";
	// empty keeps the template's 200-399.
	StatusOK string `json:"status_ok"`
}

// SNMPCheck reads a device over SNMP.
type SNMPCheck struct {
	Version   string `json:"version"`
	Port      int    `json:"port"`
	Community string `json:"community"`
	SecName   string `json:"secname"`
	SecLevel  string `json:"seclevel"`
	AuthProto string `json:"authproto"`
	AuthPass  string `json:"authpass"`
	PrivProto string `json:"privproto"`
	PrivPass  string `json:"privpass"`
}

// Device is the host that was added and the templates it got.
type Device struct {
	Host      Host     `json:"host"`
	Templates []string `json:"templates"`
	// AgentKey is the key for the monitoring agent, shown once.
	AgentKey *NewAgentKey `json:"agent_key,omitempty"`
}

var (
	snmpLevels     = []string{"noAuthNoPriv", "authNoPriv", "authPriv"}
	snmpAuthProtos = []string{"MD5", "SHA1", "SHA224", "SHA256", "SHA384", "SHA512"}
	snmpPrivProtos = []string{"DES", "AES128", "AES192", "AES256", "AES192C", "AES256C"}
)

// plan checks the input and gives the host and the templates to link.
func (in DeviceInput) plan() (HostInput, []string, error) {
	h := HostInput{Name: strings.TrimSpace(in.Name), Address: strings.TrimSpace(in.Address), Mode: "cf", Tags: in.Tags, Macros: []Macro{}}
	if in.Proxy != "" {
		p := in.Proxy
		h.Proxy = &p
	}
	var tpls []string
	if in.Ping {
		tpls = append(tpls, TemplatePing)
	}
	if w := in.Web; w != nil {
		u, err := url.Parse(strings.TrimSpace(w.URL))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return h, nil, invalid("geef de volledige URL van de site, zoals https://voorbeeld.be/")
		}
		if h.Address == "" {
			h.Address = u.Hostname()
		}
		if h.Name == "" {
			h.Name = u.Hostname()
		}
		h.Macros = append(h.Macros, Macro{Macro: "{$WEB.URL}", Value: u.String()})
		if ok := strings.ReplaceAll(strings.TrimSpace(w.StatusOK), " ", ""); ok != "" {
			if !ValidRanges(ok) {
				return h, nil, invalid("goede HTTP-codes: getallen en reeksen met komma's, zoals 200-399,403")
			}
			h.Macros = append(h.Macros, Macro{Macro: "{$WEB.STATUS.OK}", Value: ok})
		}
		tpls = append(tpls, TemplateWebsite)
	}
	if sn := in.SNMP; sn != nil {
		macros, err := sn.macros()
		if err != nil {
			return h, nil, err
		}
		h.Macros = append(h.Macros, macros...)
		tpls = append(tpls, TemplateSNMP)
	}
	if in.Windows {
		tpls = append(tpls, TemplateWindows)
	}
	if len(tpls) == 0 {
		return h, nil, invalid("kies minstens één controle: ping, website, SNMP of de Windows-agent")
	}
	if h.Name == "" {
		return h, nil, invalid("geef een naam")
	}
	if in.Windows && h.Address == "" {
		// The agent sends its values itself; the name is the best guess
		// for the address of a Windows machine.
		h.Address = h.Name
	}
	if h.Address != "" && net.ParseIP(h.Address) == nil && strings.ContainsAny(h.Address, " /:") {
		return h, nil, invalid("het adres is een IP-adres of een DNS-naam, zonder schema of pad")
	}
	return h, tpls, nil
}

func (sn SNMPCheck) macros() ([]Macro, error) {
	v := strings.TrimSpace(sn.Version)
	if v == "" {
		v = "2c"
	}
	if !slices.Contains([]string{"1", "2c", "3"}, v) {
		return nil, invalid("SNMP-versie is 1, 2c of 3")
	}
	if sn.Port < 0 || sn.Port > 65535 {
		return nil, invalid("SNMP-poort tussen 1 en 65535")
	}
	out := []Macro{{Macro: "{$CF.SNMP.VERSION}", Value: v}}
	if sn.Port != 0 && sn.Port != 161 {
		out = append(out, Macro{Macro: "{$CF.SNMP.PORT}", Value: strconv.Itoa(sn.Port)})
	}
	if v != "3" {
		if c := strings.TrimSpace(sn.Community); c != "" && c != "public" {
			out = append(out, Macro{Macro: "{$SNMP_COMMUNITY}", Value: c, Secret: true})
		}
		return out, nil
	}
	if strings.TrimSpace(sn.SecName) == "" {
		return nil, invalid("SNMPv3 heeft een gebruikersnaam nodig")
	}
	level := sn.SecLevel
	if level == "" {
		level = "authPriv"
	}
	if !slices.Contains(snmpLevels, level) {
		return nil, invalid("SNMPv3-beveiliging is noAuthNoPriv, authNoPriv of authPriv")
	}
	out = append(out, Macro{Macro: "{$CF.SNMP.SECNAME}", Value: strings.TrimSpace(sn.SecName)}, Macro{Macro: "{$CF.SNMP.SECLEVEL}", Value: level})
	if level != "noAuthNoPriv" {
		if !slices.Contains(snmpAuthProtos, sn.AuthProto) || sn.AuthPass == "" {
			return nil, invalid("kies een authenticatieprotocol en geef de wachtzin")
		}
		out = append(out, Macro{Macro: "{$CF.SNMP.AUTHPROTO}", Value: sn.AuthProto}, Macro{Macro: "{$CF.SNMP.AUTHPASSPHRASE}", Value: sn.AuthPass, Secret: true})
	}
	if level == "authPriv" {
		if !slices.Contains(snmpPrivProtos, sn.PrivProto) || sn.PrivPass == "" {
			return nil, invalid("kies een versleutelingsprotocol en geef de wachtzin")
		}
		out = append(out, Macro{Macro: "{$CF.SNMP.PRIVPROTO}", Value: sn.PrivProto}, Macro{Macro: "{$CF.SNMP.PRIVPASSPHRASE}", Value: sn.PrivPass, Secret: true})
	}
	return out, nil
}

// AddDevice adds a device without an agent and links the templates of its
// checks. When a link fails the host is removed again.
func (s *Service) AddDevice(ctx context.Context, actor events.Actor, in DeviceInput) (Device, error) {
	h, tpls, err := in.plan()
	if err != nil {
		return Device{}, err
	}
	ids := make([]uuid.UUID, len(tpls))
	for i, name := range tpls {
		if ids[i], err = s.shippedTemplateID(ctx, name); err != nil {
			return Device{}, err
		}
	}
	host, err := s.CreateHost(ctx, actor, h)
	if err != nil {
		return Device{}, err
	}
	for _, id := range ids {
		if _, err := s.CreateLink(ctx, actor, id, LinkInput{HostID: &host.ID}); err != nil {
			_ = s.DeleteHost(ctx, actor, host.ID)
			return Device{}, err
		}
	}
	if host, err = s.host(ctx, host.ID); err != nil {
		return Device{}, err
	}
	applied, err := s.appliedTemplates(ctx)
	if err != nil {
		return Device{}, err
	}
	if host.Templates = applied[host.ID]; host.Templates == nil {
		host.Templates = []string{}
	}
	out := Device{Host: host, Templates: tpls}
	if in.Windows {
		k, err := s.CreateAgentKey(ctx, actor, host.ID)
		if err != nil {
			_ = s.DeleteHost(ctx, actor, host.ID)
			return Device{}, err
		}
		out.AgentKey = &k
	}
	return out, nil
}

// shippedTemplateID finds a shipped template by name, writing the shipped
// templates first when it is missing (the engine has not started yet).
func (s *Service) shippedTemplateID(ctx context.Context, name string) (uuid.UUID, error) {
	var id uuid.UUID
	q := func() error {
		return s.pool.QueryRow(ctx, `SELECT id FROM mon_templates WHERE name = $1`, name).Scan(&id)
	}
	err := q()
	if errors.Is(err, pgx.ErrNoRows) {
		if err = s.EnsureShipped(ctx); err == nil {
			err = q()
		}
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return id, invalid("de template %s ontbreekt", name)
	}
	return id, err
}

// Package notify stuurt meldingen naar ntfy, Discord, Slack, Telegram of
// een eigen webhook. CrowdSec (fase 47) en de algemene meldingen van
// ClusterForge gebruiken dezelfde verzender.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

// Kinds zijn de soorten kanalen.
var Kinds = []string{"ntfy", "discord", "slack", "telegram", "webhook"}

// Secret is het geheime deel van een kanaal: het adres (bij Telegram het
// chat-id) en een token.
type Secret struct {
	URL   string `json:"url"`
	Token string `json:"token,omitempty"`
}

// Message is één melding.
type Message struct {
	Title, Body string
	// Level is info, warning of critical.
	Level string
	// Event gaat mee in de JSON van een eigen webhook ("crowdsec",
	// "incident" …).
	Event string
	// Tags zijn de ntfy-tags (emoji-namen); leeg geeft geen.
	Tags []string
	// Link opent ClusterForge op de juiste plek; leeg zonder.
	Link string
	At   time.Time
	// Cluster is het id van het cluster waar de melding over gaat, als er
	// één is (backlog 236: per cluster dempen). Gaat niet mee naar buiten.
	Cluster string
	// Node is het id van de node, als de melding over één node gaat; de
	// centrale meldingen zoeken er het cluster bij. Gaat niet mee naar buiten.
	Node string

	// Velden van de centrale meldingen (plugin centrale-meldingen, 8/12).
	// Zonder de plugin blijven ze leeg en verandert er niets.

	// Key is vast voor hetzelfde probleem (bv. cluster:<id>, zabbix:<eventid>).
	Key string
	// Resolvable: ClusterForge meldt zelf als dit probleem voorbij is.
	Resolvable bool
	// Resolve: dit bericht sluit het probleem met dezelfde Key.
	Resolve bool
	// Priority is de ntfy-prioriteit 1-5 volgens de vaste tabel; 0 volgt
	// Level (info 3, waarschuwing 4, kritiek 5).
	Priority int
	// Topic vervangt het topic van een ntfy-kanaal op server TopicHost
	// (host[:poort]); andere kanalen houden hun eigen topic.
	Topic, TopicHost string
	// Seq is de probleem-ID als ntfy-sequence-ID: een volgend bericht met
	// dezelfde Seq (zoals Opgelost) vervangt de melding op de gsm (ntfy 2.16+).
	Seq string
	// Channels limits the message to these channel ids (alert actions of
	// the monitoring plugin); nil sends to every channel that wants it.
	Channels []string
}

// KindEmail is a channel that mails through the Postfix relay that
// ClusterForge manages (Service.Mailer); its URL holds the addresses. Only
// the notifications of ClusterForge itself know it, not CrowdSec.
const KindEmail = "email"

// maxMailRecipients bounds the addresses of a mail channel.
const maxMailRecipients = 10

// MailAddresses parses the addresses of a mail channel.
func MailAddresses(raw string) ([]string, error) {
	list, err := mail.ParseAddressList(strings.ReplaceAll(raw, ";", ","))
	if err != nil || len(list) == 0 {
		return nil, &FieldError{"geef een of meer mailadressen, gescheiden door komma's"}
	}
	if len(list) > maxMailRecipients {
		return nil, &FieldError{fmt.Sprintf("hoogstens %d mailadressen per kanaal", maxMailRecipients)}
	}
	out := make([]string, 0, len(list))
	for _, a := range list {
		out = append(out, a.Address)
	}
	return out, nil
}

// FieldError is een fout in wat de gebruiker invulde.
type FieldError struct{ Msg string }

func (e *FieldError) Error() string { return e.Msg }

// Check controleert een kanaal.
func Check(kind string, sec Secret) error {
	switch kind {
	case "ntfy", "discord", "slack", "webhook":
		u, err := url.Parse(sec.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return &FieldError{"geef een http(s)-adres voor het kanaal " + kind}
		}
		if kind == "ntfy" && strings.Trim(u.Path, "/") == "" {
			return &FieldError{"geef het adres met het topic, zoals https://ntfy.sh/mijn-topic"}
		}
	case "telegram":
		if sec.URL == "" || sec.Token == "" {
			return &FieldError{"Telegram heeft een chat-id en een bot-token nodig"}
		}
	default:
		return &FieldError{fmt.Sprintf("onbekend kanaal %q (ntfy, discord, slack, telegram of webhook)", kind)}
	}
	return nil
}

// Target is wat de webinterface van een kanaal mag tonen: de host en
// hoogstens het begin van het ntfy-topic (dat is het geheim), of het
// chat-id.
func Target(kind, raw string) string {
	if kind == KindEmail {
		if to, err := MailAddresses(raw); err == nil {
			return strings.Join(to, ", ")
		}
		return "?"
	}
	if kind == "telegram" {
		return "chat " + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "?"
	}
	p := u.Path
	switch kind {
	case "discord", "slack":
		p = ""
	case "ntfy":
		if len(p) > 4 {
			p = p[:4] + "…"
		}
	}
	return u.Host + p
}

// Send stuurt één melding naar één kanaal. Een token komt nooit in de
// foutmelding.
func Send(ctx context.Context, client *http.Client, kind string, sec Secret, m Message) error {
	m = Localize(m)
	body := m.Body
	if len(body) > 1800 {
		body = body[:1800] + "…"
	}
	if m.At.IsZero() {
		m.At = time.Now()
	}
	var u string
	var payload any
	headers := map[string]string{}
	switch kind {
	case "ntfy":
		pu, err := url.Parse(sec.URL)
		if err != nil {
			return err
		}
		topic := strings.Trim(pu.Path, "/")
		if m.Topic != "" && m.TopicHost != "" && strings.EqualFold(pu.Host, m.TopicHost) {
			topic = m.Topic
		}
		pu.Path = "/"
		u = pu.String()
		prio := 3
		switch m.Level {
		case "warning":
			prio = 4
		case "critical":
			prio = 5
		}
		if m.Priority >= 1 && m.Priority <= 5 {
			prio = m.Priority
		}
		p := map[string]any{"topic": topic, "title": m.Title, "message": body, "priority": prio}
		if m.Seq != "" {
			p["sequence_id"] = m.Seq
		}
		if len(m.Tags) > 0 {
			p["tags"] = m.Tags
		}
		if m.Link != "" {
			p["click"] = m.Link
		}
		payload = p
		if sec.Token != "" {
			headers["Authorization"] = "Bearer " + sec.Token
		}
	case "discord":
		u, payload = sec.URL, map[string]any{"content": mark(m) + "**" + m.Title + "**\n" + body + linkLine(m.Link)}
	case "slack":
		u, payload = sec.URL, map[string]any{"text": mark(m) + "*" + m.Title + "*\n" + body + linkLine(m.Link)}
	case "telegram":
		u = "https://api.telegram.org/bot" + sec.Token + "/sendMessage"
		// Jonas 1/12, punt 3: info komt stil binnen (geen geluid op de
		// gsm); waarschuwingen en kritiek met geluid.
		payload = map[string]any{"chat_id": sec.URL, "text": mark(m) + m.Title + "\n" + body + linkLine(m.Link), "disable_notification": m.Level == "info"}
	default:
		p := map[string]any{"source": "clusterforge", "event": m.Event, "title": m.Title, "message": body, "level": m.Level, "at": m.At.UTC()}
		if m.Link != "" {
			p["link"] = m.Link
		}
		u, payload = sec.URL, p
		if sec.Token != "" {
			headers["Authorization"] = "Bearer " + sec.Token
		}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(b))
	if err != nil {
		return errors.New("ongeldig adres")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "ClusterForge")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		msg := err.Error()
		if sec.Token != "" {
			msg = strings.ReplaceAll(msg, sec.Token, "…")
		}
		return errors.New(msg)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return nil
}

// Localize zet titel en tekst van een melding in de standaardtaal van de
// installatie (meertaligheid 14/12); de bron is Nederlands.
func Localize(m Message) Message {
	if l := locale.Server(); l != "nl" {
		m.Title, m.Body = locale.Translate(l, m.Title), locale.Translate(l, m.Body)
	}
	return m
}

// mark zet een rode cirkel voor een kritieke melding in Discord, Slack en
// Telegram, zodat ze tussen de rest opvalt (Jonas 1/12, punt 3).
func mark(m Message) string {
	if m.Level == "critical" {
		return "🔴 "
	}
	return ""
}

func linkLine(link string) string {
	if link == "" {
		return ""
	}
	return "\n" + link
}

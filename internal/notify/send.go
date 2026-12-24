// Package notify stuurt meldingen naar ntfy, Discord, Slack, Telegram,
// Gotify, Mattermost, Microsoft Teams of een eigen webhook. CrowdSec (fase 47) en de algemene meldingen van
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
var Kinds = []string{"ntfy", "discord", "slack", "telegram", "gotify", "mattermost", "teams", "webhook"}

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
	// Ref ties the message to what it is about (the id of a monitoring
	// problem or of a test alarm), so its outcome and deliveries can be
	// looked up. Does not go out.
	Ref string
	// Was is the level of the problem that this message ends or follows up.
	Was string
	// Again: this message repeats an open problem on purpose (an escalation
	// or a reminder), so it goes even when the problem is known.
	Again bool
	// Redelivered: an earlier try to send this message stopped halfway, so
	// the problem may be known already. Not saved.
	Redelivered bool `json:"-"`
	// Actions are the buttons of the message on a channel that can show
	// them (ntfy). They are made for one channel at the moment of sending
	// (Service.Buttons) and never saved: a button carries a key that works
	// for a limited time.
	Actions []Action `json:"-"`
	// More are lines that come below the text: what changed shortly before
	// the problem and where the runbook of its system is (Service.Context).
	// They are in the language of the server already, and no part of the
	// text itself: the central alerts keep and compare only Body.
	More []string
	// Since is when the problem began, where the message knows that this
	// was before the message itself: a service that failed for an hour, a
	// guest that has been off for some minutes, a later step of an alert
	// action. Zero: the problem began with the message. Service.Context
	// reads it; it is not saved.
	Since time.Time `json:"-"`
	// Reminder: the channels of this message received the same alert
	// before (the reminder of an alert action). Again without Reminder is
	// a next step, which can reach someone who did not hear of the problem
	// yet. Service.Context reads it; it is not saved.
	Reminder bool `json:"-"`
	// outbox is its row in notify_outbox; 0 when it has none.
	outbox int64
}

// Action is a button in a notification. Pressing it sends Body to URL with
// a POST, from the device that shows the notification.
type Action struct {
	// Label is the text on the button, in the language of the server
	// already: Localize leaves it alone.
	Label string
	URL   string
	Body  string
	// Clear removes the notification from the device when the request
	// succeeded.
	Clear bool
}

// maxActions is how many buttons ntfy shows in one notification.
const maxActions = 3

// ntfyMaxJSON is how long a message to ntfy may be with its buttons. A ntfy
// server refuses a JSON message of more than twice its message size limit:
// 8192 bytes with the default limit. This stays just under that.
const ntfyMaxJSON = 8000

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
	case "ntfy", "discord", "slack", "webhook", "gotify", "mattermost", "teams":
		u, err := url.Parse(sec.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return &FieldError{"geef een http(s)-adres voor het kanaal " + kind}
		}
		if kind == "ntfy" && strings.Trim(u.Path, "/") == "" {
			return &FieldError{"geef het adres met het topic, zoals https://ntfy.sh/mijn-topic"}
		}
		if kind == "gotify" && sec.Token == "" {
			return &FieldError{"Gotify heeft een app-token nodig"}
		}
	case "telegram":
		if sec.URL == "" || sec.Token == "" {
			return &FieldError{"Telegram heeft een chat-id en een bot-token nodig"}
		}
	default:
		return &FieldError{fmt.Sprintf("onbekend kanaal %q (ntfy, discord, slack, telegram, gotify, mattermost, teams of webhook)", kind)}
	}
	return nil
}

// Target is wat de webinterface van een kanaal mag tonen: de host en
// hoogstens het begin van het ntfy-topic of van het pad van een eigen
// webhook (dat is het geheim), of het chat-id.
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
	switch kind {
	case "discord", "slack", "mattermost", "teams":
		return u.Host
	case "ntfy", "webhook":
		return shortPath(u.Host + u.Path)
	}
	return u.Host + u.Path
}

// ShownTarget is het bewaarde Target van een kanaal. Een oudere versie
// bewaarde bij een eigen webhook het hele pad.
func ShownTarget(kind, target string) string {
	if kind == "webhook" {
		return shortPath(target)
	}
	return target
}

// shortPath houdt van host/pad de host en de eerste tekens van het pad.
func shortPath(address string) string {
	host, path, _ := strings.Cut(address, "/")
	if r := []rune(path); len(r) > 3 && !strings.HasSuffix(path, "…") {
		return host + "/" + string(r[:3]) + "…"
	}
	return address
}

// WithoutAddress is waarom een request mislukte, zonder het adres: bij veel
// kanalen is dat het geheim.
func WithoutAddress(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// Send stuurt één melding naar één kanaal. Een token of het adres van het
// kanaal komt nooit in de foutmelding.
func Send(ctx context.Context, client *http.Client, kind string, sec Secret, m Message) error {
	u, headers, b, err := request(kind, sec, m)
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
		msg := WithoutAddress(err).Error()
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

// request builds the POST for one message to one channel: the address, the
// extra headers and the JSON body.
func request(kind string, sec Secret, m Message) (string, map[string]string, []byte, error) {
	m = localize(m, maxBody)
	body := m.Body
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
			return "", nil, nil, WithoutAddress(err)
		}
		topic := strings.Trim(pu.Path, "/")
		if m.Topic != "" && m.TopicHost != "" && strings.EqualFold(pu.Host, m.TopicHost) {
			topic = m.Topic
		}
		pu.Path = "/"
		u = pu.String()
		p := map[string]any{"topic": topic, "title": m.Title, "message": body, "priority": ntfyPriority(m)}
		if m.Seq != "" {
			p["sequence_id"] = m.Seq
		}
		if len(m.Tags) > 0 {
			p["tags"] = m.Tags
		}
		if m.Link != "" {
			p["click"] = m.Link
		}
		if len(m.Actions) > 0 {
			// The buttons of ntfy: each sends its body to its address.
			var list []map[string]any
			for _, a := range m.Actions[:min(len(m.Actions), maxActions)] {
				list = append(list, map[string]any{"action": "http", "label": a.Label, "url": a.URL, "method": "POST", "body": a.Body, "clear": a.Clear})
			}
			p["actions"] = list
			// The message matters more than its buttons: when the buttons
			// make it longer than a ntfy server takes, it goes without.
			if raw, err := json.Marshal(p); err != nil || len(raw) > ntfyMaxJSON {
				delete(p, "actions")
			}
		}
		payload = p
		if sec.Token != "" {
			headers["Authorization"] = "Bearer " + sec.Token
		}
	case "discord":
		u, payload = sec.URL, map[string]any{"content": mark(m) + "**" + m.Title + "**\n" + body + linkLine(m.Link)}
	case "slack":
		u, payload = sec.URL, map[string]any{"text": mark(m) + "*" + m.Title + "*\n" + body + linkLine(m.Link)}
	case "mattermost":
		// Incoming webhook of Mattermost: Markdown text.
		u, payload = sec.URL, map[string]any{"text": mark(m) + "**" + m.Title + "**\n" + body + linkLine(m.Link)}
	case "gotify":
		// POST /message with the app token; priority 0-10.
		gu, err := url.Parse(sec.URL)
		if err != nil {
			return "", nil, nil, WithoutAddress(err)
		}
		gu.Path = strings.TrimRight(gu.Path, "/") + "/message"
		u = gu.String()
		p := map[string]any{"title": m.Title, "message": body + linkLine(m.Link), "priority": gotifyPriority(m)}
		if m.Link != "" {
			p["extras"] = map[string]any{"client::notification": map[string]any{"click": map[string]any{"url": m.Link}}}
		}
		payload = p
		headers["X-Gotify-Key"] = sec.Token
	case "teams":
		// A Teams workflow ("post to a channel when a webhook request is
		// received") takes an Adaptive Card.
		u, payload = sec.URL, teamsCard(m, body)
	case "telegram":
		u = "https://api.telegram.org/bot" + sec.Token + "/sendMessage"
		// info komt stil binnen (geen geluid op de
		// gsm); waarschuwingen en kritiek met geluid.
		payload = map[string]any{"chat_id": sec.URL, "text": mark(m) + m.Title + "\n" + body + linkLine(m.Link), "disable_notification": m.Level == "info"}
	default:
		p := map[string]any{"source": "clusterforge", "event": m.Event, "title": m.Title, "message": body, "level": m.Level, "at": m.At.UTC()}
		if m.Link != "" {
			p["link"] = m.Link
		}
		// Problem fields, so a receiver can open and close its own ticket.
		if m.Key != "" {
			p["key"] = m.Key
			p["resolved"] = m.Resolve
		}
		if m.Seq != "" {
			p["problem_id"] = m.Seq
		}
		p["priority"] = ntfyPriority(m)
		u, payload = sec.URL, p
		if sec.Token != "" {
			headers["Authorization"] = "Bearer " + sec.Token
		}
	}
	b, err := json.Marshal(payload)
	return u, headers, b, err
}

// ntfyPriority is the priority 1-5 of a message: its own, or from its level.
func ntfyPriority(m Message) int {
	if m.Priority >= 1 && m.Priority <= 5 {
		return m.Priority
	}
	switch m.Level {
	case "warning":
		return 4
	case "critical":
		return 5
	}
	return 3
}

// gotifyPriority maps the priority to Gotify's 0-10 (8 and up rings on
// Android).
func gotifyPriority(m Message) int {
	if m.Resolve {
		return 2
	}
	return []int{0, 1, 3, 5, 8, 10}[ntfyPriority(m)]
}

// teamsCard is an Adaptive Card for a Teams workflow.
func teamsCard(m Message, body string) map[string]any {
	color := "Default"
	switch {
	case m.Resolve:
		color = "Good"
	case m.Level == "critical":
		color = "Attention"
	case m.Level == "warning":
		color = "Warning"
	}
	blocks := []any{
		map[string]any{"type": "TextBlock", "text": m.Title, "weight": "Bolder", "size": "Medium", "color": color, "wrap": true},
		map[string]any{"type": "TextBlock", "text": body, "wrap": true},
	}
	card := map[string]any{"type": "AdaptiveCard", "$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "version": "1.4", "body": blocks}
	if m.Link != "" {
		card["actions"] = []any{map[string]any{"type": "Action.OpenUrl", "title": "ClusterForge", "url": m.Link}}
	}
	return map[string]any{"type": "message", "attachments": []any{map[string]any{
		"contentType": "application/vnd.microsoft.card.adaptive", "content": card}}}
}

// maxBody bounds the text of a message on a channel, in bytes.
const maxBody = 1800

// Localize zet titel en tekst van een melding in de standaardtaal van de
// installatie (meertaligheid 14/12); de bron is Nederlands. The lines of
// More, which are in that language already, come below the text: what
// leaves here is the message as a channel shows it.
func Localize(m Message) Message { return localize(m, 0) }

// localize is Localize with a bound on the text in bytes; 0 is no bound.
// A text that is too long is cut; the lines of More stay whole and the text
// gives way to them, because half an address is of no use.
func localize(m Message, limit int) Message {
	if l := locale.Server(); l != "nl" {
		m.Title, m.Body = locale.Translate(l, m.Title), locale.Translate(l, m.Body)
	}
	more := strings.Join(m.More, "\n")
	m.More = nil
	if limit > 0 {
		room := limit
		if more != "" {
			room = max(limit-len(more)-len("\n\n"), 0)
		}
		if len(m.Body) > room {
			// Never half a character.
			m.Body = strings.ToValidUTF8(m.Body[:room], "") + "…"
		}
	}
	if more != "" {
		if m.Body != "" {
			m.Body += "\n\n"
		}
		m.Body += more
	}
	return m
}

// mark zet een rode cirkel voor een kritieke melding in Discord, Slack en
// Telegram, zodat ze tussen de rest opvalt.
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

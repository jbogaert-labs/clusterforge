package meldcentrum

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/Jonasz1996/clusterforge/internal/locale"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/mailrelay"
	"github.com/Jonasz1996/clusterforge/internal/notify"
)

// Het mailvangnet: een tweede weg naast ntfy, via de Postfix-relay. Eerst
// het VIP, dan elke node (Postfix draait op alle nodes): zo komt de mail ook
// aan als keepalived het VIP kwijt is.

// maxMailsPerHour houdt een storm tegen.
const maxMailsPerHour = 20

// recipients geeft de ontvangers: MailTo, anders de testmail van de relay.
func recipients(st Settings, relay mailrelay.Central) []string {
	if to := splitMail(st.MailTo); len(to) > 0 {
		return to
	}
	if relay.TestTo != "" {
		return []string{relay.TestTo}
	}
	return nil
}

// mail stuurt één melding via mail; note komt bovenaan.
func (s *Service) mail(ctx context.Context, st Settings, relay mailrelay.Central, ok bool, m notify.Message, note string) {
	err := s.mailNow(ctx, st, relay, ok, m, note)
	s.mu.Lock()
	s.mailAt = s.Now()
	s.mailErr = ""
	if err != nil {
		s.mailErr = err.Error()
	}
	s.mu.Unlock()
	if err != nil {
		s.log.Warn("centrale meldingen: mailvangnet", "title", m.Title, "err", err)
	}
}

func (s *Service) mailNow(ctx context.Context, st Settings, relay mailrelay.Central, ok bool, m notify.Message, note string) error {
	if !ok {
		return errors.New("geen Postfix-relay met ntfy: het vangnet heeft geen relay")
	}
	to := recipients(st, relay)
	if len(to) == 0 {
		return errors.New("geen ontvanger: vul een mailadres in bij Centrale meldingen of de testmail van de relay")
	}
	if relay.Sender == "" {
		return errors.New("de relay heeft geen afzender (parameter sender)")
	}
	if !s.allowMail() {
		return errors.New("meer dan 20 mails in een uur: tegengehouden")
	}
	return s.viaRelay(ctx, relay, to, buildMail(relay.Sender, to, m, note, s.Now()))
}

// MailTo mails a message to the given addresses through the relay, for
// the mail channels of the notifications (notify.Service.Mailer). It shares
// the hourly limit with the safety net.
func (s *Service) MailTo(ctx context.Context, to []string, m notify.Message) error {
	relay, ok := s.central(ctx)
	if !ok {
		return errors.New("geen Postfix-relay met ntfy: mailen kan niet")
	}
	if relay.Sender == "" {
		return errors.New("de relay heeft geen afzender (parameter sender)")
	}
	if !s.allowMail() {
		return errors.New("meer dan 20 mails in een uur: tegengehouden")
	}
	return s.viaRelay(ctx, relay, to, buildMail(relay.Sender, to, m, "", s.Now()))
}

// viaRelay hands a mail to the relay: the VIP first, then every node.
func (s *Service) viaRelay(ctx context.Context, relay mailrelay.Central, to []string, msg []byte) error {
	var addrs []string
	if relay.Host != "" {
		addrs = append(addrs, hostOnly(relay.Host))
	}
	addrs = append(addrs, relay.Nodes...)
	var errs []string
	for _, a := range addrs {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := s.Mail(cctx, net.JoinHostPort(a, "25"), relay.Sender, to, msg)
		cancel()
		if err == nil {
			return nil
		}
		errs = append(errs, a+": "+err.Error())
	}
	return errors.New("geen enkele relay nam de mail aan: " + strings.Join(errs, "; "))
}

func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		return host
	}
	return h
}

func (s *Service) allowMail() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.Now()
	keep := s.mailed[:0]
	for _, t := range s.mailed {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	s.mailed = keep
	if len(s.mailed) >= maxMailsPerHour {
		return false
	}
	s.mailed = append(s.mailed, now)
	return true
}

// buildMail maakt een gewone tekstmail; het onderwerp draagt de prioriteit
// en de probleem-ID, zodat Opgelost in dezelfde draad valt.
func buildMail(from string, to []string, m notify.Message, note string, now time.Time) []byte {
	m = notify.Localize(m)
	note = locale.Translate(locale.Server(), note)
	subject := fmt.Sprintf("[ClusterForge P%d] %s", m.Priority, m.Title)
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: ClusterForge <%s>\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", strings.Join(to, ", "))
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", subject))
	fmt.Fprintf(&b, "Date: %s\r\n", now.Format(time.RFC1123Z))
	if m.Seq != "" {
		// Opgelost hoort bij dezelfde draad in de mailbox.
		ref := "<" + m.Seq + "@clusterforge>"
		if m.Resolve {
			fmt.Fprintf(&b, "In-Reply-To: %s\r\nReferences: %s\r\n", ref, ref)
		} else {
			fmt.Fprintf(&b, "Message-ID: <%s.%d@clusterforge>\r\nReferences: %s\r\n", m.Seq, now.Unix(), ref)
		}
	}
	b.WriteString("X-Priority: ")
	if m.Priority >= PrioDown {
		b.WriteString("1\r\n")
	} else {
		b.WriteString("3\r\n")
	}
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n")
	if note != "" {
		b.WriteString(note + "\r\n\r\n")
	}
	body := strings.ReplaceAll(m.Body, "\r\n", "\n")
	for _, l := range strings.Split(body, "\n") {
		if strings.HasPrefix(l, ".") {
			l = "." + l
		}
		b.WriteString(l + "\r\n")
	}
	if m.Link != "" {
		b.WriteString("\r\n" + m.Link + "\r\n")
	}
	if m.Topic != "" {
		b.WriteString("\r\nKanaal: " + m.Topic + "\r\n")
	}
	return b.Bytes()
}

// sendSMTP stuurt zonder login naar de relay (intern netwerk; de relay laat
// alleen mynetworks toe). Geen STARTTLS: de relay heeft intern geen
// geldig certificaat nodig.
func sendSMTP(ctx context.Context, addr, from string, to []string, msg []byte) error {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	host, _, _ := net.SplitHostPort(addr)
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("clusterforge"); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}

// TestMail stuurt een testmail langs het vangnet.
func (s *Service) TestMail(ctx context.Context) error {
	st, err := s.Load(ctx)
	if err != nil {
		return err
	}
	relay, ok := s.central(ctx)
	m := notify.Message{Title: "Testmail van het vangnet", Event: EventMailTest, Priority: PrioWarning,
		Body: "Valt ntfy of de app van de meldingen uit, dan komen zware meldingen van ClusterForge ook zo binnen."}
	err = s.mailNow(ctx, st, relay, ok, m, "")
	s.mu.Lock()
	s.mailAt, s.mailErr = s.Now(), ""
	if err != nil {
		s.mailErr = err.Error()
	}
	s.mu.Unlock()
	if err != nil {
		return &FieldError{err.Error()}
	}
	return nil
}

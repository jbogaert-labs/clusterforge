package monproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// SSH and Telnet items: the proxy logs in on the device and runs the
// commands of the item (params.params), as the SSH and Telnet agent
// items of Zabbix do. Keys: ssh.run[description,<ip>,<port>,<encoding>]
// and telnet.run[description,<ip>,<port>,<encoding>]. Credentials come
// from params.username and params.password (or params.private_key with an
// optional params.passphrase), usually through secret user macros.

const maxRemoteOutput = 64 << 10

// checkHostKey decides whether the SSH host key of hostport is accepted.
// An item can pin its key with params.host_key (the SHA256 fingerprint as
// ssh-keygen -lf shows it, "SHA256:..."); otherwise the server sends the key
// it trusts for the target as params.known_host_key (security review
// CF-14). Without either, this is the first contact: the key is accepted and
// reported, and the server keeps it for every proxy.
func checkHostKey(hostport, pinned, known string, key ssh.PublicKey) error {
	fp := ssh.FingerprintSHA256(key)
	norm := func(s string) string {
		s = strings.TrimSpace(s)
		if s != "" && !strings.HasPrefix(s, "SHA256:") {
			s = "SHA256:" + s
		}
		return s
	}
	if pinned = norm(pinned); pinned != "" {
		if subtle.ConstantTimeCompare([]byte(pinned), []byte(fp)) != 1 {
			return fmt.Errorf("de SSH-sleutel van %s (%s) is niet de vastgelegde sleutel %s", hostport, fp, pinned)
		}
		return nil
	}
	if known = norm(known); known != "" && subtle.ConstantTimeCompare([]byte(known), []byte(fp)) != 1 {
		return fmt.Errorf("de SSH-sleutel van %s is veranderd (vertrouwd %s, nu %s); vertrouw de nieuwe onder Monitoring → Proxy's → SSH-sleutels als dat klopt", hostport, known, fp)
	}
	return nil
}

// hostKeySeen carries the fingerprint an ssh.run check saw back to the
// check result.
type hostKeySeen struct{ fp string }

type hostKeySeenKey struct{}

func noteHostKeySeen(ctx context.Context, fp string) {
	if h, ok := ctx.Value(hostKeySeenKey{}).(*hostKeySeen); ok {
		h.fp = fp
	}
}

func remoteTarget(name string, param func(int) string, address string, defPort string) (string, error) {
	host := orDefault(param(1), address)
	port, err := portParam(param(2), defPort)
	if err != nil {
		return "", err
	}
	if host == "" {
		return "", fmt.Errorf("%s: geen adres", name)
	}
	return net.JoinHostPort(host, port), nil
}

func sshRun(ctx context.Context, param func(int) string, req monitor.CheckRequest, to time.Duration) (string, error) {
	target, err := remoteTarget("ssh.run", param, req.Address, "22")
	if err != nil {
		return "", err
	}
	script := str(req.Params, "params")
	user := str(req.Params, "username")
	if strings.TrimSpace(script) == "" || user == "" {
		return "", errors.New("ssh.run: params (commando's) en username zijn nodig")
	}
	var auth []ssh.AuthMethod
	if pk := str(req.Params, "private_key"); pk != "" {
		var signer ssh.Signer
		if pass := str(req.Params, "passphrase"); pass != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(pk), []byte(pass))
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(pk))
		}
		if err != nil {
			return "", fmt.Errorf("ssh.run: private_key: %w", err)
		}
		auth = append(auth, ssh.PublicKeys(signer))
	}
	if pw := str(req.Params, "password"); pw != "" {
		auth = append(auth, ssh.Password(pw), ssh.KeyboardInteractive(func(_, _ string, qs []string, _ []bool) ([]string, error) {
			out := make([]string, len(qs))
			for i := range qs {
				out[i] = pw
			}
			return out, nil
		}))
	}
	if len(auth) == 0 {
		return "", errors.New("ssh.run: geef password of private_key")
	}
	d := net.Dialer{Timeout: to}
	conn, err := d.DialContext(ctx, "tcp", target)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(to))
	cfg := &ssh.ClientConfig{User: user, Auth: auth, Timeout: to,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			noteHostKeySeen(ctx, ssh.FingerprintSHA256(key))
			return checkHostKey(target, str(req.Params, "host_key"), str(req.Params, monitor.KnownHostKeyParam), key)
		}}
	c, chans, reqs, err := ssh.NewClientConn(conn, target, cfg)
	if err != nil {
		return "", err
	}
	client := ssh.NewClient(c, chans, reqs)
	defer client.Close()
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer sess.Close()
	var out limitedBuffer
	sess.Stdout, sess.Stderr = &out, &out
	done := make(chan error, 1)
	go func() { done <- sess.Run(script) }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case err := <-done:
		var exit *ssh.ExitError
		if err != nil && !errors.As(err, &exit) {
			return "", err
		}
	}
	return strings.TrimRight(out.String(), "\r\n"), nil
}

// limitedBuffer keeps the first maxRemoteOutput bytes. It is safe for
// concurrent writes, as the SSH session copies stdout and stderr into it
// from two goroutines. The buffer is not embedded, so io.Copy cannot use
// its ReadFrom and bypass the limit.
type limitedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := maxRemoteOutput - b.buf.Len(); room > 0 {
		if len(p) > room {
			b.buf.Write(p[:room])
		} else {
			b.buf.Write(p)
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// telnetRun logs in with the login and password prompts and runs the
// commands line by line, reading until the prompt comes back, like the
// Telnet items of Zabbix (prompt ends in $, #, > or %).
func telnetRun(ctx context.Context, param func(int) string, req monitor.CheckRequest, to time.Duration) (string, error) {
	target, err := remoteTarget("telnet.run", param, req.Address, "23")
	if err != nil {
		return "", err
	}
	script := str(req.Params, "params")
	user, pw := str(req.Params, "username"), str(req.Params, "password")
	if strings.TrimSpace(script) == "" || user == "" {
		return "", errors.New("telnet.run: params (commando's) en username zijn nodig")
	}
	d := net.Dialer{Timeout: to}
	conn, err := d.DialContext(ctx, "tcp", target)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(to))
	t := &telnet{conn: conn, r: bufio.NewReader(conn)}
	if _, err := t.readUntil(func(s string) bool { return hasPromptWord(s, "login:", "username:", "user name:") }); err != nil {
		return "", fmt.Errorf("telnet.run: geen loginprompt: %w", err)
	}
	if err := t.line(user); err != nil {
		return "", err
	}
	if _, err := t.readUntil(func(s string) bool { return hasPromptWord(s, "password:") }); err != nil {
		return "", fmt.Errorf("telnet.run: geen wachtwoordprompt: %w", err)
	}
	if err := t.line(pw); err != nil {
		return "", err
	}
	if _, err := t.readUntil(shellPrompt); err != nil {
		return "", fmt.Errorf("telnet.run: aanmelden mislukt: %w", err)
	}
	var out []string
	for _, cmd := range strings.Split(strings.ReplaceAll(script, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(cmd) == "" {
			continue
		}
		if err := t.line(cmd); err != nil {
			return "", err
		}
		got, err := t.readUntil(shellPrompt)
		if err != nil {
			return "", err
		}
		out = append(out, cleanTelnetOutput(got, cmd))
	}
	_ = t.line("exit")
	return strings.TrimRight(strings.Join(out, "\n"), "\r\n"), nil
}

type telnet struct {
	conn net.Conn
	r    *bufio.Reader
}

const (
	tnIAC  = 255
	tnDONT = 254
	tnDO   = 253
	tnWONT = 252
	tnWILL = 251
	tnSB   = 250
	tnSE   = 240
)

// readUntil reads text, answering option negotiation with a refusal,
// until done says the text so far ends a prompt.
func (t *telnet) readUntil(done func(string) bool) (string, error) {
	var b strings.Builder
	for b.Len() < maxRemoteOutput {
		c, err := t.r.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) && b.Len() > 0 {
				return b.String(), nil
			}
			return b.String(), err
		}
		if c == tnIAC {
			cmd, err := t.r.ReadByte()
			if err != nil {
				return b.String(), err
			}
			switch cmd {
			case tnDO, tnDONT, tnWILL, tnWONT:
				opt, err := t.r.ReadByte()
				if err != nil {
					return b.String(), err
				}
				reply := byte(tnWONT)
				if cmd == tnWILL || cmd == tnWONT {
					reply = tnDONT
				}
				if _, err := t.conn.Write([]byte{tnIAC, reply, opt}); err != nil {
					return b.String(), err
				}
			case tnSB:
				for {
					x, err := t.r.ReadByte()
					if err != nil {
						return b.String(), err
					}
					if x == tnSE {
						break
					}
				}
			case tnIAC:
				b.WriteByte(tnIAC)
			}
			continue
		}
		b.WriteByte(c)
		if t.r.Buffered() == 0 && done(b.String()) {
			return b.String(), nil
		}
	}
	return b.String(), nil
}

func (t *telnet) line(s string) error {
	_, err := t.conn.Write([]byte(s + "\r\n"))
	return err
}

func hasPromptWord(s string, words ...string) bool {
	l := strings.ToLower(strings.TrimRight(s, " \t"))
	for _, w := range words {
		if strings.HasSuffix(l, w) {
			return true
		}
	}
	return false
}

func shellPrompt(s string) bool {
	t := strings.TrimRight(s, " \t")
	if t == "" {
		return false
	}
	switch t[len(t)-1] {
	case '$', '#', '>', '%':
		return true
	}
	return false
}

// cleanTelnetOutput drops the echoed command and the prompt line.
func cleanTelnetOutput(s, cmd string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r", ""), "\n")
	if len(lines) > 0 && strings.Contains(lines[0], strings.TrimSpace(cmd)) {
		lines = lines[1:]
	}
	if len(lines) > 0 && shellPrompt(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

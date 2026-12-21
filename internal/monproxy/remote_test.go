package monproxy

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// sshServer answers exec requests with "ran: <command>" for user cf with
// password secret.
func sshServer(t *testing.T) string {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
		if c.User() == "cf" && string(pw) == "secret" {
			return nil, nil
		}
		return nil, errBadLogin
	}}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					c.Close()
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, in, _ := nc.Accept()
					go func() {
						for r := range in {
							if r.Type == "exec" {
								cmd := string(r.Payload[4:])
								_ = r.Reply(true, nil)
								_, _ = ch.Write([]byte("ran: " + cmd + "\n"))
								_, _ = ch.SendRequest("exit-status", false, []byte{0, 0, 0, 0})
								ch.Close()
								return
							}
							_ = r.Reply(false, nil)
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String()
}

var errBadLogin = &net.AddrError{Err: "bad login"}

func TestSSHRun(t *testing.T) {
	addr := sshServer(t)
	host, port, _ := net.SplitHostPort(addr)
	req := monitor.CheckRequest{Key: "ssh.run[uptime,," + port + "]", Address: host, Timeout: 5,
		Params: map[string]any{"params": "uptime", "username": "cf", "password": "secret"}}
	v, err := runCheck(context.Background(), req)
	if err != nil || v != "ran: uptime" {
		t.Fatalf("ssh: %q %v", v, err)
	}
	req.Params["password"] = "wrong"
	if _, err := runCheck(context.Background(), req); err == nil {
		t.Fatal("wrong password accepted")
	}
	delete(req.Params, "password")
	if _, err := runCheck(context.Background(), req); err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatalf("no credentials: %v", err)
	}
}

// telnetServer is a minimal Telnet device with a login and a prompt.
func telnetServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(5 * time.Second))
				r := bufio.NewReader(c)
				// Ask to echo, as real devices do; the client must refuse.
				_, _ = c.Write([]byte{tnIAC, tnWILL, 1, tnIAC, tnDO, 24})
				_, _ = c.Write([]byte("\r\nswitch login: "))
				user, _ := r.ReadString('\n')
				_, _ = c.Write([]byte("Password: "))
				pw, _ := r.ReadString('\n')
				if strings.TrimSpace(strings.TrimLeft(user, "\xff\xfb\xfc\xfd\xfe\x01\x18")) != "admin" || strings.TrimSpace(pw) != "pw" {
					_, _ = c.Write([]byte("Login incorrect\r\n"))
					return
				}
				_, _ = c.Write([]byte("\r\nswitch# "))
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					cmd := strings.TrimSpace(line)
					if cmd == "exit" {
						return
					}
					_, _ = c.Write([]byte(cmd + "\r\nout of " + cmd + "\r\nswitch# "))
				}
			}()
		}
	}()
	return ln.Addr().String()
}

func TestTelnetRun(t *testing.T) {
	addr := telnetServer(t)
	host, port, _ := net.SplitHostPort(addr)
	req := monitor.CheckRequest{Key: "telnet.run[ver,," + port + "]", Address: host, Timeout: 5,
		Params: map[string]any{"params": "show version\nshow clock", "username": "admin", "password": "pw"}}
	v, err := runCheck(context.Background(), req)
	if err != nil || v != "out of show version\nout of show clock" {
		t.Fatalf("telnet: %q %v", v, err)
	}
}

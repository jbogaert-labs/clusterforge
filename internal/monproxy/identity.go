package monproxy

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nkeys"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// The proxy keeps its own key and the NATS certificate of the server in its
// state directory (CF_MON_STATE_DIR), so after the first start it needs
// neither the database nor the shared token (security review CF-06). The
// server on the same node writes the certificate and a one-time enrollment
// code there (monitor.RunBootstrap); the proxy notes its name in enrolled
// once its key is active, so the server stops writing codes.
const (
	keyFile      = "proxy.nk"
	certFile     = monitor.NATSCertFile
	codeFile     = monitor.EnrollCodeFile
	enrolledFile = monitor.EnrolledFile
)

// readEnrollCode gives the enrollment code the server left, or "".
func readEnrollCode(dir string) string {
	if dir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, codeFile))
	if err != nil {
		return ""
	}
	return string(trimSpace(b))
}

// markEnrolled notes that the key of this proxy is active and drops a code
// that is no longer needed.
func markEnrolled(dir, name string) {
	if dir == "" {
		return
	}
	path := filepath.Join(dir, enrolledFile)
	if b, err := os.ReadFile(path); err != nil || string(trimSpace(b)) != name {
		_ = writePrivate(path, []byte(name+"\n"))
	}
	_ = os.Remove(filepath.Join(dir, codeFile))
}

// loadIdentity reads the key of the proxy, or makes one the first time.
func loadIdentity(dir string) (nkeys.KeyPair, error) {
	if dir == "" {
		return nil, errors.New("geen statusmap (CF_MON_STATE_DIR)")
	}
	path := filepath.Join(dir, keyFile)
	seed, err := os.ReadFile(path)
	if err == nil {
		return nkeys.FromSeed(trimSpace(seed))
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	kp, err := nkeys.CreateUser()
	if err != nil {
		return nil, err
	}
	seed, err = kp.Seed()
	if err != nil {
		return nil, err
	}
	if err := writePrivate(path, seed); err != nil {
		return nil, fmt.Errorf("sleutel bewaren in %s: %w", dir, err)
	}
	return kp, nil
}

// readCert reads the NATS certificate from CF_MON_NATS_CERT_FILE or the
// state directory; nil when neither has it.
func readCert(dir, file string) []byte {
	for _, p := range []string{file, filepath.Join(dir, certFile)} {
		if p == "" || p == certFile {
			continue
		}
		if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
			return b
		}
	}
	return nil
}

// saveCert keeps the NATS certificate in the state directory.
func saveCert(dir string, pem []byte) error {
	if dir == "" {
		return nil
	}
	return writePrivate(filepath.Join(dir, certFile), pem)
}

// writePrivate writes a file only the proxy can read, atomically.
func writePrivate(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func trimSpace(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r' || b[len(b)-1] == ' ') {
		b = b[:len(b)-1]
	}
	return b
}

// keyOption signs in with the key of the proxy.
func keyOption(kp nkeys.KeyPair) (nats.Option, string, error) {
	pub, err := kp.PublicKey()
	if err != nil {
		return nil, "", err
	}
	return nats.Nkey(pub, kp.Sign), pub, nil
}

// enroll registers the key: on monitor.SubjectEnroll over a connection with
// the shared token (active at once while the shared token is allowed), or on
// monitor.SubjectEnrollCode with a one-time code over an enroll-only
// connection of the key itself.
func enroll(ctx context.Context, nc *nats.Conn, name string, kp nkeys.KeyPair, subject, code string) (monitor.EnrollReply, error) {
	pub, err := kp.PublicKey()
	if err != nil {
		return monitor.EnrollReply{}, err
	}
	sig, err := kp.Sign(monitor.EnrollMessage(name, pub))
	if err != nil {
		return monitor.EnrollReply{}, err
	}
	data, _ := json.Marshal(monitor.EnrollRequest{Name: name, NKey: pub, Sig: encodeSig(sig), Code: code})
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	msg, err := nc.RequestWithContext(c, subject, data)
	if err != nil {
		return monitor.EnrollReply{}, err
	}
	var res monitor.EnrollReply
	if err := json.Unmarshal(msg.Data, &res); err != nil {
		return monitor.EnrollReply{}, err
	}
	return res, nil
}

// signIn decides how the proxy signs in to NATS, and waits until it can:
//
//   - with its own key when the server knows it (keyMode);
//   - with an unknown key and an enrollment code from the server on the
//     same node: it registers the key with the code and then uses it;
//   - with an unknown key and the shared token (database): it registers the
//     key first and then uses it, or stays on the token while the server
//     keeps the key pending;
//   - with an unknown key and no token: it waits for an administrator to
//     approve the key under Monitoring → Proxies;
//   - without a state directory, with the token only, as before.
//
// It returns nil options when ctx ends.
func (p *Proxy) signIn(ctx context.Context) (nats.Option, bool, *tls.Config, error) {
	opt := p.opt
	kp, err := loadIdentity(opt.StateDir)
	if err != nil {
		p.log.Warn("monproxy: geen eigen sleutel; alleen het gedeelde token", "err", err)
		kp = nil
	}
	wait := func(d time.Duration) bool {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(d):
			return true
		}
	}
	for {
		cert := readCert(opt.StateDir, opt.NATSCertFile)
		token := ""
		if opt.DatabaseURL != "" {
			tok, dbCert, err := readSecrets(ctx, opt.DatabaseURL)
			switch {
			case err == nil:
				token = tok
				if cert == nil {
					cert = dbCert
				}
				if err := saveCert(opt.StateDir, dbCert); err != nil {
					p.log.Warn("monproxy: NATS-certificaat bewaren mislukt", "err", err)
				}
			case cert == nil:
				p.log.Warn("monproxy: database nog niet bereikbaar", "err", err)
			}
		}
		if cert == nil {
			if opt.DatabaseURL == "" {
				p.log.Warn("monproxy: nog geen NATS-certificaat; de server op deze node legt het in de statusmap (CF_MON_BOOTSTRAP_DIR), of zet CF_MON_NATS_CERT_FILE", "dir", opt.StateDir)
			}
			if !wait(10 * time.Second) {
				return nil, false, nil, nil
			}
			continue
		}
		tlsConf, err := pinned(cert)
		if err != nil {
			return nil, false, nil, err
		}
		if kp == nil {
			if token == "" {
				return nil, false, nil, errors.New("geen eigen sleutel en geen gedeeld token")
			}
			return nats.Token(token), false, tlsConf, nil
		}
		keyOpt, pub, err := keyOption(kp)
		if err != nil {
			return nil, false, nil, err
		}
		err = p.probe(keyOpt, tlsConf)
		if err == nil {
			markEnrolled(opt.StateDir, opt.Name)
			return keyOpt, true, tlsConf, nil
		}
		if !errors.Is(err, nats.ErrAuthorization) {
			p.log.Warn("monproxy: NATS nog niet bereikbaar", "err", err)
			if !wait(10 * time.Second) {
				return nil, false, nil, nil
			}
			continue
		}
		if code := readEnrollCode(opt.StateDir); code != "" {
			res, err := p.enrollWithCode(ctx, code, tlsConf, kp)
			if err == nil && res.Status == "active" {
				p.log.Info("monproxy: eigen sleutel geregistreerd met de inschrijfcode", "nkey", pub)
				if err := p.probe(keyOpt, tlsConf); err == nil {
					markEnrolled(opt.StateDir, opt.Name)
					return keyOpt, true, tlsConf, nil
				}
			}
			if err == nil && res.Error != "" {
				err = errors.New(res.Error)
				// A used or expired code: drop it, the server writes a new one.
				if strings.Contains(res.Error, "inschrijfcode") {
					_ = os.Remove(filepath.Join(opt.StateDir, codeFile))
				}
			}
			p.log.Warn("monproxy: inschrijven met de code lukte niet", "nkey", pub, "err", err)
		}
		if token == "" {
			p.log.Warn("monproxy: de server kent deze sleutel nog niet; keur hem goed onder Monitoring → Proxy's", "nkey", pub)
			if !wait(30 * time.Second) {
				return nil, false, nil, nil
			}
			continue
		}
		res, err := p.enrollWithToken(ctx, token, tlsConf, kp)
		if err == nil && res.Status == "active" {
			p.log.Info("monproxy: eigen sleutel geregistreerd", "nkey", pub)
			if err := p.probe(keyOpt, tlsConf); err == nil {
				markEnrolled(opt.StateDir, opt.Name)
				return keyOpt, true, tlsConf, nil
			}
		}
		if err == nil && res.Error != "" {
			err = errors.New(res.Error)
		}
		p.log.Warn("monproxy: eigen sleutel nog niet actief; verder met het gedeelde token", "nkey", pub, "err", err)
		return nats.Token(token), false, tlsConf, nil
	}
}

// probe connects once, to see whether the server lets the proxy in.
func (p *Proxy) probe(auth nats.Option, conf *tls.Config) error {
	nc, err := nats.Connect(p.opt.NATSURL, auth, nats.Secure(conf), nats.Name("cf-monproxy "+p.opt.Name),
		nats.CustomInboxPrefix(monitor.ProxyInbox(p.opt.Name)), nats.Timeout(5*time.Second))
	if err != nil {
		return err
	}
	nc.Close()
	return nil
}

func (p *Proxy) enrollWithToken(ctx context.Context, token string, conf *tls.Config, kp nkeys.KeyPair) (monitor.EnrollReply, error) {
	nc, err := nats.Connect(p.opt.NATSURL, nats.Token(token), nats.Secure(conf), nats.Name("cf-monproxy "+p.opt.Name),
		nats.CustomInboxPrefix(monitor.ProxyInbox(p.opt.Name)), nats.Timeout(5*time.Second))
	if err != nil {
		return monitor.EnrollReply{}, err
	}
	defer nc.Close()
	return enroll(ctx, nc, p.opt.Name, kp, monitor.SubjectEnroll, "")
}

// enrollWithCode registers the key with a one-time code, over a connection
// of the key itself that may only hand in the code.
func (p *Proxy) enrollWithCode(ctx context.Context, code string, conf *tls.Config, kp nkeys.KeyPair) (monitor.EnrollReply, error) {
	keyOpt, _, err := keyOption(kp)
	if err != nil {
		return monitor.EnrollReply{}, err
	}
	nc, err := nats.Connect(p.opt.NATSURL, keyOpt, nats.Secure(conf), nats.Name("cf-monproxy-enroll "+p.opt.Name),
		nats.CustomInboxPrefix(monitor.ProxyInbox(p.opt.Name)), nats.Timeout(5*time.Second))
	if err != nil {
		return monitor.EnrollReply{}, err
	}
	defer nc.Close()
	return enroll(ctx, nc, p.opt.Name, kp, monitor.SubjectEnrollCode, code)
}

func encodeSig(sig []byte) string { return base64.RawURLEncoding.EncodeToString(sig) }

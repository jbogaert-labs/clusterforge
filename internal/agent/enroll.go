package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/nats-io/nkeys"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

type EnrollOptions struct {
	ServerURL string
	Token     string
	// CAFile is een extra CA voor de HTTPS-verbinding met de server, voor een
	// reverse proxy met een eigen CA.
	CAFile  string
	Version string
	// Root is de bestandssysteemwortel voor machine-id; leeg is "/".
	Root string
	// AllowHTTP staat aanmelden over http toe. Wie het verkeer kan
	// onderscheppen, kan zich dan als ClusterForge voordoen en commando's
	// als root naar de node sturen; daarom alleen op uitdrukkelijke vraag.
	AllowHTTP bool
	// Pin is the public key pin of the server's own HTTPS listener
	// (sha256//...): the agent then trusts exactly that key, without a
	// certificate authority (security review CF-03).
	Pin string
	// Claim meldt aan zonder token, voor een CT uit een CT-template: dat
	// lukt alleen als een uitrol op deze hostname wacht (ErrNotClaimed
	// anders). Token blijft dan leeg.
	Claim bool
	// HTTPClient vervangt de standaardclient, en Hostname die van deze
	// machine; voor tests.
	HTTPClient *http.Client
	Hostname   string
}

// ErrNotClaimed: bij aanmelden zonder token wacht er (nog) geen uitrol op
// deze node.
var ErrNotClaimed = errors.New("er wacht nog geen uitrol op deze node")

// Enroll maakt een nieuw sleutelpaar, meldt de agent aan en geeft de
// configuratie terug. De private sleutel verlaat de machine niet.
func Enroll(ctx context.Context, o EnrollOptions) (*Config, error) {
	server := strings.TrimRight(o.ServerURL, "/")
	switch {
	case strings.HasPrefix(server, "https://"):
	case strings.HasPrefix(server, "http://"):
		if !o.AllowHTTP {
			return nil, errors.New("aanmelden over http is onveilig: gebruik https://, of sta http uitdrukkelijk toe met -allow-http")
		}
	default:
		return nil, errors.New("server moet beginnen met https://")
	}
	kp, err := nkeys.CreateUser()
	if err != nil {
		return nil, err
	}
	seed, err := kp.Seed()
	if err != nil {
		return nil, err
	}
	pub, err := kp.PublicKey()
	if err != nil {
		return nil, err
	}
	hostname := o.Hostname
	if hostname == "" {
		if hostname, err = os.Hostname(); err != nil {
			return nil, err
		}
	}
	c := &Collector{Root: o.Root}
	body, err := json.Marshal(protocol.EnrollRequest{
		Token: tokenFor(o), NkeyPublic: pub, Hostname: hostname, MachineID: c.machineID(),
		AgentVersion: o.Version, ProtocolVersion: protocol.Version,
	})
	if err != nil {
		return nil, err
	}

	client := &http.Client{Timeout: 30 * time.Second}
	if o.HTTPClient != nil {
		client = o.HTTPClient
	}
	if o.Pin != "" {
		if !strings.HasPrefix(server, "https://") {
			return nil, errors.New("een vastgepinde sleutel (-fingerprint) hoort bij een https-adres")
		}
		client = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: protocol.PinnedKeyTLSConfig(o.Pin), Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}}
	}
	if o.CAFile != "" && o.Pin == "" {
		pem, err := os.ReadFile(o.CAFile)
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%s bevat geen certificaat", o.CAFile)
		}
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, DisableKeepAlives: true}
	}
	path := "/api/v1/agents/enroll"
	if o.Claim {
		path = "/api/v1/agents/claim"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		if o.Claim && resp.StatusCode == http.StatusNotFound && e.Code == "no_claim" {
			return nil, ErrNotClaimed
		}
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(data))
		}
		return nil, fmt.Errorf("aanmelden geweigerd (%d): %s", resp.StatusCode, e.Message)
	}
	var er protocol.EnrollResponse
	if err := json.Unmarshal(data, &er); err != nil {
		return nil, fmt.Errorf("onverwacht antwoord van de server: %w", err)
	}
	return &Config{
		ServerURL: server, AgentID: er.AgentID, NodeID: er.NodeID, NatsURL: er.NatsURL,
		NatsCertSHA256: er.NatsCertSHA256, NkeySeed: string(seed), ServerPin: pinForm(o.Pin),
	}, nil
}

func tokenFor(o EnrollOptions) string {
	if o.Claim {
		return ""
	}
	return strings.TrimSpace(o.Token)
}

// pinForm stores a pin in the sha256// form, or nothing.
func pinForm(pin string) string {
	if pin = protocol.NormalizePin(pin); pin == "" {
		return ""
	}
	return "sha256//" + pin
}

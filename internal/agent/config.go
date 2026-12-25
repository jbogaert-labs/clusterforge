// Package agent is cf-agent: aanmelden bij de server, en daarna heartbeats en
// facts sturen over NATS.
package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const (
	DefaultConfigPath = "/etc/clusterforge/agent.json"
	// DefaultEnrollPath is een eenmalig aanmeldbestand, bijvoorbeeld door
	// Proxmox in een nieuwe VM gezet: {"server": "...", "token": "..."}.
	DefaultEnrollPath = "/etc/clusterforge/enroll.json"
	// DefaultClaimPath staat in een CT-template: {"server": "..."}. Een CT
	// die daaruit gekloond is, vraagt de server dan zelf om aanmelding
	// (zonder token) tot een uitrol op zijn hostname wacht.
	DefaultClaimPath = "/etc/clusterforge/claim.json"
)

// Config is wat de agent na het aanmelden bewaart. Het bestand bevat de
// private sleutel en staat dus op 0600.
type Config struct {
	ServerURL      string `json:"server_url"`
	AgentID        string `json:"agent_id"`
	NodeID         string `json:"node_id"`
	NatsURL        string `json:"nats_url"`
	NatsCertSHA256 string `json:"nats_cert_sha256"`
	NkeySeed       string `json:"nkey_seed"`
	// ServerPin is the public key pin of ServerURL when that is the
	// server's own HTTPS listener (sha256// form, as curl takes it); the
	// agent then trusts only that key for downloads and tests.
	ServerPin string `json:"server_pin,omitempty"`
}

// ServerClient is the HTTP client for ServerURL: pinned to ServerPin when
// there is one, the default client otherwise. A pinned client is made anew
// for every call, so its connection closes after the answer.
func (c *Config) ServerClient(timeout time.Duration) *http.Client {
	if c == nil || c.ServerPin == "" {
		return &http.Client{Timeout: timeout}
	}
	return &http.Client{Timeout: timeout, Transport: &http.Transport{TLSClientConfig: protocol.PinnedKeyTLSConfig(c.ServerPin), Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true}}
}

func LoadConfig(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.NodeID == "" || c.NatsURL == "" || c.NkeySeed == "" || c.NatsCertSHA256 == "" {
		return nil, fmt.Errorf("%s is onvolledig; meld de agent opnieuw aan", path)
	}
	return &c, nil
}

// Save schrijft de configuratie atomair met rechten 0600.
func (c *Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(b, '\n'), 0o600)
}

// writeFileAtomic schrijft via een tijdelijk bestand, zodat een halve
// schrijfactie nooit het oude bestand vervangt.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// EnrollFile is de inhoud van DefaultEnrollPath.
type EnrollFile struct {
	Server string `json:"server"`
	Token  string `json:"token"`
	// AllowHTTP: ClusterForge zelf schreef het bestand met een http-adres
	// dat de beheerder zo instelde.
	AllowHTTP bool `json:"allow_http,omitempty"`
	// Pin is the public key pin of an https server on ClusterForge's own
	// listener (security review CF-03).
	Pin string `json:"pin,omitempty"`
}

// ClaimFile is de inhoud van DefaultClaimPath.
type ClaimFile struct {
	Server    string `json:"server"`
	AllowHTTP bool   `json:"allow_http,omitempty"`
	Pin       string `json:"pin,omitempty"`
}

func LoadClaimFile(path string) (*ClaimFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c ClaimFile
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.Server == "" {
		return nil, errors.New(path + " mist server")
	}
	return &c, nil
}

func LoadEnrollFile(path string) (*EnrollFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var e EnrollFile
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if e.Server == "" || e.Token == "" {
		return nil, errors.New(path + " mist server of token")
	}
	return &e, nil
}

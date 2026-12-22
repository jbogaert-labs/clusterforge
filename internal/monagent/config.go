// Package monagent is the lightweight monitoring agent (cf-monagent) for
// machines that do not run the ClusterForge agent, Windows above all. It
// signs in to the ClusterForge API with the key of its host, fetches the
// keys it has to read, reads them on their interval and sends the values
// back over HTTPS. It accepts no connections and changes nothing on the
// machine; scripts only run when an administrator approved them in
// ClusterForge, and only with exactly the approved content.
package monagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Config is what the agent needs to sign in.
type Config struct {
	// Server is the address of ClusterForge, such as https://cf.example.
	Server string `json:"server"`
	// Key is the key of this host (cfm_...).
	Key string `json:"key"`
	// Pin is the SHA-256 of the public key of the server certificate, for a
	// server with a self-signed certificate; empty uses the trusted CAs.
	Pin string `json:"pin,omitempty"`
}

// Accounts of the Windows service.
const (
	// AccountService is the service's own account (NT SERVICE\cf-monagent),
	// without administrator rights.
	AccountService = "service"
	// AccountSystem is LocalSystem, only needed for scripts that were
	// approved with the rights of SYSTEM.
	AccountSystem = "system"
)

// Validate checks the configuration.
func (c *Config) Validate() error {
	c.Server = strings.TrimRight(strings.TrimSpace(c.Server), "/")
	c.Key = strings.TrimSpace(c.Key)
	u, err := url.Parse(c.Server)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("server: give the address of ClusterForge, such as https://cf.example")
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return errors.New("server: use https; the key would travel in clear text")
	}
	if !strings.HasPrefix(c.Key, protocol.MonAgentKeyPrefix) || len(c.Key) < 20 {
		return fmt.Errorf("key: the key of the host starts with %s (Monitoring → Hosts → Windows agent)", protocol.MonAgentKeyPrefix)
	}
	return nil
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// DefaultDir is where the configuration and the log are kept.
func DefaultDir() string {
	if d := os.Getenv("CF_MONAGENT_DIR"); d != "" {
		return d
	}
	return defaultDir()
}

// ConfigPath is the configuration file in dir.
func ConfigPath(dir string) string { return filepath.Join(dir, "monagent.json") }

// LoadConfig reads the configuration from dir.
func LoadConfig(dir string) (Config, error) {
	var c Config
	raw, err := os.ReadFile(ConfigPath(dir))
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("%s: %w", ConfigPath(dir), err)
	}
	return c, c.Validate()
}

// SaveConfig writes the configuration to dir, readable by the owner only.
func SaveConfig(dir string, c Config) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	// Always a new file: one that is already there may belong to someone else.
	tmp := ConfigPath(dir) + ".tmp"
	if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, ConfigPath(dir))
}

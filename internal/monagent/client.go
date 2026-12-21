package monagent

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// client talks to the API of ClusterForge.
type client struct {
	base string
	key  string
	http *http.Client
}

func newClient(c Config) *client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if c.Pin != "" {
		tr.TLSClientConfig = protocol.PinnedKeyTLSConfig(c.Pin)
	}
	return &client{base: c.Server + "/api/v1", key: c.Key, http: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
}

// apiError is an answer other than 200.
type apiError struct {
	Status  int
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("ClusterForge answered %d: %s", e.Status, e.Message)
}

func (c *client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("User-Agent", "cf-monagent/"+Version)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Message == "" {
			e.Message = http.StatusText(res.StatusCode)
		}
		return &apiError{Status: res.StatusCode, Message: e.Message}
	}
	return json.Unmarshal(raw, out)
}

func (c *client) config(ctx context.Context) (protocol.MonAgentConfig, error) {
	var out protocol.MonAgentConfig
	err := c.do(ctx, http.MethodGet, protocol.MonAgentConfigPath, nil, &out)
	return out, err
}

func (c *client) send(ctx context.Context, in protocol.MonAgentValues) (protocol.MonAgentResult, error) {
	var out protocol.MonAgentResult
	err := c.do(ctx, http.MethodPost, protocol.MonAgentValuesPath, in, &out)
	return out, err
}

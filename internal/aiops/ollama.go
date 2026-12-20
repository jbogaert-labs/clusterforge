package aiops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Ollama is een kleine client voor de API van Ollama. Hij kent bewust
// alleen lezen (/api/version, /api/tags, /api/ps) en antwoorden
// (/api/chat): ClusterForge haalt, laadt, maakt of verwijdert nooit een
// model (Jonas 7/12: "geen ander model laten inladen"; de box wordt elders
// beheerd). TestOllamaPaths bewaakt dat.
type Ollama struct {
	BaseURL string
	HTTP    *http.Client
}

// ollamaPaths zijn de enige paden die de client gebruikt.
var ollamaPaths = []string{"/api/version", "/api/tags", "/api/ps", "/api/chat"}

func (o Ollama) client() *http.Client {
	if o.HTTP != nil {
		return o.HTTP
	}
	return http.DefaultClient
}

// OllamaError is een fout van Ollama zelf (een antwoord met een status).
type OllamaError struct {
	Status int
	Msg    string
}

func (e *OllamaError) Error() string {
	if e.Msg == "" {
		return fmt.Sprintf("Ollama antwoordde %d", e.Status)
	}
	return fmt.Sprintf("Ollama antwoordde %d: %s", e.Status, e.Msg)
}

func (o Ollama) do(ctx context.Context, method, path string, in, out any) error {
	base := strings.TrimRight(o.BaseURL, "/")
	if base == "" {
		return errors.New("geen adres van Ollama")
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := o.client().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		msg := e.Error
		if msg == "" {
			msg = strings.TrimSpace(string(data))
			if len(msg) > 200 {
				msg = msg[:200]
			}
		}
		return &OllamaError{Status: resp.StatusCode, Msg: msg}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("antwoord van Ollama niet te lezen: %w", err)
	}
	return nil
}

// Version is de versie van Ollama.
func (o Ollama) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	err := o.do(ctx, http.MethodGet, "/api/version", nil, &v)
	return v.Version, err
}

// ModelInfo is een model op de AI-machine.
type ModelInfo struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Family   string `json:"family,omitempty"`
	Params   string `json:"parameter_size,omitempty"`
	Quant    string `json:"quantization_level,omitempty"`
	Modified string `json:"modified_at,omitempty"`
}

// Tags zijn de modellen die op de AI-machine staan.
func (o Ollama) Tags(ctx context.Context) ([]ModelInfo, error) {
	var r struct {
		Models []struct {
			Name       string `json:"name"`
			Model      string `json:"model"`
			Size       int64  `json:"size"`
			ModifiedAt string `json:"modified_at"`
			Details    struct {
				Family            string `json:"family"`
				ParameterSize     string `json:"parameter_size"`
				QuantizationLevel string `json:"quantization_level"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := o.do(ctx, http.MethodGet, "/api/tags", nil, &r); err != nil {
		return nil, err
	}
	out := make([]ModelInfo, 0, len(r.Models))
	for _, m := range r.Models {
		name := m.Name
		if name == "" {
			name = m.Model
		}
		out = append(out, ModelInfo{Name: name, Size: m.Size, Family: m.Details.Family, Params: m.Details.ParameterSize,
			Quant: m.Details.QuantizationLevel, Modified: m.ModifiedAt})
	}
	return out, nil
}

// Loaded is een model dat nu in het geheugen (de GPU) staat.
type Loaded struct {
	Name      string    `json:"name"`
	SizeVRAM  int64     `json:"size_vram"`
	Context   int       `json:"context_length,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

// PS geeft de geladen modellen.
func (o Ollama) PS(ctx context.Context) ([]Loaded, error) {
	var r struct {
		Models []struct {
			Name          string    `json:"name"`
			Model         string    `json:"model"`
			SizeVRAM      int64     `json:"size_vram"`
			ContextLength int       `json:"context_length"`
			ExpiresAt     time.Time `json:"expires_at"`
		} `json:"models"`
	}
	if err := o.do(ctx, http.MethodGet, "/api/ps", nil, &r); err != nil {
		return nil, err
	}
	out := make([]Loaded, 0, len(r.Models))
	for _, m := range r.Models {
		name := m.Name
		if name == "" {
			name = m.Model
		}
		out = append(out, Loaded{Name: name, SizeVRAM: m.SizeVRAM, Context: m.ContextLength, ExpiresAt: m.ExpiresAt})
	}
	return out, nil
}

// Message is een bericht in een gesprek met het model.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatRequest is één vraag aan het model. Format is een JSON-schema: het
// antwoord is dan altijd geldige JSON in die vorm.
type ChatRequest struct {
	Model     string         `json:"model"`
	Messages  []Message      `json:"messages"`
	Stream    bool           `json:"stream"`
	Format    any            `json:"format,omitempty"`
	Think     *bool          `json:"think,omitempty"`
	Options   map[string]any `json:"options,omitempty"`
	KeepAlive any            `json:"keep_alive,omitempty"`
}

// ChatResponse is het antwoord, met de tellers van Ollama.
type ChatResponse struct {
	Model      string  `json:"model"`
	Message    Message `json:"message"`
	Done       bool    `json:"done"`
	DoneReason string  `json:"done_reason"`
	// In nanoseconden.
	TotalDuration int64 `json:"total_duration"`
	LoadDuration  int64 `json:"load_duration"`
	PromptTokens  int   `json:"prompt_eval_count"`
	OutputTokens  int   `json:"eval_count"`
}

// Chat stelt één vraag (zonder stroom).
func (o Ollama) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	req.Stream = false
	var r ChatResponse
	err := o.do(ctx, http.MethodPost, "/api/chat", req, &r)
	return r, err
}

// ValidURL controleert het adres van Ollama: http of https, een host, en
// geen pad, query of gebruiker.
func ValidURL(raw string) (string, error) {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(raw)
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		return "", errors.New("het adres van Ollama is zoals http://ollama.home.arpa:11434")
	case u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "":
		return "", errors.New("het adres van Ollama heeft geen pad, query of gebruiker: alleen http://host:poort")
	case len(raw) > 200:
		return "", errors.New("het adres van Ollama is te lang")
	}
	return raw, nil
}

// HostPort geeft host en poort van een adres van Ollama.
func HostPort(raw string) (string, string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "", "", false
	}
	port := u.Port()
	if port == "" {
		// Zonder poort praat de client op de standaardpoort van het schema.
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return u.Hostname(), port, true
}

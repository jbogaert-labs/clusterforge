package aiops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"
)

// Het cloudmodel (plugin ai-diagnose, Jonas 13/12: "lokale Ollama als
// standaard, cloud-API optioneel"). Alleen als een beheerder bij AI →
// Instellingen het model op Anthropic zet en zelf een API-sleutel invult.
// De sleutel staat versleuteld in de database; de webinterface, het
// logboek en het auditlog tonen hooguit de laatste 4 tekens. Er zijn geen
// GPU-vensters: een vraag gaat meteen.
//
// Het antwoord moet JSON zijn in dezelfde vorm als bij Ollama. De vorm
// staat in de opdracht (structured outputs kunnen de open
// "parameters"-objecten van de acties niet aan); het antwoord wordt
// daarna even streng gecontroleerd als dat van het lokale model.

// cloudMaxTokens: ruim genoeg voor een diagnose met 12 bevindingen en het
// denken van het model, zonder te streamen.
const cloudMaxTokens = 16000

func (s *Service) cloudClient(key string) anthropic.Client {
	opts := []option.RequestOption{option.WithAPIKey(key), option.WithMaxRetries(2), option.WithHTTPClient(&http.Client{Timeout: 15 * time.Minute})}
	if s.CloudBaseURL != "" {
		opts = append(opts, option.WithBaseURL(s.CloudBaseURL))
	}
	return anthropic.NewClient(opts...)
}

// checkCloud: er is een sleutel en het model bestaat (Models API, kost
// geen tokens; hoogstens elke 5 minuten gevraagd).
func (s *Service) checkCloud(ctx context.Context, st Settings) Gate {
	now := s.Now()
	g := Gate{Checked: now, NumCtx: 200000, WindowOpen: true, ModelPresent: true}
	key, err := s.cloudKey(st)
	if err != nil {
		g.Why = err.Error()
		return g
	}
	s.mu.Lock()
	cached := s.cloudOK == st.CloudModel && now.Sub(s.cloudAt) < 5*time.Minute
	s.mu.Unlock()
	if !cached {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		c := s.cloudClient(key)
		info, err := c.Models.Get(cctx, st.CloudModel, anthropic.ModelGetParams{})
		if err != nil {
			g.Why = "de API van Anthropic antwoordt niet of weigert: " + cloudErr(err)
			return g
		}
		if info.MaxInputTokens > 0 {
			s.mu.Lock()
			s.cloudCtx = int(info.MaxInputTokens)
			s.mu.Unlock()
		}
		s.mu.Lock()
		s.cloudOK, s.cloudAt = st.CloudModel, now
		s.mu.Unlock()
	}
	s.mu.Lock()
	if s.cloudCtx > 0 {
		// De toestand mag groot zijn, maar niet groter dan nodig: een
		// diagnose kost dan geen fortuin.
		g.NumCtx = min(s.cloudCtx, 200000)
	}
	s.mu.Unlock()
	g.Reachable, g.Version, g.OK = true, "Anthropic API", true
	g.Models = []ModelInfo{{Name: st.CloudModel}}
	return g
}

// cloudErr is een fout van de API zonder de sleutel.
func cloudErr(err error) string {
	var ae *anthropic.Error
	if errors.As(err, &ae) {
		switch ae.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Sprintf("HTTP %d: de API-sleutel klopt niet of heeft geen rechten", ae.StatusCode)
		case http.StatusNotFound:
			return "HTTP 404: dat model bestaat niet"
		case http.StatusTooManyRequests:
			return "HTTP 429: te veel vragen of het budget is op"
		}
		return fmt.Sprintf("HTTP %d", ae.StatusCode)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "geen antwoord binnen de tijd"
	}
	return "netwerkfout"
}

// chatCloud stelt één vraag aan het cloudmodel. Het antwoord komt terug
// zoals bij Ollama (Message.Content = de JSON).
func (s *Service) chatCloud(ctx context.Context, src Source, st Settings, kind string, msgs []Message, format any) (ChatResponse, error) {
	key, err := s.cloudKey(st)
	if err != nil {
		return ChatResponse{}, err
	}
	var system strings.Builder
	var conv []anthropic.BetaMessageParam
	for _, m := range msgs {
		switch m.Role {
		case "system":
			system.WriteString(m.Content)
			system.WriteString("\n\n")
		case "assistant":
			conv = append(conv, anthropic.BetaMessageParam{Role: anthropic.BetaMessageParamRoleAssistant, Content: []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(m.Content)}})
		default:
			conv = append(conv, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(m.Content)))
		}
	}
	if format != nil {
		schema, _ := json.Marshal(format)
		system.WriteString("Antwoord met alleen één JSON-object (geen tekst ervoor of erna, geen codeblok) dat voldoet aan dit JSON-schema:\n")
		system.Write(schema)
	}
	p := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(st.CloudModel),
		MaxTokens: cloudMaxTokens,
		System:    []anthropic.BetaTextBlockParam{{Text: system.String()}},
		Messages:  conv,
		// Weigert het model een vraag, dan herhaalt de API ze op het model
		// dat Anthropic voor die soort weigering aanraadt.
		Fallbacks: anthropic.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()},
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	}
	cctx, cancel := context.WithTimeout(ctx, st.RequestTimeout)
	defer cancel()
	start := time.Now()
	c := s.cloudClient(key)
	msg, err := c.Beta.Messages.New(cctx, p)
	chars := 0
	for _, m := range msgs {
		chars += len(m.Content)
	}
	entry := AuditEntry{Source: src.Kind, Kind: "model", Tool: kind, OK: err == nil, Duration: time.Since(start), UserID: src.UserID, JobID: src.JobID,
		Args: map[string]any{"provider": ProviderAnthropic, "model": st.CloudModel, "prompt_chars": chars}}
	var resp ChatResponse
	if msg != nil {
		resp.Model = string(msg.Model)
		resp.DoneReason = string(msg.StopReason)
		resp.PromptTokens, resp.OutputTokens = int(msg.Usage.InputTokens), int(msg.Usage.OutputTokens)
		entry.Args = map[string]any{"provider": ProviderAnthropic, "model": st.CloudModel, "prompt_chars": chars, "prompt_tokens": resp.PromptTokens,
			"output_tokens": resp.OutputTokens, "done_reason": resp.DoneReason}
	}
	switch {
	case err != nil && ctx.Err() != nil:
		entry.Error = "geannuleerd"
		s.audit(ctx, entry)
		return resp, errCanceled
	case err != nil:
		entry.Error = cloudErr(err)
		s.audit(ctx, entry)
		var ae *anthropic.Error
		if errors.As(err, &ae) && (ae.StatusCode >= 500 || ae.StatusCode == 429) {
			return resp, &OllamaError{Status: ae.StatusCode, Msg: "Anthropic: " + cloudErr(err)}
		}
		if errors.As(err, &ae) {
			return resp, permanent{"Anthropic: " + cloudErr(err)}
		}
		return resp, fmt.Errorf("cloud-API (Anthropic): %s", cloudErr(err))
	}
	s.audit(ctx, entry)
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return resp, permanent{"het cloudmodel weigerde deze vraag"}
	}
	var text strings.Builder
	for _, b := range msg.Content {
		if tb, ok := b.AsAny().(anthropic.BetaTextBlock); ok {
			text.WriteString(tb.Text)
		}
	}
	out := strings.TrimSpace(text.String())
	if format != nil {
		out = jsonObject(out)
	}
	if out == "" {
		return resp, fmt.Errorf("het cloudmodel gaf een leeg antwoord (%s)", resp.DoneReason)
	}
	resp.Message = Message{Role: "assistant", Content: out}
	resp.Done = true
	return resp, nil
}

// jsonObject haalt het JSON-object uit een antwoord (ook als het model er
// toch een codeblok of een zin rond zette).
func jsonObject(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	i, j := strings.Index(s, "{"), strings.LastIndex(s, "}")
	if i < 0 || j < i {
		return strings.TrimSpace(s)
	}
	return s[i : j+1]
}

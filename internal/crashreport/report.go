package crashreport

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// Report is wat een export bevat: genoeg om een bug te begrijpen, zonder
// geheimen.
type Report struct {
	Generated  time.Time `json:"generated_at"`
	Version    string    `json:"version"`
	Commit     string    `json:"commit,omitempty"`
	BuildDate  string    `json:"build_date,omitempty"`
	Image      string    `json:"image,omitempty"`
	Mode       string    `json:"mode,omitempty"`
	Host       string    `json:"host"`
	GoVersion  string    `json:"go_version"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch"`
	Uptime     string    `json:"uptime"`
	Goroutines int       `json:"goroutines"`
	Redacted   bool      `json:"addresses_redacted"`
	FromMemory bool      `json:"from_memory,omitempty"`
	Entries    []Entry   `json:"entries"`
}

// Meta is wat de server over zichzelf meegeeft.
type Meta struct {
	Commit, BuildDate, Image, Mode string
}

// Build maakt het rapport. Adressen worden verborgen als de instelling
// dat zegt.
func (r *Recorder) Build(ctx context.Context, m Meta) (Report, error) {
	s, err := r.Settings(ctx)
	if err != nil {
		s = DefaultSettings()
	}
	list, mem, err := r.List(ctx, 0)
	if err != nil {
		return Report{}, err
	}
	now := r.Now()
	rep := Report{Generated: now.UTC(), Version: r.Version, Commit: m.Commit, BuildDate: m.BuildDate, Image: m.Image, Mode: m.Mode,
		Host: r.Host, GoVersion: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH,
		Uptime: now.Sub(r.started).Round(time.Second).String(), Goroutines: runtime.NumGoroutine(),
		Redacted: s.RedactAddresses, FromMemory: mem, Entries: list}
	if rep.Entries == nil {
		rep.Entries = []Entry{}
	}
	if s.RedactAddresses {
		rep.Host = hostLabel(rep.Host)
		for i := range rep.Entries {
			e := &rep.Entries[i]
			e.Message, e.Detail, e.Stack = RedactAddresses(e.Message), RedactAddresses(e.Detail), RedactAddresses(e.Stack)
			e.Host = hostLabel(e.Host)
		}
	}
	return rep, nil
}

// hostLabel maakt van een hostnaam een vast, anoniem label.
func hostLabel(h string) string {
	if h == "" {
		return ""
	}
	return "server-" + Fingerprint("host", "", h)[:6]
}

// JSON is het rapport als JSON.
func (rep Report) JSON() ([]byte, error) {
	return json.MarshalIndent(rep, "", "  ")
}

// Markdown is het rapport als Markdown, klaar om in een GitHub-issue te
// plakken. Altijd in het Engels: issues op GitHub zijn Engels.
func (rep Report) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# ClusterForge crash report\n\n")
	fmt.Fprintf(&b, "| | |\n|---|---|\n")
	row := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "| %s | `%s` |\n", k, strings.ReplaceAll(v, "|", "\\|"))
		}
	}
	row("Generated", rep.Generated.Format(time.RFC3339))
	row("Version", rep.Version)
	row("Commit", rep.Commit)
	row("Build date", rep.BuildDate)
	row("Image", rep.Image)
	row("Runs as", rep.Mode)
	row("Server", rep.Host)
	row("Go", rep.GoVersion)
	row("OS/arch", rep.OS+"/"+rep.Arch)
	row("Uptime", rep.Uptime)
	row("Goroutines", fmt.Sprint(rep.Goroutines))
	if rep.Redacted {
		row("Addresses", "redacted")
	}
	if rep.FromMemory {
		row("Source", "memory of this server (database unreachable)")
	}
	fmt.Fprintf(&b, "\n## Entries (%d)\n\n", len(rep.Entries))
	if len(rep.Entries) == 0 {
		b.WriteString("No errors or crashes recorded.\n")
	}
	for i, e := range rep.Entries {
		fmt.Fprintf(&b, "### %d. [%s] %s\n\n", i+1, e.Level, oneLine(e.Message))
		fmt.Fprintf(&b, "- source: `%s`\n- seen: %d× (first %s, last %s)\n- server: `%s`, version `%s`\n\n",
			e.Source, e.Count, e.FirstSeen.UTC().Format(time.RFC3339), e.LastSeen.UTC().Format(time.RFC3339), e.Host, e.Version)
		if e.Detail != "" {
			fmt.Fprintf(&b, "```text\n%s\n```\n\n", fence(e.Detail))
		}
		if e.Stack != "" {
			fmt.Fprintf(&b, "<details><summary>Stack</summary>\n\n```text\n%s\n```\n\n</details>\n\n", fence(e.Stack))
		}
	}
	return b.String()
}

func oneLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " …"
	}
	return s
}

// fence voorkomt dat een ``` in de tekst het codeblok sluit.
func fence(s string) string { return strings.ReplaceAll(s, "```", "ʼʼʼ") }

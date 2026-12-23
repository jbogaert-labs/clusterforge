// Package agentdist serveert het installatiescript en de cf-agent-binaries,
// zodat een node de agent rechtstreeks van zijn eigen ClusterForge haalt.
package agentdist

import (
	"bytes"
	_ "embed"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

//go:embed install.sh
var installScript []byte

//go:embed monagent.ps1
var monAgentScript []byte

//go:embed golden-image.sh
var goldenImageScript []byte

//go:embed ct-template.sh
var ctTemplateScript []byte

// downloadable zijn de enige bestanden die uit de agentmap geserveerd worden.
var downloadable = map[string]bool{
	"cf-agent-linux-amd64":        true,
	"cf-agent-linux-arm64":        true,
	"cf-agent-linux-amd64.sha256": true,
	"cf-agent-linux-arm64.sha256": true,
	// OPNsense (fase 34).
	"cf-agent-freebsd-amd64":        true,
	"cf-agent-freebsd-amd64.sha256": true,
	// The monitoring agent for Windows (cf-monagent).
	"cf-monagent-windows-amd64.exe":        true,
	"cf-monagent-windows-amd64.exe.sha256": true,
	// Ondertekening (14/12).
	ManifestName:  true,
	SignatureName: true,
	PublicKeyName: true,
}

// InstallScript serveert /install/agent.sh. Biedt de server ondertekende
// agents aan (cf-agent.manifest met handtekening in dir), dan vult hij de
// publieke sleutel en de versie van dat manifest in als standaard voor
// --pubkey en --version: het script installeert dan alleen precies die,
// ondertekende agent. pinned is CF_AGENT_PUBKEY.
func InstallScript(dir, pinned string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(Script(dir, pinned))
	}
}

// Script is install.sh met de standaardsleutel en -versie van de agents in
// dir ingevuld (leeg als ze niet ondertekend zijn).
func Script(dir, pinned string) []byte {
	key, version := signedDefaults(dir, pinned)
	s := bytes.Replace(installScript, []byte("\nCF_PUBKEY_DEFAULT=\"\"\n"), []byte("\nCF_PUBKEY_DEFAULT=\""+key+"\"\n"), 1)
	return bytes.Replace(s, []byte("\nCF_PIN_DEFAULT=\"\"\n"), []byte("\nCF_PIN_DEFAULT=\""+version+"\"\n"), 1)
}

// signedDefaults geeft de sleutel en de versie als dir een ondertekend
// manifest heeft; de handtekening zelf controleert het script.
func signedDefaults(dir, pinned string) (key, version string) {
	k, err := PublicKey(dir, pinned)
	if err != nil {
		return "", ""
	}
	if _, err := os.Stat(filepath.Join(dir, SignatureName)); err != nil {
		return "", ""
	}
	raw, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return "", ""
	}
	m, err := ParseManifest(raw)
	if err != nil {
		return "", ""
	}
	// String() is base64 en Version past op versionRE: veilig in het script.
	return k.String(), m.Version
}

// GoldenImageScript serveert /install/golden-image.sh, dat op een
// Proxmox-host een VM-template met cf-agent maakt.
func GoldenImageScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(goldenImageScript)
}

// CTTemplateScript serveert /install/ct-template.sh, dat op een
// Proxmox-host een CT-template met cf-agent maakt.
func CTTemplateScript(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write(ctTemplateScript)
}

// MonAgentScript serves /install/monagent.ps1, which installs the
// monitoring agent for Windows from this server. Like agent.sh it carries
// the public key of the signed agents in dir as its default.
func MonAgentScript(dir, pinned string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(MonAgentPS1(dir, pinned))
	}
}

// MonAgentPS1 is monagent.ps1 with the public key of the signed agents in
// dir filled in (empty when they are not signed).
func MonAgentPS1(dir, pinned string) []byte {
	key, _ := signedDefaults(dir, pinned)
	return bytes.Replace(monAgentScript, []byte("\n$CfPubkeyDefault = ''\n"), []byte("\n$CfPubkeyDefault = '"+key+"'\n"), 1)
}

// Downloads serveert /downloads/<naam> uit dir.
func Downloads(dir string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/downloads/")
		if !downloadable[name] {
			http.NotFound(w, r)
			return
		}
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			http.Error(w, "deze agent is niet meegebouwd in deze server", http.StatusNotFound)
			return
		}
		defer func() { _ = f.Close() }()
		st, err := f.Stat()
		if err != nil || st.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		if strings.HasSuffix(name, ".sha256") {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		w.Header().Set("Cache-Control", "no-cache")
		// The server's write limit of a minute is too short for an agent of
		// tens of megabytes over a slow line.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(10 * time.Minute))
		http.ServeContent(w, r, name, st.ModTime(), f)
	}
}

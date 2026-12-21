package agentdist

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/minisign"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Ondertekende agents (bundel client-apps 14/12): naast de binaries staat
// cf-agent.manifest met de versie, het protocol en de sha256 van elke
// binary, en cf-agent.manifest.minisig, een minisign-handtekening daarover.
// install.sh en de server (agents bijwerken) controleren die handtekening
// met de publieke sleutel; de geheime sleutel staat alleen in de CI
// (geheim CF_AGENT_SIGNING_KEY), nooit in de repo of het image.

const (
	ManifestName  = "cf-agent.manifest"
	SignatureName = ManifestName + ".minisig"
	PublicKeyName = "minisign.pub"
)

// Binaries zijn de agent-binaries die de server aanbiedt.
var Binaries = []string{"cf-agent-linux-amd64", "cf-agent-linux-arm64", "cf-agent-freebsd-amd64", "cf-monagent-windows-amd64.exe"}

// versionRE is wat een versie in het manifest en in install.sh mag zijn.
var versionRE = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$`)

// ValidVersion zegt of v als versie in het manifest mag.
func ValidVersion(v string) bool { return versionRE.MatchString(v) }

// Manifest is de inhoud van cf-agent.manifest.
type Manifest struct {
	Version  string
	Protocol int
	// SHA256 per bestandsnaam, zoals cf-agent-linux-amd64.
	SHA256 map[string]string
}

// BuildManifest maakt het manifest voor de binaries in dir.
func BuildManifest(dir, version string) ([]byte, error) {
	if !ValidVersion(version) {
		return nil, fmt.Errorf("ongeldige versie %q", version)
	}
	var b bytes.Buffer
	b.WriteString("# cf-agent: versie, protocol en sha256 per binary, ondertekend met minisign\n")
	fmt.Fprintf(&b, "version %s\nprotocol %d\n", version, protocol.Version)
	n := 0
	for _, name := range Binaries {
		sum, err := fileSum(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "sha256 %s %s\n", sum, name)
		n++
	}
	if n == 0 {
		return nil, fmt.Errorf("geen agent-binaries in %s", dir)
	}
	return b.Bytes(), nil
}

func fileSum(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ParseManifest leest een manifest.
func ParseManifest(b []byte) (Manifest, error) {
	m := Manifest{SHA256: map[string]string{}}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		switch {
		case f[0] == "version" && len(f) == 2 && ValidVersion(f[1]):
			m.Version = f[1]
		case f[0] == "protocol" && len(f) == 2:
			p, err := strconv.Atoi(f[1])
			if err != nil {
				return m, errors.New("ongeldig protocol in het manifest")
			}
			m.Protocol = p
		case f[0] == "sha256" && len(f) == 3 && len(f[1]) == 64:
			m.SHA256[f[2]] = strings.ToLower(f[1])
		default:
			return m, fmt.Errorf("onbekende regel in het manifest: %q", sc.Text())
		}
	}
	if m.Version == "" || len(m.SHA256) == 0 {
		return m, errors.New("onvolledig manifest")
	}
	return m, nil
}

// SignManifest schrijft het manifest, de handtekening en de publieke
// sleutel naast de binaries in dir.
func SignManifest(dir, version string, key minisign.PrivateKey) (Manifest, error) {
	raw, err := BuildManifest(dir, version)
	if err != nil {
		return Manifest{}, err
	}
	m, err := ParseManifest(raw)
	if err != nil {
		return m, err
	}
	trusted := fmt.Sprintf("file:%s\tversion:%s\tprotocol:%d", ManifestName, version, protocol.Version)
	sig := minisign.Sign(key, raw, trusted)
	for name, data := range map[string][]byte{ManifestName: raw, SignatureName: sig, PublicKeyName: key.Public().File()} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return m, err
		}
	}
	return m, nil
}

// ErrUnsigned: de server heeft geen ondertekende agents (geen manifest,
// handtekening of publieke sleutel).
var ErrUnsigned = errors.New("de agents van deze server zijn niet ondertekend")

// PublicKey geeft de publieke sleutel waarmee de agents in dir gecontroleerd
// worden: pinned (CF_AGENT_PUBKEY) als die gezet is, anders minisign.pub in
// dir. Geen sleutel geeft ErrUnsigned.
func PublicKey(dir, pinned string) (minisign.PublicKey, error) {
	if strings.TrimSpace(pinned) != "" {
		k, err := minisign.ParsePublicKey(pinned)
		if err != nil {
			return k, fmt.Errorf("CF_AGENT_PUBKEY: %w", err)
		}
		return k, nil
	}
	b, err := os.ReadFile(filepath.Join(dir, PublicKeyName))
	if errors.Is(err, os.ErrNotExist) {
		return minisign.PublicKey{}, ErrUnsigned
	}
	if err != nil {
		return minisign.PublicKey{}, err
	}
	return minisign.ParsePublicKey(string(b))
}

// VerifyDir controleert de handtekening van het manifest in dir en of elke
// binary in dir overeenkomt met het manifest. Zonder manifest of sleutel
// geeft het ErrUnsigned.
func VerifyDir(dir, pinned string) (Manifest, error) {
	key, err := PublicKey(dir, pinned)
	if err != nil {
		return Manifest{}, err
	}
	raw, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{}, ErrUnsigned
	}
	if err != nil {
		return Manifest{}, err
	}
	sig, err := os.ReadFile(filepath.Join(dir, SignatureName))
	if errors.Is(err, os.ErrNotExist) {
		return Manifest{}, ErrUnsigned
	}
	if err != nil {
		return Manifest{}, err
	}
	if _, err := minisign.Verify(key, raw, sig); err != nil {
		return Manifest{}, fmt.Errorf("handtekening van %s: %w", ManifestName, err)
	}
	m, err := ParseManifest(raw)
	if err != nil {
		return m, err
	}
	names := make([]string, 0, len(m.SHA256))
	for n := range m.SHA256 {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		sum, err := fileSum(filepath.Join(dir, n))
		if err != nil {
			return m, fmt.Errorf("%s uit het manifest: %w", n, err)
		}
		if sum != m.SHA256[n] {
			return m, fmt.Errorf("%s klopt niet met het ondertekende manifest", n)
		}
	}
	return m, nil
}

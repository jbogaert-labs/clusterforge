package configbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/textdiff"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// FileEntry is één bestand in een versie, zonder inhoud. HMAC is een
// vingerafdruk met een sleutel afgeleid van de masterkey: gelijk = zelfde
// inhoud, maar zonder masterkey niet te raden.
type FileEntry struct {
	Path   string `json:"path"`
	Size   int    `json:"size"`
	Mode   uint32 `json:"mode"`
	UID    int    `json:"uid"`
	GID    int    `json:"gid"`
	Link   string `json:"link,omitempty"`
	HMAC   string `json:"hmac"`
	Secret bool   `json:"secret,omitempty"`
}

// file is een bestand met inhoud (na het uitpakken).
type file struct {
	FileEntry
	Data []byte
}

const maxUnpacked = 64 << 20

// unpack leest een tar.gz van de agent.
func unpack(archive []byte, key []byte) ([]file, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, fmt.Errorf("back-up onleesbaar: %w", err)
	}
	tr := tar.NewReader(gz)
	var out []file
	total := 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("back-up onleesbaar: %w", err)
		}
		p := "/" + strings.TrimPrefix(path.Clean("/"+h.Name), "/")
		if protocol.ValidConfigPath(p) != "" {
			continue
		}
		f := file{FileEntry: FileEntry{Path: p, Mode: uint32(h.Mode) & 0o7777, UID: h.Uid, GID: h.Gid}}
		switch h.Typeflag {
		case tar.TypeSymlink:
			f.Link = h.Linkname
			f.HMAC = mac(key, []byte("link:"+h.Linkname))
		case tar.TypeReg:
			data, err := io.ReadAll(io.LimitReader(tr, protocol.MaxConfigFile+1))
			if err != nil {
				return nil, err
			}
			total += len(data)
			if total > maxUnpacked {
				return nil, errors.New("back-up is uitgepakt te groot")
			}
			f.Data, f.Size = data, len(data)
			f.HMAC = mac(key, data)
		default:
			continue
		}
		f.Secret = secretFile(p, f.Data)
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b file) int { return strings.Compare(a.Path, b.Path) })
	return out, nil
}

func mac(key, data []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return hex.EncodeToString(m.Sum(nil))[:32]
}

// manifestOf is de lijst zonder inhoud, en de vingerafdruk van het geheel.
func manifestOf(files []file, key []byte) ([]FileEntry, string) {
	out := make([]FileEntry, len(files))
	var b strings.Builder
	for i, f := range files {
		out[i] = f.FileEntry
		fmt.Fprintf(&b, "%s\x00%o\x00%d\x00%d\x00%s\n", f.Path, f.Mode, f.UID, f.GID, f.HMAC)
	}
	return out, mac(key, []byte(b.String()))
}

var (
	secretPath = regexp.MustCompile(`(^/etc/pve/priv/|^/root/\.ssh/id_|^/etc/ssh/ssh_host_.*_key$|\.(key|pw|pem|p12|pfx|keytab|secret|secrets|psk)$|/private/|^/etc/ssl/private|^/etc/proxmox-backup/(.*\.key|.*shadow.*|token\.shadow)$|^/etc/iscsi/iscsid\.conf$|^/etc/pve/.*\.pw$|credentials|` +
		// Credential files whose format names no key (security review
		// CF-01): the Postfix SASL map, PPP and davfs2 secrets, the exim
		// client password file, ssmtp and WireGuard.
		`(^|/)sasl_passwd(\.db|\.lmdb)?$|^/etc/ppp/(chap|pap)-secrets$|^/etc/davfs2/secrets$|(^|/)passwd\.client$|^/etc/ssmtp/|^/etc/wireguard/)`)
	privateKey = []byte("PRIVATE KEY-----")
)

// secretFile: de inhoud is een sleutel of een wachtwoordbestand; die toont
// de webinterface nooit, ook niet gemaskeerd.
func secretFile(p string, data []byte) bool {
	return secretPath.MatchString(p) || bytes.Contains(data, privateKey)
}

var (
	// sleutel = waarde in configbestanden (ini, yaml, shell).
	confSecret = regexp.MustCompile(`(?im)^(\s*[\w.-]*(?:password|passwd|passphrase|secret|token|psk|api[_-]?key|auth[_-]?key|auth_?pass|requirepass|masterauth|private[_-]?key|presharedkey|bindpw|community)[\w.-]*\s*[:= ]\s*)(\S.*)$`)
	// Any setting whose name ends in "key" (SESSION_KEY, JWT_SIGNING_KEY,
	// ENCRYPTION_KEY): masking a harmless one costs less than showing a
	// real one.
	keySecret = regexp.MustCompile(`(?im)^(\s*(?:export\s+)?[\w.-]*key\s*[:=]\s*)(\S.*)$`)
	// <password>...</password> en dergelijke in config.xml.
	xmlSecret = regexp.MustCompile(`(?i)(<([\w:-]*(?:password|passwd|secret|psk|prv|privkey|private|token|apikey|api_key|authkey|key|bindpw)[\w:-]*|tls)(?:\s[^>]*)?>)([^<]+)(</)`)
)

// Mask maskeert wachtwoorden in een tekst om te tonen. It is a courtesy
// for an administrator who reads a file, never the access control: who may
// read content is decided before Mask is called.
func Mask(s string) string {
	s = protocol.MaskSecrets(s)
	s = confSecret.ReplaceAllString(s, "${1}***")
	s = keySecret.ReplaceAllString(s, "${1}***")
	s = xmlSecret.ReplaceAllString(s, "${1}***${4}")
	return s
}

// WithoutContent keeps which files changed and how many lines, and drops
// the diff text: what a viewer may see of a version.
func WithoutContent(v DiffView) DiffView {
	files := make([]FileDiff, len(v.Files))
	for i, f := range v.Files {
		if f.Diff != "" {
			f.Diff = ""
			if f.Note == "" {
				f.Note = "alleen een beheerder ziet de inhoud"
			}
		}
		files[i] = f
	}
	v.Files = files
	return v
}

// FileDiff is het verschil van één bestand tussen twee versies.
type FileDiff struct {
	Path string `json:"path"`
	// Status: added, removed, changed (inhoud), meta (rechten, eigenaar of
	// koppeling).
	Status string `json:"status"`
	Secret bool   `json:"secret,omitempty"`
	// Diff is de unified diff, gemaskeerd; leeg bij een geheim, een
	// binair of een te groot bestand (Note zegt waarom).
	Diff    string `json:"diff,omitempty"`
	Changed int    `json:"changed,omitempty"`
	Note    string `json:"note,omitempty"`
}

func binary(b []byte) bool {
	return bytes.IndexByte(b, 0) >= 0
}

// diffFiles vergelijkt old met new.
func diffFiles(old, new []file) []FileDiff {
	om := map[string]file{}
	for _, f := range old {
		om[f.Path] = f
	}
	nm := map[string]file{}
	for _, f := range new {
		nm[f.Path] = f
	}
	var out []FileDiff
	text := func(d *FileDiff, a, b file) {
		switch {
		case a.Secret || b.Secret:
			d.Secret = true
			d.Note = "geheim: inhoud niet getoond"
		case a.Link != "" || b.Link != "":
			d.Note = fmt.Sprintf("koppeling %q → %q", a.Link, b.Link)
		case binary(a.Data) || binary(b.Data):
			d.Note = "binair bestand"
		default:
			diff, n := textdiff.Diff(Mask(string(a.Data)), Mask(string(b.Data)), "a"+d.Path, "b"+d.Path)
			if n < 0 {
				d.Note = "te groot om te vergelijken"
			}
			d.Diff, d.Changed = diff, n
		}
	}
	for _, f := range new {
		o, ok := om[f.Path]
		switch {
		case !ok:
			d := FileDiff{Path: f.Path, Status: "added"}
			text(&d, file{FileEntry: FileEntry{Path: f.Path}}, f)
			out = append(out, d)
		case o.HMAC != f.HMAC:
			d := FileDiff{Path: f.Path, Status: "changed"}
			text(&d, o, f)
			out = append(out, d)
		case o.Mode != f.Mode || o.UID != f.UID || o.GID != f.GID:
			out = append(out, FileDiff{Path: f.Path, Status: "meta", Secret: f.Secret,
				Note: fmt.Sprintf("rechten %o → %o, eigenaar %d:%d → %d:%d", o.Mode, f.Mode, o.UID, o.GID, f.UID, f.GID)})
		}
	}
	for _, f := range old {
		if _, ok := nm[f.Path]; !ok {
			d := FileDiff{Path: f.Path, Status: "removed"}
			text(&d, f, file{FileEntry: FileEntry{Path: f.Path}})
			out = append(out, d)
		}
	}
	slices.SortFunc(out, func(a, b FileDiff) int { return strings.Compare(a.Path, b.Path) })
	return out
}

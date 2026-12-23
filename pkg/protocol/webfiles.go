package protocol

import (
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

// Web files for LookForge (plugin lookforge): the agent reads the static
// files of a website from a directory an administrator approved, on the host
// or inside a container volume, so LookForge can build a theme from them.
//
// The agent only reads. It never follows a symbolic link, skips hidden
// files and directories, and only returns the file types in WebFileTypes.
// The server pulls a listing first and then every file in chunks, because
// one NATS message holds at most about 900 KiB.

// WebFilesSince is the first protocol version with the subject webfiles.
const WebFilesSince = 77

// SubjectWebFiles carries the requests: cf.node.<id>.webfiles.
const SubjectWebFiles = "webfiles"

const (
	TypeWebFilesRequest = "webfiles_request"
	TypeWebFilesResult  = "webfiles_result"
)

// Requests.
const (
	// WebFilesOpSuggest lists likely web roots on the node: root
	// directives of nginx and Apache and directories under /var/www.
	WebFilesOpSuggest = "suggest"
	// WebFilesOpList lists the files under the root that would be sent.
	WebFilesOpList = "list"
	// WebFilesOpRead reads one chunk of one file.
	WebFilesOpRead = "read"
)

const (
	// WebFilesTimeout is how long one request may take.
	WebFilesTimeout = 60 * time.Second
	// MaxWebFiles is the most files in one bundle.
	MaxWebFiles = 2000
	// MaxWebFile is the largest file; a larger one is skipped.
	MaxWebFile = 5 << 20
	// MaxWebBundle is the most bytes in one bundle; files past it are
	// skipped.
	MaxWebBundle = 50 << 20
	// WebChunk is the most bytes one read returns; as base64 in JSON it
	// stays well under the NATS limit.
	WebChunk = 512 << 10
	// MaxWebDepth is how deep the agent walks below the root.
	MaxWebDepth = 16
)

// WebFileTypes are the extensions that are sent. JSON is only sent with a
// fixed name or inside a translation directory (WebJSONAllowed): from the
// content the agent cannot tell a translation from a file with secrets.
var WebFileTypes = []string{
	".html", ".htm", ".css", ".js", ".mjs",
	".png", ".jpg", ".jpeg", ".gif", ".webp", ".avif", ".svg", ".ico", ".bmp",
	".woff", ".woff2", ".ttf", ".otf", ".eot",
	".webmanifest",
}

// WebJSONNames are JSON files that are always sent.
var WebJSONNames = []string{"manifest.json", "site.webmanifest"}

// WebJSONDirs are directories whose JSON files are sent (translations).
var WebJSONDirs = []string{"locales", "i18n", "lang"}

// WebFileAllowed says why a file (relative to the root, with slashes) is
// not sent, or "" when it is.
func WebFileAllowed(rel string) string {
	base := path.Base(rel)
	ext := strings.ToLower(path.Ext(base))
	for _, part := range strings.Split(rel, "/") {
		if strings.HasPrefix(part, ".") {
			return "hidden"
		}
	}
	switch {
	case ext == ".map":
		return "source map"
	case ext == ".json":
		if slices.Contains(WebJSONNames, strings.ToLower(base)) {
			return ""
		}
		for _, part := range strings.Split(path.Dir(rel), "/") {
			if slices.Contains(WebJSONDirs, strings.ToLower(part)) {
				return ""
			}
		}
		return "json"
	case slices.Contains(WebFileTypes, ext):
		return ""
	}
	return "type"
}

// WebRootDenied are directories that are never a web root, nor contain one.
var WebRootDenied = []string{"/proc", "/sys", "/dev", "/run", "/boot", "/etc", "/root",
	"/var/lib/clusterforge", "/var/lib/docker/containers", "/var/lib/postgresql", "/var/lib/mysql"}

// ValidWebRoot says why p cannot be a web root, or "". A root is an
// absolute, clean path at least two levels deep (/var/www, /srv/site), so
// a typing error cannot send a whole file system.
func ValidWebRoot(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") {
		return fmt.Sprintf("%q is geen absoluut pad", p)
	}
	if len(p) > 1024 || strings.ContainsAny(p, "\x00\n\r") {
		return fmt.Sprintf("ongeldig pad %q", p)
	}
	if path.Clean(p) != p {
		return fmt.Sprintf("%q is geen net pad (geen .., // of / op het einde)", p)
	}
	if strings.Count(p, "/") < 2 {
		return fmt.Sprintf("%s is te ruim: kies de map van de website zelf", p)
	}
	for _, d := range WebRootDenied {
		if p == d || strings.HasPrefix(p, d+"/") {
			return fmt.Sprintf("%s ligt onder %s en kan geen webmap zijn", p, d)
		}
	}
	for _, part := range strings.Split(p, "/") {
		if strings.HasPrefix(part, ".") {
			return fmt.Sprintf("%s bevat een verborgen map", p)
		}
	}
	return ""
}

// WebFilesRequest is a request to the agent.
type WebFilesRequest struct {
	ID       string    `json:"id"`
	Op       string    `json:"op"`
	Deadline time.Time `json:"deadline"`
	// Container: empty = Path is on the host; otherwise Path is inside this
	// container and the agent maps it to the volume that holds it.
	Container string `json:"container,omitempty"`
	Path      string `json:"path,omitempty"`
	// File, Offset and Length for read: the file relative to the root.
	File   string `json:"file,omitempty"`
	Offset int64  `json:"offset,omitempty"`
	Length int    `json:"length,omitempty"`
}

// WebFile is one file in a listing.
type WebFile struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// WebSkipped is a file that is not sent, with the reason: hidden, symlink,
// type, json, source map, too large, too many, bundle full, unreadable.
type WebSkipped struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// WebRootSuggestion is a likely web root.
type WebRootSuggestion struct {
	Container string `json:"container,omitempty"`
	Path      string `json:"path"`
	// Source says where it was found: nginx, apache, var-www, docker.
	Source string `json:"source"`
}

// WebFilesResponse is the answer.
type WebFilesResponse struct {
	Error string `json:"error,omitempty"`
	// Root is the directory on the host that was read.
	Root    string       `json:"root,omitempty"`
	Files   []WebFile    `json:"files,omitempty"`
	Skipped []WebSkipped `json:"skipped,omitempty"`
	// Data is the chunk (read); EOF when it was the last.
	Data []byte `json:"data,omitempty"`
	EOF  bool   `json:"eof,omitempty"`

	Suggestions []WebRootSuggestion `json:"suggestions,omitempty"`
}

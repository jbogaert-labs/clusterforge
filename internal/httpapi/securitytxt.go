package httpapi

import (
	"fmt"
	"net/http"
	"time"
)

// securityTxtContact is where security problems in ClusterForge itself are
// reported: private vulnerability reporting on the project repository, as
// described in SECURITY.md.
const (
	securityTxtContact = "https://github.com/jbogaert-labs/clusterforge/security/advisories/new"
	securityTxtPolicy  = "https://github.com/jbogaert-labs/clusterforge/blob/main/SECURITY.md"
	// securityTxtValid is how far ahead Expires lies. RFC 9116 recommends
	// less than a year; the file is generated on every request, so it never
	// goes stale on an installation that is not updated.
	securityTxtValid = 180 * 24 * time.Hour
)

// securityTxt serves /.well-known/security.txt (RFC 9116), so scanners and
// researchers find where to report a vulnerability in ClusterForge.
func securityTxt(now func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = fmt.Fprintf(w, "# Security problems in ClusterForge itself (server, agent, web interface).\n"+
			"# Problems in software that ClusterForge installs or manages belong upstream.\n"+
			"Contact: %s\nExpires: %s\nPolicy: %s\nPreferred-Languages: en, nl\n",
			securityTxtContact, now().UTC().Add(securityTxtValid).Truncate(time.Second).Format(time.RFC3339), securityTxtPolicy)
	}
}

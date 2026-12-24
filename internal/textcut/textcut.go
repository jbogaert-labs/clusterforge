// Package textcut shortens text for a column in the database. PostgreSQL
// refuses text that is not valid UTF-8, so a cut in the middle of a character
// (an é, a →) loses the whole row.
package textcut

import "strings"

// At gives at most n bytes of s, cut between characters. Bytes that are not
// valid UTF-8 and NUL, which PostgreSQL refuses as well, are left out.
func At(s string, n int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\x00", "")
	if len(s) > n {
		return strings.ToValidUTF8(s[:max(n, 0)], "")
	}
	return s
}

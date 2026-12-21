package templates

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"
)

// gitFetchTags matches a `git fetch` invocation that also fetches tags.
var gitFetchTags = regexp.MustCompile(`\bgit\b[^\n|;&]*\bfetch\b[^\n|;&]*--tags\b`)

// TestGitFetchTagsForced guards against updates that fail when a tag was moved
// upstream. Since Git 2.20, `git fetch --tags` refuses to overwrite an existing
// local tag that now points elsewhere ("would clobber existing tag") and exits
// non-zero, which aborted Apply on every node that still had the old tag.
// Every builtin template that fetches tags must therefore pass --force.
func TestGitFetchTagsForced(t *testing.T) {
	checked := 0
	err := fs.WalkDir(builtinFS, "builtin", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := builtinFS.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "#") || !gitFetchTags.MatchString(line) {
				continue
			}
			checked++
			if !strings.Contains(line, "--force") && !strings.Contains(line, "'+refs/tags/") {
				t.Errorf("%s:%d: git fetch --tags without --force (a moved upstream tag blocks the update): %s",
					path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked == 0 {
		t.Fatal("no `git fetch --tags` found in builtin templates; the pattern is probably stale")
	}
}

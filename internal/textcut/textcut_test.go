package textcut

import (
	"testing"
	"unicode/utf8"
)

func TestAt(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		want string
	}{
		{"kort", 10, "kort"},
		{"abcdef", 3, "abc"},
		{"abé", 3, "ab"},
		{"abé", 4, "abé"},
		{"a→b", 2, "a"},
		{"a\xe9b\x00c", 10, "abc"},
		{"é", 0, ""},
		{"é", -1, ""},
	} {
		if got := At(c.in, c.n); got != c.want || !utf8.ValidString(got) {
			t.Errorf("At(%q, %d) = %q, want %q", c.in, c.n, got, c.want)
		}
	}
}

package npmfill

import (
	"slices"
	"testing"
)

func TestMerge(t *testing.T) {
	npm := []string{"192.0.2.10", "192.0.2.11", "192.0.2.12"}
	for _, c := range []struct {
		name, cur string
		prev      []string
		npm       []string
		want      string
		mine      []string
	}{
		{"empty list gets every NPM address", "", nil, npm, "192.0.2.10,192.0.2.11,192.0.2.12", npm},
		{"only the shared address: nodes are added", "192.0.2.10", nil, npm, "192.0.2.10,192.0.2.11,192.0.2.12", []string{"192.0.2.11", "192.0.2.12"}},
		{"typed entries stay, also a network", "198.51.100.0/24, 192.0.2.11", nil, npm, "198.51.100.0/24,192.0.2.11,192.0.2.10,192.0.2.12", []string{"192.0.2.10", "192.0.2.12"}},
		{"up to date: unchanged, also the spacing", "192.0.2.10, 192.0.2.11, 192.0.2.12", npm, npm, "192.0.2.10, 192.0.2.11, 192.0.2.12", npm},
		{"a node that left is removed", "198.51.100.7,192.0.2.10,192.0.2.11,192.0.2.12", npm, []string{"192.0.2.10", "192.0.2.11"}, "198.51.100.7,192.0.2.10,192.0.2.11", []string{"192.0.2.10", "192.0.2.11"}},
		{"a new address replaces the old one", "192.0.2.10,192.0.2.11", []string{"192.0.2.10", "192.0.2.11"}, []string{"192.0.2.10", "192.0.2.21"}, "192.0.2.10,192.0.2.21", []string{"192.0.2.10", "192.0.2.21"}},
		{"a typed NPM address is never removed", "192.0.2.11", nil, []string{"192.0.2.10"}, "192.0.2.11,192.0.2.10", []string{"192.0.2.10"}},
	} {
		got, mine := Merge(c.cur, c.prev, c.npm)
		if got != c.want || !slices.Equal(mine, c.mine) {
			t.Errorf("%s: %q %v, want %q %v", c.name, got, mine, c.want, c.mine)
		}
	}
}

package selfhost

import "testing"

// A standby is never aligned to an older release than its own.
func TestOlderImage(t *testing.T) {
	const img = "ghcr.io/example/clusterforge-server:"
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{img + "v0.21.0", img + "v0.22.0", true},
		{img + "0.21.0", img + "v0.22.0", true},
		{img + "v0.22.0", img + "v0.21.0", false},
		{img + "v0.22.0", img + "v0.22.0", false},
		{img + "v0.22.0-rc.1", img + "v0.22.0", true},
		{img + "916eb16", img + "v0.22.0", false},
	} {
		if got := olderImage(c.a, c.b); got != c.want {
			t.Errorf("olderImage(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

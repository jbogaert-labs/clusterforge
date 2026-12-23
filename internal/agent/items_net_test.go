package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The link of an interface: its state as the kernel words it, with an
// interface that is gone as notpresent, and its speed in bits per second
// only where the link has one.
func TestItemNetLink(t *testing.T) {
	root := t.TempDir()
	write := func(p, s string) {
		t.Helper()
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("/sys/class/net/eno1/operstate", "up\n")
	write("/sys/class/net/eno1/speed", "1000\n")
	write("/sys/class/net/eno2/operstate", "down\n")
	write("/sys/class/net/ens18/operstate", "up\n")
	write("/sys/class/net/ens18/speed", "-1\n")
	write("/sys/class/net/old/operstate", "up\n")
	write("/sys/class/net/old/speed", "4294967295\n")
	write("/sys/class/net/odd/speed", "fast\n")

	r := &itemReader{root: root}
	get := func(p ...string) (string, error) { return nativeItems["cf.net.link"](context.Background(), r, p) }
	for _, c := range []struct {
		p    []string
		want string
	}{
		{[]string{"eno1"}, "up"},
		{[]string{"eno1", "state"}, "up"},
		{[]string{"eno2", "state"}, "down"},
		{[]string{"gone", "state"}, "notpresent"},
		{[]string{"eno1", "speed"}, "1000000000"},
	} {
		if got, err := get(c.p...); err != nil || got != c.want {
			t.Errorf("%v: %q %v, want %q", c.p, got, err, c.want)
		}
	}
	// No speed is not an error: the item does not apply there.
	for _, p := range [][]string{{"ens18", "speed"}, {"old", "speed"}, {"gone", "speed"}, {"eno2", "speed"}} {
		var na itemNotApplicable
		if got, err := get(p...); got != "" || !errors.As(err, &na) {
			t.Errorf("%v: %q %v, want not applicable", p, got, err)
		}
	}
	// What cannot be read as an interface or a question is an error.
	for _, p := range [][]string{{""}, {"../eno1", "state"}, {"a/b"}, {"eno 1"}, {"."}, {"..", "speed"}, {"averyveryverylongname"}, {"eno1", "duplex"}, {"odd", "speed"}} {
		var na itemNotApplicable
		if got, err := get(p...); err == nil || errors.As(err, &na) {
			t.Errorf("%v: %q %v, want an error", p, got, err)
		}
	}

	// A driver refuses the question about the speed while the link is down.
	for _, e := range []error{syscall.EINVAL, syscall.EOPNOTSUPP} {
		var na itemNotApplicable
		if _, err := linkSpeed("eno2", nil, &fs.PathError{Op: "read", Path: "speed", Err: e}); !errors.As(err, &na) {
			t.Errorf("%v: %v, want not applicable", e, err)
		}
	}
	var na itemNotApplicable
	if _, err := linkSpeed("eno2", nil, &fs.PathError{Op: "read", Path: "speed", Err: syscall.EIO}); err == nil || errors.As(err, &na) {
		t.Errorf("a read error: %v, want an error", err)
	}

	// Without the list of the kernel nothing can be said about any interface.
	bare := &itemReader{root: t.TempDir()}
	if got, err := nativeItems["cf.net.link"](context.Background(), bare, []string{"eno1", "state"}); err == nil {
		t.Errorf("no /sys/class/net: %q, want an error", got)
	}
}

// On a real kernel the loopback interface has a state and no speed.
func TestItemNetLinkKernel(t *testing.T) {
	if _, err := os.Stat("/sys/class/net/lo/operstate"); err != nil {
		t.Skip("no /sys/class/net/lo here")
	}
	r := &itemReader{}
	if got, err := nativeItems["cf.net.link"](context.Background(), r, []string{"lo", "state"}); err != nil || got == "" || got == "notpresent" {
		t.Errorf("state of lo: %q %v", got, err)
	}
	var na itemNotApplicable
	if got, err := nativeItems["cf.net.link"](context.Background(), r, []string{"lo", "speed"}); !errors.As(err, &na) {
		t.Errorf("speed of lo: %q %v, want not applicable", got, err)
	}
}

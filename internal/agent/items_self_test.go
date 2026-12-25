package agent

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestProcAddress(t *testing.T) {
	for in, want := range map[string]string{
		"0100007F:2328":                         "127.0.0.1:9000",
		"0000000000000000FFFF00000100007F:2475": "127.0.0.1:9333",
		"00000000000000000000000001000000:0050": "[::1]:80",
		"B80D0120000000000000000001000000:01BB": "[2001:db8::1]:443",
		"garbage":                               "garbage",
	} {
		if got := procAddress(in); got != want {
			t.Errorf("procAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

// Only the sockets of the process itself count, and a listening one is no
// connection.
func TestAgentConnections(t *testing.T) {
	root := t.TempDir()
	fd, tables := filepath.Join(root, "proc/self/fd"), filepath.Join(root, "proc/self/net")
	for _, d := range []string{fd, tables} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for n, target := range []string{"/dev/null", "socket:[100]", "socket:[101]", "socket:[102]", "socket:[103]", "socket:[104]", "socket:[105]", "socket:[106]"} {
		if err := os.Symlink(target, filepath.Join(fd, strconv.Itoa(n))); err != nil {
			t.Fatal(err)
		}
	}
	const head = "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n"
	line := func(remote, state, inode string) string {
		return "   0: 0100007F:A000 " + remote + " " + state + " 00000000:00000000 00:00000000 00000000     0        0 " + inode + " 1 0000000000000000\n"
	}
	tcp := head + line("00000000:0000", "0A", "100") + line("0100007F:2328", "01", "101") + line("0100007F:2328", "08", "102") +
		line("0100007F:2475", "01", "103") + line("0100007F:2328", "01", "999") + line("0A00000A:10AE", "01", "104") + line("0B00000A:10AE", "01", "105")
	if err := os.WriteFile(filepath.Join(tables, "tcp"), []byte(tcp), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &itemReader{root: root}
	for what, want := range map[string]string{
		"":    "5",
		"top": "127.0.0.1:9000 2×, 10.0.0.10:4270 1×, 10.0.0.11:4270 1×, +1",
	} {
		if got, err := itemAgentConnections(t.Context(), r, []string{what}); err != nil || got != want {
			t.Errorf("%q without IPv6: %q (%v), want %q", what, got, err, want)
		}
	}
	tcp6 := head + line("0000000000000000FFFF00000100007F:2328", "01", "106")
	if err := os.WriteFile(filepath.Join(tables, "tcp6"), []byte(tcp6), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := itemAgentConnections(t.Context(), r, []string{"top"}); err != nil || !strings.HasPrefix(got, "127.0.0.1:9000 3×, ") {
		t.Errorf("with IPv6: %q (%v)", got, err)
	}
	if _, err := itemAgentConnections(t.Context(), r, []string{"sum"}); err == nil {
		t.Error("an unknown question got an answer")
	}
	var na itemNotApplicable
	if _, err := itemAgentConnections(t.Context(), &itemReader{root: t.TempDir()}, nil); !errors.As(err, &na) {
		t.Errorf("without /proc: %v", err)
	}
}

// The real kernel: a connection this process opens is counted.
func TestAgentConnectionsLive(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs /proc")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	held := func() int {
		remotes, err := (&itemReader{}).ownConnections()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, a := range remotes {
			if a == ln.Addr().String() {
				n++
			}
		}
		return n
	}
	if n := held(); n != 0 {
		t.Fatalf("%d connections before the first", n)
	}
	var d net.Dialer
	for range 3 {
		c, err := d.DialContext(context.Background(), "tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
	}
	if n := held(); n != 3 {
		t.Fatalf("%d connections, want 3", n)
	}
}

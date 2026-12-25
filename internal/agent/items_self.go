package agent

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The connections of the agent itself, for the rule that says it keeps too
// many open.

func init() {
	nativeItems["cf.agent.connections"] = itemAgentConnections
}

// agentConnsTop is how many destinations cf.agent.connections[top] names.
const agentConnsTop = 3

// tcpListen is the state of a listening socket in /proc/net/tcp.
const tcpListen = "0A"

// itemAgentConnections counts the TCP connections this process holds:
// cf.agent.connections gives the number and cf.agent.connections[top] the
// addresses with the most of them, such as "127.0.0.1:9000 980×".
func itemAgentConnections(_ context.Context, r *itemReader, p []string) (string, error) {
	what := param(p, 0)
	if what != "" && what != "count" && what != "top" {
		return "", errors.New("onbekende vraag " + strconv.Quote(what) + ": count of top")
	}
	remotes, err := r.ownConnections()
	if err != nil {
		return "", err
	}
	if what != "top" {
		return strconv.Itoa(len(remotes)), nil
	}
	per := map[string]int{}
	for _, a := range remotes {
		per[a]++
	}
	addrs := make([]string, 0, len(per))
	for a := range per {
		addrs = append(addrs, a)
	}
	slices.SortFunc(addrs, func(a, b string) int {
		return cmp.Or(cmp.Compare(per[b], per[a]), cmp.Compare(a, b))
	})
	var out []string
	for _, a := range addrs[:min(len(addrs), agentConnsTop)] {
		out = append(out, a+" "+strconv.Itoa(per[a])+"×")
	}
	if n := len(addrs) - agentConnsTop; n > 0 {
		out = append(out, "+"+strconv.Itoa(n))
	}
	return strings.Join(out, ", "), nil
}

// ownConnections gives the remote address of every TCP connection of this
// process: the sockets among its open files, looked up in the tables of the
// kernel. A listening socket is no connection.
func (r *itemReader) ownConnections() ([]string, error) {
	fds := r.path("/proc/self/fd")
	entries, err := os.ReadDir(fds)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, itemNotApplicable("dit systeem toont de open bestanden van een proces niet (/proc)")
	}
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	for _, e := range entries {
		// A file that closed since the listing is no error.
		link, err := os.Readlink(filepath.Join(fds, e.Name()))
		if err != nil {
			continue
		}
		if s, ok := strings.CutPrefix(link, "socket:["); ok {
			own[strings.TrimSuffix(s, "]")] = true
		}
	}
	var out []string
	for _, table := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile(r.path("/proc/self/net/" + table))
		if errors.Is(err, fs.ErrNotExist) && table == "tcp6" {
			continue // IPv6 is off
		}
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(b)) {
			// sl local remote st queues timer retrnsmt uid timeout inode
			f := strings.Fields(line)
			if len(f) < 10 || f[3] == tcpListen || !own[f[9]] {
				continue
			}
			out = append(out, procAddress(f[2]))
		}
	}
	return out, nil
}

// procAddress reads an address as /proc/net/tcp writes it: 32-bit words in
// the byte order of the machine (little-endian on everything the agent is
// built for), a colon and the port, all in hex.
func procAddress(s string) string {
	host, port, _ := strings.Cut(s, ":")
	b, err := hex.DecodeString(host)
	n, perr := strconv.ParseUint(port, 16, 16)
	if err != nil || perr != nil || len(b)%4 != 0 {
		return s
	}
	for w := range slices.Chunk(b, 4) {
		slices.Reverse(w)
	}
	ip, ok := netip.AddrFromSlice(b)
	if !ok {
		return s
	}
	return net.JoinHostPort(ip.Unmap().String(), strconv.FormatUint(n, 10))
}

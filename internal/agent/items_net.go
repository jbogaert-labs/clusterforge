package agent

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// The link of a network interface as the kernel reports it, for the rules
// "link down" and "lower speed than before".

func init() {
	nativeItems["cf.net.link"] = itemNetLink
}

// speedUnknown is what older kernels give for a link without a known
// speed: -1 read as an unsigned number.
const speedUnknown = 1<<32 - 1

// itemNetLink reads the link of an interface:
// cf.net.link[<interface>,<state|speed>].
//
// state is the operational state of the kernel: up, down, lowerlayerdown,
// dormant, unknown. An interface that is gone gives notpresent, the word
// the kernel has for it: a card that fell off the bus is down as well.
//
// speed is what the link negotiated, in bits per second. An interface
// without a speed has none: a virtual or wireless one, or one whose link
// is down.
func itemNetLink(_ context.Context, r *itemReader, p []string) (string, error) {
	name := param(p, 0)
	if !interfaceName(name) {
		return "", errors.New("geef een interface: cf.net.link[eth0,state]")
	}
	all := r.path("/sys/class/net")
	if _, err := os.Stat(all); err != nil {
		return "", errors.New("de kernel toont zijn netwerkinterfaces niet (/sys/class/net)")
	}
	dir := filepath.Join(all, name)
	switch what := param(p, 1); what {
	case "", "state":
		b, err := os.ReadFile(filepath.Join(dir, "operstate"))
		if errors.Is(err, fs.ErrNotExist) {
			return "notpresent", nil
		}
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	case "speed":
		b, err := os.ReadFile(filepath.Join(dir, "speed"))
		return linkSpeed(name, b, err)
	default:
		return "", errors.New("onbekende vraag " + strconv.Quote(what) + ": state of speed")
	}
}

// linkSpeed turns what the kernel gives for the speed of an interface, in
// megabits per second, into bits per second.
func linkSpeed(name string, b []byte, err error) (string, error) {
	none := itemNotApplicable("de interface " + name + " geeft geen snelheid op: geen link, draadloos of virtueel")
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", itemNotApplicable("de interface " + name + " is er niet")
	case errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.EOPNOTSUPP):
		// The driver refuses the question when the link is down or when
		// the interface has no speed at all.
		return "", none
	case err != nil:
		return "", err
	}
	text := strings.TrimSpace(string(b))
	mbit, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return "", errors.New("onverwachte snelheid: " + text)
	}
	if mbit <= 0 || mbit == speedUnknown {
		return "", none
	}
	return strconv.FormatInt(mbit*1000*1000, 10), nil
}

// interfaceName says whether s can be the name of a network interface: at
// most 15 bytes, no slash and no white space, and not a directory entry
// that means something else.
func interfaceName(s string) bool {
	if s == "" || len(s) > 15 || s == "." || s == ".." {
		return false
	}
	for _, c := range s {
		if c == '/' || c <= ' ' || c == 0x7f {
			return false
		}
	}
	return true
}

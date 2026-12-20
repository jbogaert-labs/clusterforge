package monitor

import (
	"regexp"
	"strings"
	"sync"
)

// SNMP traps: a proxy receives the traps devices send and hands them in as
// text (TrapBatch.SNMP), with the address of the device as source. As in
// Zabbix, the trap goes to every item snmptrap[<regex>] of the host with
// that address whose regular expression matches the text; snmptrap without
// a regex takes every trap, and when nothing matched it goes to
// snmptrap.fallback. Such items have type trap.

const (
	snmpTrapKey      = "snmptrap"
	snmpTrapFallback = "snmptrap.fallback"
	// maxSNMPTraps bounds the traps of one batch.
	maxSNMPTraps = 500
)

var (
	trapRegexMu sync.Mutex
	trapRegexes = map[string]*regexp.Regexp{}
)

// trapRegex compiles (and remembers) the regex of an snmptrap key; nil
// for a regex that does not compile.
func trapRegex(src string) *regexp.Regexp {
	trapRegexMu.Lock()
	defer trapRegexMu.Unlock()
	if re, ok := trapRegexes[src]; ok {
		return re
	}
	re, err := regexp.Compile(src)
	if err != nil {
		re = nil
	}
	if len(trapRegexes) > 1000 {
		trapRegexes = map[string]*regexp.Regexp{}
	}
	trapRegexes[src] = re
	return re
}

// snmpTrapKeys gives the keys of the host's trap items that take the text.
func snmpTrapKeys(hi *hostItems, text string) []string {
	var out []string
	fallback := false
	for key, it := range hi.byKey {
		if it.typ != "trap" {
			continue
		}
		switch {
		case key == snmpTrapFallback:
			fallback = true
		case key == snmpTrapKey:
			out = append(out, key)
		case strings.HasPrefix(key, snmpTrapKey+"["):
			name, params := ParseKey(key)
			if name != snmpTrapKey {
				continue
			}
			if len(params) == 0 || params[0] == "" {
				out = append(out, key)
			} else if re := trapRegex(params[0]); re != nil && re.MatchString(text) {
				out = append(out, key)
			}
		}
	}
	if len(out) == 0 && fallback {
		out = append(out, snmpTrapFallback)
	}
	return out
}

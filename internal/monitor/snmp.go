package monitor

import (
	"strconv"
	"strings"
)

// SNMP items: the proxy reads them (monproxy/snmp.go). The connection
// settings are host macros, so one template fits devices with different
// communities, and the Zabbix migration fills them from the SNMP interface:
//
//	{$CF.SNMP.VERSION}   1, 2c (default) or 3
//	{$CF.SNMP.PORT}      default 161
//	{$SNMP_COMMUNITY}    v1/v2c community, default public
//	{$CF.SNMP.SECNAME}, {$CF.SNMP.SECLEVEL}, {$CF.SNMP.AUTHPROTO},
//	{$CF.SNMP.AUTHPASSPHRASE}, {$CF.SNMP.PRIVPROTO},
//	{$CF.SNMP.PRIVPASSPHRASE}, {$CF.SNMP.CONTEXT}   SNMPv3
//
// Template macros with these names work as defaults.

// snmpTimeout is the timeout of a walk or an old-style discovery, which
// take many requests.
const snmpTimeout = 30

var snmpMacroNames = map[string]string{
	"version": "{$CF.SNMP.VERSION}", "port": "{$CF.SNMP.PORT}", "community": "{$SNMP_COMMUNITY}",
	"secname": "{$CF.SNMP.SECNAME}", "seclevel": "{$CF.SNMP.SECLEVEL}", "authproto": "{$CF.SNMP.AUTHPROTO}",
	"authpass": "{$CF.SNMP.AUTHPASSPHRASE}", "privproto": "{$CF.SNMP.PRIVPROTO}", "privpass": "{$CF.SNMP.PRIVPASSPHRASE}",
	"context": "{$CF.SNMP.CONTEXT}",
}

// withSNMP adds the connection settings of the host to the parameters of
// an SNMP item or rule.
func (cfg *engConfig) withSNMP(h *engHost, params map[string]any) map[string]any {
	out := make(map[string]any, len(params)+1)
	for k, v := range params {
		out[k] = v
	}
	conf := map[string]any{}
	for k, m := range snmpMacroNames {
		if v, ok := cfg.macro(h, m, ""); ok && v != "" {
			conf[k] = v
		}
	}
	out["snmp"] = conf
	return out
}

// snmpLong says whether an SNMP OID walks (and needs the long timeout).
func snmpLong(params map[string]any) bool {
	oid, _ := params["snmp_oid"].(string)
	oid = strings.TrimSpace(oid)
	return strings.HasPrefix(oid, "walk[") || strings.HasPrefix(oid, "discovery[")
}

// --- SNMP walk preprocessing -----------------------------------------------------

// walkEntry is one line of a walk: ".1.3.6.1.2.1.2.2.1.2.1 = STRING: "lo"".
type walkEntry struct {
	oid, typ, value string
}

// parseWalk reads the lines of a walk; a quoted value may span lines.
func parseWalk(v string) []walkEntry {
	var out []walkEntry
	lines := strings.Split(strings.ReplaceAll(v, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		eq := strings.Index(l, " = ")
		if eq < 0 || !strings.HasPrefix(strings.TrimSpace(l), ".") && !strings.HasPrefix(strings.TrimSpace(l), "1") {
			continue
		}
		e := walkEntry{oid: strings.TrimSpace(l[:eq])}
		if !strings.HasPrefix(e.oid, ".") {
			e.oid = "." + e.oid
		}
		rest := l[eq+3:]
		if c := strings.Index(rest, ": "); c >= 0 {
			e.typ, rest = rest[:c], rest[c+2:]
		} else if strings.HasSuffix(rest, ":") {
			e.typ, rest = strings.TrimSuffix(rest, ":"), ""
		}
		if strings.HasPrefix(rest, `"`) {
			// A string until the closing quote, maybe on a later line.
			val := rest
			for !closedQuote(val) && i+1 < len(lines) {
				i++
				val += "\n" + lines[i]
			}
			if u, err := unquoteWalk(val); err == nil {
				rest = u
			}
		}
		if e.typ == "Timeticks" {
			if a, b := strings.Index(rest, "("), strings.Index(rest, ")"); a >= 0 && b > a {
				rest = rest[a+1 : b]
			}
		}
		e.value = rest
		out = append(out, e)
	}
	return out
}

func closedQuote(s string) bool {
	if len(s) < 2 || !strings.HasSuffix(s, `"`) {
		return false
	}
	n := 0
	for i := len(s) - 2; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 0
}

func unquoteWalk(s string) (string, error) {
	if !closedQuote(s) {
		return s, nil
	}
	inner := s[1 : len(s)-1]
	return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(inner), nil
}

// snmpFormat applies the format of the SNMP steps: 0 unchanged, 1 UTF-8
// from Hex-STRING, 2 MAC from Hex-STRING, 3 integer from BITS.
func snmpFormat(v, format string) (string, error) {
	hexBytes := func() ([]byte, error) {
		var out []byte
		for _, f := range strings.Fields(v) {
			if len(f) != 2 {
				return nil, invalid("%q is geen Hex-STRING", v)
			}
			b, err := strconvParseHex(f)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		}
		return out, nil
	}
	switch strings.TrimSpace(format) {
	case "", "0":
		return v, nil
	case "1":
		b, err := hexBytes()
		if err != nil {
			return "", err
		}
		return strings.TrimRight(string(b), "\x00"), nil
	case "2":
		b, err := hexBytes()
		if err != nil {
			return "", err
		}
		parts := make([]string, len(b))
		for i, x := range b {
			parts[i] = strings.ToUpper(hexByte(x))
		}
		return strings.Join(parts, ":"), nil
	case "3":
		b, err := hexBytes()
		if err != nil {
			return "", err
		}
		// BITS: the first 8 bytes, the first byte lowest.
		var n uint64
		for i := min(len(b), 8) - 1; i >= 0; i-- {
			n = n<<8 | uint64(b[i])
		}
		return formatUint(n), nil
	}
	return "", invalid("onbekend SNMP-formaat %q", format)
}

// snmpWalkValue picks the value of one OID out of a walk.
func snmpWalkValue(v, oid, format string) (string, error) {
	oid = strings.TrimSpace(oid)
	if !strings.HasPrefix(oid, ".") {
		oid = "." + oid
	}
	for _, e := range parseWalk(v) {
		if e.oid == oid {
			return snmpFormat(e.value, format)
		}
	}
	return "", invalid("OID %s staat niet in de walk", oid)
}

// snmpWalkToJSON turns a walk into discovery rows: params are triples of
// macro, OID prefix and format; the rows are keyed by the index after the
// prefix, in {#SNMPINDEX}.
func snmpWalkToJSON(v string, params []string) (string, error) {
	if len(params) == 0 || len(params)%3 != 0 {
		return "", invalid("SNMP_WALK_TO_JSON verwacht macro, OID en formaat per kolom")
	}
	entries := parseWalk(v)
	rows := map[string]map[string]string{}
	var order []string
	for i := 0; i < len(params); i += 3 {
		macro, prefix, format := params[i], strings.TrimSpace(params[i+1]), params[i+2]
		if !strings.HasPrefix(prefix, ".") {
			prefix = "." + prefix
		}
		for _, e := range entries {
			if !strings.HasPrefix(e.oid, prefix+".") {
				continue
			}
			idx := strings.TrimPrefix(e.oid, prefix+".")
			val, err := snmpFormat(e.value, format)
			if err != nil {
				return "", err
			}
			r, ok := rows[idx]
			if !ok {
				r = map[string]string{"{#SNMPINDEX}": idx}
				rows[idx] = r
				order = append(order, idx)
			}
			r[macro] = val
		}
	}
	out := make([]map[string]string, 0, len(order))
	for _, idx := range order {
		out = append(out, rows[idx])
	}
	return string(js(out)), nil
}

func strconvParseHex(s string) (byte, error) {
	n, err := strconv.ParseUint(s, 16, 8)
	if err != nil {
		return 0, invalid("%q is geen hexadecimale byte", s)
	}
	return byte(n), nil
}

func hexByte(b byte) string { return strconv.FormatUint(uint64(b)|0x100, 16)[1:] }

func formatUint(n uint64) string { return strconv.FormatUint(n, 10) }

// ipmiMacroNames are the host macros an IPMI item reads its connection
// from.
var ipmiMacroNames = map[string]string{
	"user": "{$IPMI.USER}", "password": "{$IPMI.PASSWORD}", "port": "{$IPMI.PORT}",
	"interface": "{$IPMI.INTERFACE}", "privilege": "{$IPMI.PRIVILEGE}", "address": "{$IPMI.ADDRESS}",
}

// withIPMI adds the BMC settings of the host to the parameters of an IPMI
// item or rule.
func (cfg *engConfig) withIPMI(h *engHost, params map[string]any) map[string]any {
	out := make(map[string]any, len(params)+1)
	for k, v := range params {
		out[k] = v
	}
	conf := map[string]any{}
	for k, m := range ipmiMacroNames {
		if v, ok := cfg.macro(h, m, ""); ok && v != "" {
			conf[k] = v
		}
	}
	out["ipmi"] = conf
	return out
}

// withJMX adds the Jolokia URL of the host ({$JMX.JOLOKIA.URL}) to the
// parameters of a JMX item or rule.
func (cfg *engConfig) withJMX(h *engHost, params map[string]any) map[string]any {
	out := make(map[string]any, len(params)+1)
	for k, v := range params {
		out[k] = v
	}
	if v, ok := cfg.macro(h, "{$JMX.JOLOKIA.URL}", ""); ok && v != "" {
		out["jolokia_url"] = v
	}
	return out
}

// withVMware adds the certificate thumbprint of the vCenter
// ({$VMWARE.THUMBPRINT}) to the parameters of a VMware check.
func (cfg *engConfig) withVMware(h *engHost, params map[string]any) map[string]any {
	out := make(map[string]any, len(params)+1)
	for k, v := range params {
		out[k] = v
	}
	if v, ok := cfg.macro(h, "{$VMWARE.THUMBPRINT}", ""); ok && v != "" {
		out["thumbprint"] = v
	}
	return out
}

package monproxy

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gosnmp/gosnmp"

	"github.com/Jonasz1996/clusterforge/internal/monitor"
)

// SNMP items (generic, any device): the proxy reads the OID of an item
// the way Zabbix 6.4+ does:
//
//   - a numeric OID, or get[OID]: one value;
//   - walk[OID,OID,...]: every value below the OIDs, one per line as
//     "OID = TYPE: value", for the SNMP walk preprocessing steps;
//   - discovery[{#MACRO},OID,...]: the low-level discovery of Zabbix
//     before 6.4, as JSON with {#SNMPINDEX}.
//
// The connection (version, community, v3 security) comes with the request
// from the host macros; see monitor.SNMPParams. MIB names are not
// resolved: use numeric OIDs.

var numericOID = regexp.MustCompile(`^\.?\d+(\.\d+)*$`)

// maxWalkValues bounds a walk.
const maxWalkValues = 10000

func snmpCheck(ctx context.Context, req monitor.CheckRequest, to time.Duration) (string, error) {
	oid, _ := req.Params["snmp_oid"].(string)
	oid = strings.TrimSpace(oid)
	if oid == "" {
		return "", errors.New("geen SNMP-OID bij dit item")
	}
	conf, _ := req.Params["snmp"].(map[string]any)
	// to is the whole check; one request waits at most 5 s.
	g, err := snmpClient(conf, req.Address, min(to, 5*time.Second))
	if err != nil {
		return "", err
	}
	if err := g.Connect(); err != nil {
		return "", fmt.Errorf("SNMP: %w", err)
	}
	defer func() { _ = g.Conn.Close() }()
	go func() {
		<-ctx.Done()
		_ = g.Conn.Close()
	}()

	name, params := monitor.ParseKey(oid)
	switch {
	case numericOID.MatchString(oid):
		return snmpGet(g, oid)
	case name == "get" && len(params) == 1:
		return snmpGet(g, params[0])
	case name == "walk" && len(params) > 0:
		var b strings.Builder
		n := 0
		for _, o := range params {
			if err := walkOID(g, o, func(pdu gosnmp.SnmpPDU) error {
				if n++; n > maxWalkValues {
					return fmt.Errorf("meer dan %d waarden", maxWalkValues)
				}
				b.WriteString(walkLine(pdu))
				b.WriteByte('\n')
				return nil
			}); err != nil {
				return "", err
			}
		}
		return strings.TrimSuffix(b.String(), "\n"), nil
	case name == "discovery" && len(params) >= 2 && len(params)%2 == 0:
		return snmpDiscovery(g, params)
	}
	return "", fmt.Errorf("SNMP-OID %q niet ondersteund: gebruik een numerieke OID, get[OID], walk[OID,...] of discovery[{#MACRO},OID,...]", oid)
}

// snmpClient builds the connection from the settings the server sends.
func snmpClient(conf map[string]any, address string, to time.Duration) (*gosnmp.GoSNMP, error) {
	str := func(k string) string { v, _ := conf[k].(string); return strings.TrimSpace(v) }
	if address == "" {
		return nil, errors.New("geen adres")
	}
	port := uint16(161)
	if p := str("port"); p != "" {
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return nil, fmt.Errorf("ongeldige SNMP-poort %q", p)
		}
		port = uint16(n)
	}
	g := &gosnmp.GoSNMP{Target: address, Port: port, Timeout: to, Retries: 1, MaxRepetitions: 20, MaxOids: gosnmp.MaxOids}
	switch str("version") {
	case "", "2", "2c":
		g.Version = gosnmp.Version2c
	case "1":
		g.Version = gosnmp.Version1
	case "3":
		g.Version = gosnmp.Version3
	default:
		return nil, fmt.Errorf("onbekende SNMP-versie %q (1, 2c of 3)", str("version"))
	}
	if g.Version != gosnmp.Version3 {
		g.Community = str("community")
		if g.Community == "" {
			g.Community = "public"
		}
		return g, nil
	}
	usm := &gosnmp.UsmSecurityParameters{UserName: str("secname"),
		AuthenticationPassphrase: str("authpass"), PrivacyPassphrase: str("privpass")}
	if usm.UserName == "" {
		return nil, errors.New("SNMPv3 heeft een gebruikersnaam nodig ({$CF.SNMP.SECNAME})")
	}
	var ok bool
	if usm.AuthenticationProtocol, ok = map[string]gosnmp.SnmpV3AuthProtocol{"": gosnmp.SHA, "MD5": gosnmp.MD5, "SHA": gosnmp.SHA,
		"SHA1": gosnmp.SHA, "SHA224": gosnmp.SHA224, "SHA256": gosnmp.SHA256, "SHA384": gosnmp.SHA384, "SHA512": gosnmp.SHA512,
	}[strings.ToUpper(str("authproto"))]; !ok {
		return nil, fmt.Errorf("onbekend SNMPv3-authenticatieprotocol %q", str("authproto"))
	}
	if usm.PrivacyProtocol, ok = map[string]gosnmp.SnmpV3PrivProtocol{"": gosnmp.AES, "DES": gosnmp.DES, "AES": gosnmp.AES,
		"AES128": gosnmp.AES, "AES192": gosnmp.AES192, "AES256": gosnmp.AES256, "AES192C": gosnmp.AES192C, "AES256C": gosnmp.AES256C,
	}[strings.ToUpper(str("privproto"))]; !ok {
		return nil, fmt.Errorf("onbekend SNMPv3-privacyprotocol %q", str("privproto"))
	}
	flags := map[string]gosnmp.SnmpV3MsgFlags{"noauthnopriv": gosnmp.NoAuthNoPriv, "authnopriv": gosnmp.AuthNoPriv, "authpriv": gosnmp.AuthPriv}
	level := strings.ToLower(str("seclevel"))
	if level == "" {
		level = "noauthnopriv"
		if usm.AuthenticationPassphrase != "" {
			level = "authnopriv"
			if usm.PrivacyPassphrase != "" {
				level = "authpriv"
			}
		}
	}
	if g.MsgFlags, ok = flags[level]; !ok {
		return nil, fmt.Errorf("onbekend SNMPv3-niveau %q (noAuthNoPriv, authNoPriv, authPriv)", str("seclevel"))
	}
	if g.MsgFlags == gosnmp.NoAuthNoPriv {
		usm.AuthenticationProtocol, usm.PrivacyProtocol = gosnmp.NoAuth, gosnmp.NoPriv
	} else if g.MsgFlags == gosnmp.AuthNoPriv {
		usm.PrivacyProtocol = gosnmp.NoPriv
	}
	g.SecurityModel, g.SecurityParameters, g.ContextName = gosnmp.UserSecurityModel, usm, str("context")
	return g, nil
}

func normOID(o string) (string, error) {
	o = strings.TrimSpace(o)
	if !numericOID.MatchString(o) {
		return "", fmt.Errorf("OID %q is niet numeriek (MIB-namen worden niet opgezocht)", o)
	}
	if !strings.HasPrefix(o, ".") {
		o = "." + o
	}
	return o, nil
}

func snmpGet(g *gosnmp.GoSNMP, oid string) (string, error) {
	o, err := normOID(oid)
	if err != nil {
		return "", err
	}
	res, err := g.Get([]string{o})
	if err != nil {
		return "", fmt.Errorf("SNMP: %w", err)
	}
	if len(res.Variables) != 1 {
		return "", errors.New("SNMP: geen antwoord")
	}
	pdu := res.Variables[0]
	switch pdu.Type {
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView, gosnmp.Null:
		return "", fmt.Errorf("SNMP: geen waarde voor %s", o)
	}
	return pduValue(pdu), nil
}

func walkOID(g *gosnmp.GoSNMP, oid string, fn func(gosnmp.SnmpPDU) error) error {
	o, err := normOID(oid)
	if err != nil {
		return err
	}
	walk := g.BulkWalk
	if g.Version == gosnmp.Version1 {
		walk = g.Walk
	}
	if err := walk(o, func(pdu gosnmp.SnmpPDU) error { return fn(pdu) }); err != nil {
		if strings.HasPrefix(err.Error(), "meer dan") {
			return err
		}
		return fmt.Errorf("SNMP-walk %s: %w", o, err)
	}
	return nil
}

// pduValue is the plain value, as Zabbix stores a get.
func pduValue(pdu gosnmp.SnmpPDU) string {
	switch pdu.Type {
	case gosnmp.OctetString:
		b, _ := pdu.Value.([]byte)
		if printable(b) {
			return string(b)
		}
		return hexString(b)
	case gosnmp.ObjectIdentifier, gosnmp.IPAddress:
		return fmt.Sprint(pdu.Value)
	case gosnmp.Counter64:
		return gosnmp.ToBigInt(pdu.Value).String()
	case gosnmp.Integer, gosnmp.Counter32, gosnmp.Gauge32, gosnmp.TimeTicks, gosnmp.Uinteger32:
		return gosnmp.ToBigInt(pdu.Value).String()
	case gosnmp.OpaqueFloat:
		return strconv.FormatFloat(float64(pdu.Value.(float32)), 'f', -1, 32)
	case gosnmp.OpaqueDouble:
		return strconv.FormatFloat(pdu.Value.(float64), 'f', -1, 64)
	}
	return fmt.Sprint(pdu.Value)
}

// walkLine is one line of a walk in the net-snmp form that the Zabbix
// walk preprocessing reads.
func walkLine(pdu gosnmp.SnmpPDU) string {
	name := pdu.Name
	if !strings.HasPrefix(name, ".") {
		name = "." + name
	}
	var typ, val string
	switch pdu.Type {
	case gosnmp.OctetString:
		b, _ := pdu.Value.([]byte)
		if printable(b) {
			typ, val = "STRING", strconv.Quote(string(b))
		} else {
			typ, val = "Hex-STRING", hexString(b)
		}
	case gosnmp.Integer:
		typ, val = "INTEGER", pduValue(pdu)
	case gosnmp.Counter32:
		typ, val = "Counter32", pduValue(pdu)
	case gosnmp.Counter64:
		typ, val = "Counter64", pduValue(pdu)
	case gosnmp.Gauge32, gosnmp.Uinteger32:
		typ, val = "Gauge32", pduValue(pdu)
	case gosnmp.TimeTicks:
		typ, val = "Timeticks", "("+pduValue(pdu)+")"
	case gosnmp.ObjectIdentifier:
		typ, val = "OID", pduValue(pdu)
	case gosnmp.IPAddress:
		typ, val = "IpAddress", pduValue(pdu)
	default:
		typ, val = "STRING", strconv.Quote(pduValue(pdu))
	}
	return name + " = " + typ + ": " + val
}

func printable(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r < 0x20 && r != '\n' && r != '\r' && r != '\t' {
			return false
		}
	}
	return true
}

func hexString(b []byte) string {
	h := strings.ToUpper(hex.EncodeToString(b))
	var parts []string
	for i := 0; i+2 <= len(h); i += 2 {
		parts = append(parts, h[i:i+2])
	}
	return strings.Join(parts, " ")
}

// snmpDiscovery is the old discovery[{#MACRO},OID,...]: one row per index
// below the first OID, with the value under each macro.
func snmpDiscovery(g *gosnmp.GoSNMP, params []string) (string, error) {
	type col struct{ macro, oid string }
	var cols []col
	for i := 0; i < len(params); i += 2 {
		o, err := normOID(params[i+1])
		if err != nil {
			return "", err
		}
		cols = append(cols, col{params[i], o})
	}
	rows := map[string]map[string]string{}
	var order []string
	for ci, c := range cols {
		err := walkOID(g, c.oid, func(pdu gosnmp.SnmpPDU) error {
			name := pdu.Name
			if !strings.HasPrefix(name, ".") {
				name = "." + name
			}
			idx := strings.TrimPrefix(strings.TrimPrefix(name, c.oid), ".")
			if idx == "" {
				return nil
			}
			r, ok := rows[idx]
			if !ok {
				if ci > 0 {
					return nil // only the indexes of the first OID
				}
				if len(order) >= maxWalkValues {
					return fmt.Errorf("meer dan %d waarden", maxWalkValues)
				}
				r = map[string]string{"{#SNMPINDEX}": idx}
				rows[idx] = r
				order = append(order, idx)
			}
			r[c.macro] = pduValue(pdu)
			return nil
		})
		if err != nil {
			return "", err
		}
	}
	out := make([]map[string]string, 0, len(order))
	for _, idx := range order {
		out = append(out, rows[idx])
	}
	b, err := json.Marshal(out)
	return string(b), err
}

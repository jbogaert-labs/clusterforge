package monitor

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/dop251/goja"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// What the import checks before it writes (zbximport.go). An item with a
// preprocessing step the engine cannot run would fail at every measurement,
// so it is left out with the reason. An item the engine can run but that
// ClusterForge has no way to measure is imported and listed as unread.

// itemStepTypes are the preprocessing steps the engine runs on the value of
// an item: those of stepValue, and CHECK_NOT_SUPPORTED, which preprocess
// handles itself.
var itemStepTypes = map[string]bool{
	"MULTIPLIER": true, "RTRIM": true, "LTRIM": true, "TRIM": true, "STR_REPLACE": true, "REGEX": true,
	"BOOL_TO_DECIMAL": true, "OCTAL_TO_DECIMAL": true, "HEX_TO_DECIMAL": true, "JSONPATH": true, "IN_RANGE": true,
	"MATCHES_REGEX": true, "NOT_MATCHES_REGEX": true, "CHECK_JSON_ERROR": true, "CHECK_REGEX_ERROR": true,
	"SIMPLE_CHANGE": true, "CHANGE_PER_SECOND": true, "DISCARD_UNCHANGED": true, "DISCARD_UNCHANGED_HEARTBEAT": true,
	"JAVASCRIPT": true, "PROMETHEUS_PATTERN": true, "PROMETHEUS_TO_JSON": true, "CSV_TO_JSON": true,
	"SNMP_WALK_VALUE": true, "SNMP_WALK_TO_JSON": true, "SNMP_GET_VALUE": true, "CHECK_NOT_SUPPORTED": true,
}

// ruleStep says whether lldPreprocess runs a step for a discovery rule.
func ruleStep(typ string) bool {
	switch typ {
	case "JSONPATH", "DISCARD_UNCHANGED_HEARTBEAT", "DISCARD_UNCHANGED", "STR_REPLACE", "TRIM", "REGEX", "CHECK_NOT_SUPPORTED":
		return true
	}
	_, ok := preprocessors[typ]
	return ok
}

// neutral puts a plain 1 where a user macro or an LLD macro stands, so a
// parameter can be checked before the macros have a value. A 1 is valid as
// a number, inside quotes and in a regular expression.
func neutral(s string) string {
	return lldMacro.ReplaceAllString(userMacro.ReplaceAllString(s, "1"), "1")
}

// stepsProblem says why the engine could never run the preprocessing of an
// item, or of a discovery rule, or "" when it can: a step it does not
// have, a JSONPath or a regular expression it cannot read, or JavaScript
// that does not compile or needs something the JavaScript of ClusterForge
// does not have.
func stepsProblem(steps []Step, rule bool) string {
	for i, st := range steps {
		known := itemStepTypes[st.Type]
		if rule {
			known = ruleStep(st.Type)
		}
		if !known {
			return fmt.Sprintf("voorbewerking stap %d: %s wordt niet ondersteund", i+1, st.Type)
		}
		p := neutral(p0(st, 0))
		why := ""
		switch st.Type {
		case "JSONPATH", "CHECK_JSON_ERROR":
			if _, err := compileJSONPath(p); err != nil {
				why = err.Error()
			}
		case "REGEX", "MATCHES_REGEX", "NOT_MATCHES_REGEX", "CHECK_REGEX_ERROR":
			if _, err := regexp.Compile(p); err != nil {
				why = fmt.Sprintf("reguliere expressie %q leest ClusterForge niet", p0(st, 0))
			}
		case "JAVASCRIPT":
			if _, err := goja.Compile("", "(function (value) {\n"+p+"\n})", false); err != nil {
				why = "het script is geen geldige JavaScript"
			} else if name := jsUnavailable(p); name != "" {
				why = fmt.Sprintf("het script gebruikt %s, dat de JavaScript van ClusterForge niet heeft", name)
			}
		}
		if why != "" {
			return fmt.Sprintf("voorbewerking stap %d (%s): %s", i+1, st.Type, why)
		}
	}
	return ""
}

// jsGlobals are what Zabbix adds to JavaScript and ClusterForge does not
// have. Preprocessing runs inside the server and gets no network access.
var jsGlobals = []string{"CurlHttpRequest", "HttpRequest", "XML", "atob", "btoa", "md5", "sha256", "hmac", "sign"}

var jsGlobalUse = map[string]*regexp.Regexp{}

func init() {
	for _, g := range jsGlobals {
		use := `\s*\(`
		if g == "XML" {
			use = `\s*\.`
		}
		// Not a member of something else (Math.sign) and not part of a
		// longer name.
		jsGlobalUse[g] = regexp.MustCompile(`(^|[^.\w$])` + g + use)
	}
}

// jsUnavailable gives the first of jsGlobals that a script uses and does
// not define itself, or "".
func jsUnavailable(script string) string {
	for _, g := range jsGlobals {
		if !jsGlobalUse[g].MatchString(script) {
			continue
		}
		if strings.Contains(script, "function "+g) || strings.Contains(script, "var "+g) {
			continue
		}
		return g
	}
	if strings.Contains(script, "Zabbix.sleep") {
		return "Zabbix.sleep"
	}
	return ""
}

// agentNativeKeys are the keys the ClusterForge agent answers itself
// (nativeItems in internal/agent; a test keeps the two the same). Any other
// agent key only has a value on a node with a UserParameter for it.
var agentNativeKeys = map[string]bool{}

func init() {
	for _, k := range strings.Fields(`agent.hostname agent.ping agent.version cf.agent.connections cf.docker.answers
		cf.docker.container cf.docker.container.discovery cf.docker.health cf.etcd cf.file.age cf.gpu cf.gpu.discovery
		cf.http.local cf.http.local.body cf.http.local.time cf.http.vip cf.keepalived.state cf.net.link
		cf.packages.installed cf.patroni cf.pool cf.pool.discovery cf.pool.zfs cf.postgresql cf.seaweed.roundtrip
		cf.unit.age kernel.maxfiles kernel.maxproc kernel.openfiles net.dns net.dns.perf net.dns.record
		net.if.discovery net.tcp.listen net.tcp.port net.udp.listen net.udp.service net.udp.service.perf proc.num
		system.boottime system.cpu.discovery system.cpu.intr system.cpu.switches system.hostname system.localtime
		system.sw.arch system.sw.os system.sw.packages.get system.uname system.uptime system.users.num
		systemd.unit.discovery systemd.unit.info vfs.dev.discovery vfs.file.cksum vfs.file.contents vfs.file.exists
		vfs.file.regexp vfs.file.size vfs.file.time vfs.fs.discovery vfs.fs.get`) {
		agentNativeKeys[k] = true
	}
}

// unreadReason says why ClusterForge has no way to measure an item of an
// imported template itself, or "". The item is imported all the same: it
// keeps its place in the template and stays without a value.
func unreadReason(in ItemInput) string {
	name, _ := ParseKey(in.Key)
	switch in.Type {
	case "agent":
		if isBuiltin(in.Type, in.Key) || agentNativeKeys[name] || name == protocol.ScriptItemKey {
			return ""
		}
		return "de ClusterForge-agent kent deze sleutel niet; hij werkt alleen op een node met een UserParameter ervoor"
	case "script":
		if _, ok := pveAPIKeys[name]; ok {
			return ""
		}
		return "scriptitems (JavaScript) voert ClusterForge niet uit"
	case "log":
		return "logitems van de Zabbix-agent leest ClusterForge niet; een logregel telt wel regels in opgeslagen logs"
	case "http":
		if _, ok := pveAPIKeys[name]; ok {
			return ""
		}
		// Basic, Digest and NTLM the proxy does itself.
		if auth, _ := in.Params["authtype"].(string); strings.EqualFold(auth, "KERBEROS") {
			return fmt.Sprintf("het HTTP-item meldt zich aan (%s) en dat doet de proxy niet", strings.ToUpper(auth))
		}
		if file, _ := in.Params["ssl_cert_file"].(string); file != "" {
			return "het HTTP-item meldt zich aan met een clientcertificaat uit een map van de Zabbix-server"
		}
	}
	return ""
}

// unreadItems lists the items of items that ClusterForge cannot measure
// itself, with why: the ones unreadReason names, and the dependent items
// below them. more are the reasons of the items a prototype may depend on
// outside its rule.
func unreadItems(items []ItemInput, more map[string]string) map[string]string {
	out := map[string]string{}
	for _, in := range items {
		if why := unreadReason(in); why != "" {
			out[in.Key] = why
		}
	}
	for changed := true; changed; {
		changed = false
		for _, in := range items {
			if in.MasterKey == "" || out[in.Key] != "" {
				continue
			}
			if out[in.MasterKey] != "" || more[in.MasterKey] != "" {
				out[in.Key] = fmt.Sprintf("het master-item %s wordt niet gemeten", in.MasterKey)
				changed = true
			}
		}
	}
	return out
}

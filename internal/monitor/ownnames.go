package monitor

import (
	"strings"

	"go.yaml.in/yaml/v3"
)

// ownNameReplacer turns product names in imported templates into the
// ClusterForge wording: what Zabbix calls the "Zabbix agent" is the
// agent here, and its server and proxy are the monitoring server and proxy.
// Item keys are lower case (zabbix[...], agent.ping) and stay as they are.
var ownNameReplacer = strings.NewReplacer(
	"Zabbix agent", "agent",
	"Zabbix server", "monitoring server",
	"Zabbix proxy", "monitoring proxy",
)

// ownNames applies ownNameReplacer. It runs over a whole export, so names,
// expressions (/template/key) and trigger dependencies change together.
func ownNames(s string) string { return ownNameReplacer.Replace(s) }

// ownNamesNode applies ownNames to every scalar of a parsed export. Working
// on the parsed values, not the text, also catches names that YAML folded
// over two lines.
func ownNamesNode(n *yaml.Node) {
	if n.Kind == yaml.ScalarNode {
		n.Value = ownNames(n.Value)
	}
	for _, c := range n.Content {
		ownNamesNode(c)
	}
}

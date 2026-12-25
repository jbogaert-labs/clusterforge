package monitor

// The agent watches the node; these watch the agent. It asks local
// services many small questions, and a connection it forgets to close stays
// open on the side of that service as well, which can run out of open files
// long before the agent does.

const (
	agentConnsKey    = "cf.agent.connections"
	agentConnsTopKey = "cf.agent.connections[top]"
)

func agentMacros() []Macro {
	return []Macro{
		m("{$AGENT.CONNECTIONS.MAX}", "100", "Verbindingen die de agent zelf open mag hebben, 5 minuten lang"),
	}
}

// agentConnsTrigger alerts on an agent that keeps many connections open.
// tpl is the template the rule is part of.
func agentConnsTrigger(tpl string) TriggerInput {
	k := "/" + tpl + "/" + agentConnsKey
	return trig("Agent heeft veel verbindingen open",
		"min("+k+",5m)>{$AGENT.CONNECTIONS.MAX} and count("+k+",5m)>=3 and info("+k+") and info(/"+tpl+"/"+agentConnsTopKey+")", 3,
		"De ClusterForge-agent op de node heeft al 5 minuten veel meer verbindingen open dan hij nodig heeft. De melding noemt waarheen. De dienst aan de andere kant houdt ze ook open en kan daardoor vastlopen op zijn limiet voor open bestanden. Herstart de agent (systemctl restart cf-agent): dat sluit ze meteen. Werk hem daarna bij.",
		"Agent meldt zich niet")
}

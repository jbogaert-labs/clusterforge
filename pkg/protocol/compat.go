package protocol

import (
	"fmt"
	"strconv"
	"strings"
)

// Compatibiliteit (bundel client-apps 14/12): de server weigert een agent
// onder MinSupported met de melding "update agent". Vanaf SelfUpgradeSince
// werkt de server een agent zelf bij vanuit de webinterface; een oudere
// moet één keer met de hand (agent.sh --upgrade), dus die eerst.

// MinSupported is het laagste agentprotocol dat de server aanvaardt. Met
// CF_AGENT_MIN_PROTOCOL kan het hoger (tot Version), nooit lager.
const MinSupported = SelfUpgradeSince

// MinProtocol leest CF_AGENT_MIN_PROTOCOL: leeg of ongeldig geeft
// MinSupported, en het resultaat ligt altijd tussen MinSupported en Version.
func MinProtocol(env string) int {
	n, err := strconv.Atoi(strings.TrimSpace(env))
	if err != nil || n < MinSupported {
		return MinSupported
	}
	return min(n, Version)
}

// TooOldCode is de foutcode bij een te oude agent.
const TooOldCode = "agent_too_old"

// TooOldMessage is de melding voor een agent op protocol have als de
// server minstens want vraagt.
func TooOldMessage(have, want int) string {
	return fmt.Sprintf("update agent: deze cf-agent spreekt protocol %d, deze ClusterForge vraagt minstens %d. "+
		"Werk hem bij met: curl -fsSL <server>/install/agent.sh | sudo sh -s -- --server <server> --upgrade "+
		"(zie docs: Compatibiliteit agent en server)", have, want)
}

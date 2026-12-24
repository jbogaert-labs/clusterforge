package kube

import (
	"strings"

	"go.yaml.in/yaml/v3"
)

// adminOnly staat in de YAML voor wie alleen leest, op de plaats van wat
// een beheerder daar ziet.
const adminOnly = "(alleen voor beheerders)"

// ForViewer is het object voor wie alleen leest. Die ziet wat de rol view
// van Kubernetes toont: alles wat Kubernetes zelf kent, zonder de waarden
// van Secrets. Van een geïnstalleerde soort (een CRD) toont view niets, want
// Kubernetes weet niet of er een wachtwoord in staat, zoals in de values van
// een HelmChart. Daarvan blijven hier de metadata over, naast de condities
// en de events.
func (d ObjectDetail) ForViewer() ObjectDetail {
	if ownGroup(d.Ref.Group) {
		return d
	}
	d = d.withoutCopies()
	d.YAML = editYAML(d.YAML, func(obj *yaml.Node) {
		for i := 0; i+1 < len(obj.Content); i += 2 {
			switch obj.Content[i].Value {
			case "apiVersion", "kind", "metadata":
			default:
				obj.Content[i+1] = str(adminOnly)
			}
		}
	})
	return d
}

// ownGroup zegt of een groep van Kubernetes zelf is: de kern, een naam
// zonder punt zoals apps, of een onder k8s.io. Een geïnstalleerde soort heeft
// altijd een groep met een punt; k8s.io is voor wat het project van
// Kubernetes goedkeurde.
func ownGroup(group string) bool {
	return !strings.Contains(group, ".") || strings.HasSuffix(group, ".k8s.io")
}

package kube

import (
	"maps"

	"go.yaml.in/yaml/v3"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// withoutCopies haalt uit de annotaties de kopieën van het object zelf.
func (d ObjectDetail) withoutCopies() ObjectDetail {
	d.Meta.Annotations = maps.Clone(d.Meta.Annotations)
	for k, v := range d.Meta.Annotations {
		if protocol.KubeObjectCopy(v) {
			d.Meta.Annotations[k] = protocol.KubeHiddenCopy
		}
	}
	d.YAML = HideCopies(d.YAML)
	return d
}

// HideCopies haalt uit de YAML van een object de annotaties met een kopie
// van dat object.
func HideCopies(text string) string {
	return editYAML(text, func(obj *yaml.Node) {
		md := childNode(obj, "metadata")
		if md == nil {
			return
		}
		if an := childNode(md, "annotations"); an != nil {
			for i := 0; i+1 < len(an.Content); i += 2 {
				if protocol.KubeObjectCopy(an.Content[i+1].Value) {
					an.Content[i+1] = str(protocol.KubeHiddenCopy)
				}
			}
		}
	})
}

// editYAML past de YAML van één object aan. Is het er geen, dan blijft er
// niets van over: wat niet te lezen is, is ook niet na te kijken.
func editYAML(text string, edit func(obj *yaml.Node)) string {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(text), &doc) != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return ""
	}
	edit(doc.Content[0])
	out, err := encodeYAML(doc.Content[0])
	if err != nil {
		return ""
	}
	return out
}

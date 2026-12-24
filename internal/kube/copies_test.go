package kube

import (
	"strings"
	"testing"
)

// Een oudere agent maakt alleen de annotatie van kubectl leeg. De server
// haalt de andere kopieën van een Secret zelf weg, en laat de rest van de
// YAML zoals hij was.
func TestHideCopies(t *testing.T) {
	in := `apiVersion: v1
data:
  wachtwoord: (verborgen, 9 bytes)
kind: Secret
metadata:
  annotations:
    kapp.k14s.io/original: '{"data":{"wachtwoord":"Z2VoZWltIQ=="}}'
    kubectl.kubernetes.io/last-applied-configuration: (verborgen)
    objectset.rio.cattle.io/applied: H4sIAAAAAAAA/6tWSkksSVSyqlYqT0zOKClPzy9SslKKSg4PSjcLNPO3VaqtBQBH3Bq4IgAAAA
    objectset.rio.cattle.io/owner-name: "yes"
    uitleg: |
      regel een
      regel twee
  name: db
type: Opaque
`
	d := ObjectDetail{Kind: "Secret", YAML: in}
	d.Meta.Annotations = map[string]string{
		"objectset.rio.cattle.io/applied": "H4sIAAAAAAAA/6tWSkksSVSyqlYqT0zOKClPzy9SslKKSg4PSjcLNPO3VaqtBQBH3Bq4IgAAAA", "team": "web",
	}
	given := d.Meta.Annotations
	got := d.withoutCopies()
	want := strings.NewReplacer(
		`'{"data":{"wachtwoord":"Z2VoZWltIQ=="}}'`, "(verborgen)",
		"H4sIAAAAAAAA/6tWSkksSVSyqlYqT0zOKClPzy9SslKKSg4PSjcLNPO3VaqtBQBH3Bq4IgAAAA", "(verborgen)",
	).Replace(in)
	if got.YAML != want {
		t.Errorf("YAML:\n%s\nverwacht:\n%s", got.YAML, want)
	}
	if a := got.Meta.Annotations; a["objectset.rio.cattle.io/applied"] != "(verborgen)" || a["team"] != "web" {
		t.Errorf("annotaties: %v", a)
	}
	if given["objectset.rio.cattle.io/applied"] == "(verborgen)" {
		t.Error("de annotaties van het object zelf zijn gewijzigd")
	}
	if s := HideCopies("geen: [yaml"); s != "" {
		t.Errorf("onleesbaar: %q", s)
	}
}

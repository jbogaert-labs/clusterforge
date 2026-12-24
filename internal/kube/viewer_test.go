package kube

import "testing"

func TestForViewer(t *testing.T) {
	const in = `apiVersion: x/v1
kind: X
metadata:
  annotations:
    kubectl.kubernetes.io/last-applied-configuration: '{"spec":{"valuesContent":"wachtwoord: hunter2"}}'
  name: x
spec:
  valuesContent: |
    wachtwoord: hunter2
status:
  history:
    - values: hunter2
`
	const hidden = `apiVersion: x/v1
kind: X
metadata:
  annotations:
    kubectl.kubernetes.io/last-applied-configuration: (verborgen)
  name: x
spec: (alleen voor beheerders)
status: (alleen voor beheerders)
`
	for group, want := range map[string]string{
		"": in, "apps": in, "batch": in, "networking.k8s.io": in, "rbac.authorization.k8s.io": in, "metrics.k8s.io": in,
		"helm.cattle.io": hidden, "argoproj.io": hidden, "cluster.x-k8s.io": hidden, "k8s.io": hidden,
	} {
		if got := (ObjectDetail{Ref: Ref{Group: group}, YAML: in}).ForViewer(); got.YAML != want {
			t.Errorf("%s:\n%s", group, got.YAML)
		}
	}
}

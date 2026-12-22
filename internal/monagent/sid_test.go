package monagent

import "testing"

func TestServiceSID(t *testing.T) {
	const want = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
	if got := serviceSID("TrustedInstaller"); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	if serviceSID("CF-MonAgent") != serviceSID("cf-monagent") {
		t.Fatal("the case of the name counts")
	}
}

package monitor

import "testing"

func TestSecrets(t *testing.T) {
	stored := []Macro{{Macro: "{$SSH.PASSWORD}", Value: "hunter2", Secret: true}, {Macro: "{$PORT}", Value: "22"}}
	h := Host{Macros: stored}
	if m := h.Masked().Macros; m[0].Value != "" || m[1].Value != "22" || stored[0].Value != "hunter2" {
		t.Fatalf("masked: %+v (stored %+v)", m, stored)
	}
	in := keepSecretMacros(stored, []Macro{{Macro: "{$SSH.PASSWORD}", Secret: true}, {Macro: "{$NEW}", Type: "SECRET_TEXT"}})
	if in[0].Value != "hunter2" || !in[1].Secret || in[1].Type != "" {
		t.Fatalf("keep: %+v", in)
	}
	if in := keepSecretMacros(stored, []Macro{{Macro: "{$SSH.PASSWORD}", Value: "new", Secret: true}}); in[0].Value != "new" {
		t.Fatalf("change: %+v", in)
	}

	it := Item{Params: map[string]any{"password": "pw", "username": "root", "private_key": "{$SSH.KEY}"}}
	if p := it.Masked().Params; p["password"] != SecretMask || p["username"] != "root" || p["private_key"] != "{$SSH.KEY}" || it.Params["password"] != "pw" {
		t.Fatalf("params: %+v", p)
	}
	back := keepSecretParams(map[string]any{"password": "pw"}, map[string]any{"password": SecretMask, "passphrase": SecretMask})
	if back["password"] != "pw" || back["passphrase"] != nil {
		t.Fatalf("keep params: %+v", back)
	}
}

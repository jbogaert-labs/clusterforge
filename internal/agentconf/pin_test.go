package agentconf

import "testing"

// TestPinFor: only an https address on the TLS port of this server gets
// the key pin; a reverse proxy or plain http gets none (CF-03).
func TestPinFor(t *testing.T) {
	s := &Service{TLSPort: 8443, Pin: "abc="}
	for server, want := range map[string]string{
		"https://192.0.2.10:8443":  "abc=",
		"https://cf.example:8443/": "abc=",
		"https://cf.example":       "",
		"http://192.0.2.10:8443":   "",
		"http://192.0.2.10:8080":   "",
		"https://192.0.2.10:9443":  "",
		"not a url %":              "",
	} {
		if got := s.PinFor(server); got != want {
			t.Errorf("Service.PinFor(%q) = %q, want %q", server, got, want)
		}
	}
	if (&Service{Pin: "abc="}).PinFor("https://192.0.2.10:8443") != "" {
		t.Errorf("a pin without TLS listener")
	}
	e := Endpoints{TLSURL: "https://192.0.2.10:8443", Pin: "abc="}
	if e.PinFor("https://192.0.2.10:8443/") != "abc=" || e.PinFor("https://cf.example") != "" {
		t.Errorf("Endpoints.PinFor matches the wrong addresses")
	}
	if !(Endpoints{ServerURL: "http://192.0.2.10:8080"}).Insecure() || (Endpoints{ServerURL: "https://cf.example"}).Insecure() {
		t.Errorf("Insecure")
	}
}

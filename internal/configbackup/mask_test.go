package configbackup

import (
	"strings"
	"testing"
)

// TestMaskCredentialFormats: the formats from security review CF-01 are
// either treated as a secret file (never shown) or masked.
func TestMaskCredentialFormats(t *testing.T) {
	for _, p := range []string{
		"/etc/postfix/sasl_passwd", "/etc/postfix/sasl_passwd.db", "/etc/zabbix/cf-zabbix_proxy.psk", "/etc/ppp/chap-secrets",
		"/etc/ppp/pap-secrets", "/etc/davfs2/secrets", "/etc/exim4/passwd.client", "/etc/ssmtp/ssmtp.conf", "/etc/wireguard/wg0.conf",
	} {
		if !secretFile(p, nil) {
			t.Errorf("%s is geen geheim bestand", p)
		}
	}
	for _, p := range []string{"/etc/hosts", "/etc/postfix/main.cf", "/etc/nginx/nginx.conf", "/etc/ssh/sshd_config"} {
		if secretFile(p, nil) {
			t.Errorf("%s is ten onrechte geheim", p)
		}
	}
	in := strings.Join([]string{
		"PresharedKey = c2VjcmV0LXByZXNoYXJlZA==",
		"AuthPass=ssmtp-geheim",
		"SESSION_KEY=sessie-geheim",
		"export JWT_SIGNING_KEY=jwt-geheim",
		"ENCRYPTION_KEY: enc-geheim",
		"<ldap_bindpw>ldap-geheim</ldap_bindpw>",
		"<tls>openvpn-statische-sleutel</tls>",
		"listen 443 ssl;",
	}, "\n")
	out := Mask(in)
	for _, secret := range []string{"c2VjcmV0", "ssmtp-geheim", "sessie-geheim", "jwt-geheim", "enc-geheim", "ldap-geheim", "openvpn-statische-sleutel"} {
		if strings.Contains(out, secret) {
			t.Errorf("%s niet gemaskeerd:\n%s", secret, out)
		}
	}
	if !strings.Contains(out, "listen 443 ssl;") {
		t.Errorf("gewone regel gemaskeerd:\n%s", out)
	}
}

// TestWithoutContent: what a viewer gets of a version diff.
func TestWithoutContent(t *testing.T) {
	v := DiffView{Files: []FileDiff{
		{Path: "/etc/postfix/main.cf", Status: "added", Diff: "+relayhost = x", Changed: 1},
		{Path: "/etc/ssl/private/k.pem", Status: "added", Secret: true, Note: "geheim: inhoud niet getoond"},
	}}
	out := WithoutContent(v)
	if out.Files[0].Diff != "" || out.Files[0].Changed != 1 || out.Files[0].Status != "added" || out.Files[0].Note == "" {
		t.Fatalf("kijker: %+v", out.Files[0])
	}
	if v.Files[0].Diff == "" {
		t.Fatal("origineel aangepast")
	}
}

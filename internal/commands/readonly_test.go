package commands

import "testing"

func TestReadOnly(t *testing.T) {
	for script, want := range map[string]bool{
		"pvesm status":                      true,
		"df -h; free -m":                    true,
		"systemctl status nginx | head -20": true,
		"timeout 10 pvesm status":           true,
		"# kijk\nuptime\n":                  true,
		"systemctl restart nginx":           false,
		"apt-get upgrade -y":                false,
		"cat /etc/hosts > /tmp/x":           false,
		"echo $(rm -rf /)":                  false,
		"curl -s http://x":                  true,
		"curl -X POST http://x":             false,
		"pct list && pct stop 101":          false,
		"ip a":                              true,
		"ip link set eth0 down":             false,
		"":                                  false,
		// Security review CF-05: these change something.
		"env systemctl restart nginx":                   false,
		"echo ok & systemctl restart nginx":             false,
		"sort -o /etc/motd /etc/hostname":               false,
		"sort --output=/etc/motd /etc/hostname":         false,
		"sort -uo /etc/motd /etc/hostname":              false,
		"uniq /etc/hosts /etc/motd":                     false,
		"date -s 2030-01-01":                            false,
		"date --set=2030-01-01":                         false,
		"hostname other-name":                           false,
		"hostname -F /tmp/name":                         false,
		"dmesg -C":                                      false,
		"dmesg --clear":                                 false,
		"journalctl --vacuum-time=1s":                   false,
		"journalctl --rotate":                           false,
		"curl -XDELETE http://127.0.0.1:2379/v2/keys/x": false,
		"curl -sd x=1 http://x":                         false,
		"curl --json {} http://x":                       false,
		"curl -K /tmp/cfg":                              false,
		"curl --config /tmp/cfg":                        false,
		// and these only read.
		"sort -u /etc/hosts": true,
		"uniq -c /etc/hosts": true,
		"date +%F":           true,
		"date -u":            true,
		"hostname":           true,
		"hostname -I":        true,
		"dmesg -T | tail":    true,
		"journalctl -u nginx --since -1h -n 50 --no-pager": true,
		"curl -fsSL http://x/health":                       true,
	} {
		if got := ReadOnly(script); got != want {
			t.Errorf("ReadOnly(%q) = %v, wil %v", script, got, want)
		}
	}
}

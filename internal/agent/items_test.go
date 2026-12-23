package agent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

func itemsRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"/etc/passwd":                                  "root:x:0:0:root:/root:/bin/bash\nzabbix:x:112:118::/var/lib/zabbix:/usr/sbin/nologin\nwww-data:x:33:33::/var/www:/usr/sbin/nologin\n",
		"/etc/hostname":                                "app-01\n",
		"/etc/os-release":                              "NAME=\"Debian GNU/Linux\"\nPRETTY_NAME=\"Debian GNU/Linux 13 (trixie)\"\n",
		"/proc/uptime":                                 "3600.52 7000.00\n",
		"/proc/sys/fs/file-max":                        "9223372036854775807\n",
		"/proc/sys/fs/file-nr":                         "2048\t0\t9223372036854775807\n",
		"/proc/1/status":                               "Name:\tsystemd\nState:\tS (sleeping)\nUid:\t0\t0\t0\t0\n",
		"/proc/1/cmdline":                              "/sbin/init\x00",
		"/proc/20/status":                              "Name:\tnginx\nState:\tS (sleeping)\nUid:\t0\t0\t0\t0\n",
		"/proc/20/cmdline":                             "nginx: master process /usr/sbin/nginx\x00",
		"/proc/21/status":                              "Name:\tnginx\nState:\tR (running)\nUid:\t33\t33\t33\t33\n",
		"/proc/21/cmdline":                             "nginx: worker process\x00",
		"/proc/net/tcp":                                "  sl  local_address rem_address   st\n   0: 00000000:1F90 00000000:0000 0A 0\n   1: 0100007F:0019 0100007F:9C40 01 0\n",
		"/proc/net/tcp6":                               "  sl  local_address rem_address   st\n",
		"/var/log/app.log":                             "start\nlevel=warn queue=12\nlevel=info queue=3\n",
		"/etc/zabbix/zabbix_agent2.d/app.conf":         "# app\nUserParameter=app.queue[*],echo queue-$1-$2\nUserParameter=app.version,echo 1.4.2\n",
		"/etc/zabbix/zabbix_agentd.d/old.conf":         "UserParameter=app.version,echo duplicate\nUserParameter=app.fail,false\n",
		"/etc/zabbix/zabbix_agent2.d/ignored.conf.bak": "UserParameter=never,echo x\n",
	}
	for p, c := range files {
		f := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestItemReader(t *testing.T) {
	root := itemsRoot(t)
	var mu sync.Mutex
	var ranAs string
	var ranCmd []string
	r := &itemReader{root: root, version: "1.2.3", now: func() time.Time { return time.Unix(1_800_000_000, 0) },
		run: func(ctx context.Context, user string, argv, env []string, out io.Writer) (int, error) {
			mu.Lock()
			ranAs, ranCmd = user, argv
			mu.Unlock()
			cmd := argv[2]
			if cmd == "false" {
				return 1, nil
			}
			_, _ = io.WriteString(out, strings.TrimPrefix(cmd, "echo ")+"\n")
			return 0, nil
		},
		exec: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return []byte("active\n"), nil
		},
	}
	cases := []struct{ key, want, err string }{
		{"agent.ping", "1", ""},
		{"agent.version", "1.2.3", ""},
		{"system.hostname", "app-01", ""},
		{"system.uptime", "3600", ""},
		{"system.boottime", "1799996400", ""},
		{"system.sw.os", "Debian GNU/Linux 13 (trixie)", ""},
		{"kernel.openfiles", "2048", ""},
		{"proc.num[nginx]", "2", ""},
		{"proc.num[nginx,www-data]", "1", ""},
		{"proc.num[nginx,,run]", "1", ""},
		{"proc.num[,,,master]", "1", ""},
		{"proc.num[nginx,nobody-here]", "", "gebruiker nobody-here bestaat niet"},
		{"net.tcp.listen[8080]", "1", ""},
		{"net.tcp.listen[25]", "0", ""},
		{"vfs.file.exists[/var/log/app.log]", "1", ""},
		{"vfs.file.exists[/var/log,dir]", "1", ""},
		{"vfs.file.exists[/nope]", "0", ""},
		{"vfs.file.size[/var/log/app.log,lines]", "3", ""},
		{"vfs.file.contents[/etc/hostname]", "app-01", ""},
		{"vfs.file.regexp[/var/log/app.log,queue=([0-9]+),,,,\\1]", "12", ""},
		{"vfs.file.exists[../etc/passwd]", "", "pad moet absoluut en zonder .. zijn"},
		{"systemd.unit.info[nginx.service]", "active", ""},
		{"systemd.unit.info[nginx;reboot]", "", "ongeldige unit of eigenschap"},
		// A name systemctl would read as an option.
		{"systemd.unit.info[--no-pager]", "", "ongeldige unit of eigenschap"},
		{"systemd.unit.info[-Hroot@192.0.2.1]", "", "ongeldige unit of eigenschap"},
		{"app.queue[jobs,high]", "queue-jobs-high", ""},
		{"app.version", "1.4.2", ""},
		{"app.fail", "", "commando stopte met code 1"},
		{"app.queue[\"$(reboot)\"]", "", "parameter bevat tekens die niet mogen (UnsafeUserParameters)"},
		{"never", "", "item wordt niet ondersteund"},
		{"system.run[reboot]", "", "system.run is uitgeschakeld in ClusterForge"},
	}
	var qs []protocol.ItemQuery
	for _, c := range cases {
		qs = append(qs, protocol.ItemQuery{Key: c.key})
	}
	got := r.readAll(context.Background(), qs)
	for i, c := range cases {
		if got[i].Key != c.key || got[i].Value != c.want || got[i].Error != c.err {
			t.Errorf("%s: got %q / %q, want %q / %q", c.key, got[i].Value, got[i].Error, c.want, c.err)
		}
	}
	if ranAs != "zabbix" || len(ranCmd) != 3 || ranCmd[0] != "/bin/sh" {
		t.Fatalf("ran as %q: %v", ranAs, ranCmd)
	}
}

func TestExpandUserParam(t *testing.T) {
	up := userParam{flexible: true, command: "x $1 $2 $9 $$ $0"}
	got, err := expandUserParam(up, []string{"a", "b"})
	if err != nil || got != "x a b  $ x $1 $2 $9 $$ $0" {
		t.Fatalf("got %q %v", got, err)
	}
	// Without [*] the command is used as written.
	if got, _ := expandUserParam(userParam{command: "echo $1"}, []string{"x"}); got != "echo $1" {
		t.Fatalf("fixed: %q", got)
	}
}

func TestHandleItemsRefusesBigBatch(t *testing.T) {
	a := &Agent{}
	req := protocol.ItemsRequest{Items: make([]protocol.ItemQuery, protocol.MaxItemsPerRequest+1)}
	data, _ := envelope(protocol.TypeItemsRequest, req)
	if res := a.handleItems(data); res.Error == "" {
		t.Fatal("big batch accepted")
	}
}

func TestItemDiscovery(t *testing.T) {
	root := itemsRoot(t)
	for p, c := range map[string]string{
		"/proc/mounts": "/dev/sda1 / ext4 rw,relatime 0 0\nproc /proc proc rw 0 0\n/dev/sdb1 /srv/my\\040data xfs rw 0 0\n",
		"/proc/stat":   "cpu  1 2 3\ncpu0 1 2 3\ncpu1 1 2 3\nintr 5\n",
	} {
		if err := os.WriteFile(filepath.Join(root, p), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{"/sys/class/net/eth0", "/sys/class/net/lo", "/sys/block/sda", "/srv/my data"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r := &itemReader{root: root, now: time.Now, exec: func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "show" {
			return []byte("Id=nginx.service\nUnitFileState=enabled\nType=notify\nTriggeredBy=\nConditionResult=yes\n\nId=cron.service\nUnitFileState=disabled\nType=simple\nTriggeredBy=\n"), nil
		}
		return []byte("nginx.service loaded active running A high performance web server\ncron.service loaded active running Regular background program processing daemon\n"), nil
	}}
	cases := map[string]string{
		"vfs.fs.discovery":       `"{#FSNAME}":"/srv/my data"`,
		"net.if.discovery":       `[{"{#IFNAME}":"eth0"},{"{#IFNAME}":"lo"}]`,
		"vfs.dev.discovery":      `[{"{#DEVNAME}":"sda","{#DEVTYPE}":"disk"}]`,
		"system.cpu.discovery":   `[{"{#CPU.NUMBER}":0,"{#CPU.STATUS}":"online"},{"{#CPU.NUMBER}":1,"{#CPU.STATUS}":"online"}]`,
		"systemd.unit.discovery": `"{#UNIT.CONDITION}":"yes","{#UNIT.DESCRIPTION}":"A high performance web server","{#UNIT.LOADSTATE}":"loaded","{#UNIT.NAME}":"nginx.service","{#UNIT.SERVICETYPE}":"notify","{#UNIT.SUBSTATE}":"running","{#UNIT.TRIGGEREDBY}":"","{#UNIT.UNITFILESTATE}":"enabled"`,
		"vfs.fs.get":             `"fsname":"/srv/my data","fstype":"xfs"`,
	}
	for key, want := range cases {
		v, err := r.read(context.Background(), protocol.ItemQuery{Key: key})
		if err != nil || !strings.Contains(v, want) {
			t.Errorf("%s: %s %v, want %s", key, v, err, want)
		}
	}
}

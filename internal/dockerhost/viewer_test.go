package dockerhost

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// TestForViewer: answers as Docker 29 gives them. Nothing that can hold a
// secret goes to a read-only user, the rest stays as it is.
func TestForViewer(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"inspect": {
			`{"Id":"x","Path":"/redis","Args":["--requirepass","geheim"],"SizeRw":9007199254740993,"State":{"Status":"running"},
			"Config":{"Env":["PASSWORD=geheim","LEEG"],"Cmd":["--requirepass","geheim"],"Entrypoint":["/redis"],"Healthcheck":{"Test":["CMD-SHELL","redis-cli -a geheim ping"]},
			"Labels":{"com.docker.compose.project":"web","homepage.widget.key":"geheim"}},
			"HostConfig":{"LogConfig":{"Type":"splunk","Config":{"splunk-token":"geheim","max-size":"10m"}},"NetworkMode":"bridge"}}`,
			`{"Id":"x","Path":"/redis","Args":["•••"],"SizeRw":9007199254740993,"State":{"Status":"running"},
			"Config":{"Env":["PASSWORD=•••","LEEG=•••"],"Cmd":["•••"],"Entrypoint":["/redis"],"Healthcheck":{"Test":["CMD-SHELL","•••"]},
			"Labels":{"com.docker.compose.project":"web","homepage.widget.key":"•••"}},
			"HostConfig":{"LogConfig":{"Type":"splunk","Config":{"splunk-token":"•••","max-size":"10m"}},"NetworkMode":"bridge"}}`,
		},
		"no entrypoint": {
			`{"Config":{"Env":null,"Entrypoint":null,"Cmd":["redis-server","--requirepass","geheim"],"Labels":null}}`,
			`{"Config":{"Env":null,"Entrypoint":null,"Cmd":["redis-server","•••"],"Labels":null}}`,
		},
		"containers": {
			`[{"Names":["/web"],"Command":"/redis --requirepass geheim","Labels":{"a":"b"},"State":"running"},{"Names":["/db"],"Command":"/entrypoint.sh"}]`,
			`[{"Names":["/web"],"Command":"/redis •••","Labels":{"a":"b"},"State":"running"},{"Names":["/db"],"Command":"/entrypoint.sh"}]`,
		},
		"processes": {
			`{"Titles":["UID","PID","CMD"],"Processes":[["root","12","/redis --requirepass geheim PASSWORD=geheim"],["root","13","sh"]]}`,
			`{"Titles":["UID","PID","CMD"],"Processes":[["root","12","/redis •••"],["root","13","sh"]]}`,
		},
		"history": {
			`[{"CreatedBy":"ENV TOKEN=geheim","Size":0,"Tags":["app:1"]},{"CreatedBy":"|1 TOKEN=geheim /bin/sh -c npm ci"}]`,
			`[{"CreatedBy":"ENV •••","Size":0,"Tags":["app:1"]},{"CreatedBy":"|1 •••"}]`,
		},
		"volumes": {
			`{"Volumes":[{"Name":"media","Options":{"type":"cifs","device":"//nas/media","o":"username=u,password=geheim,vers=3.0"}},{"Name":"data","Options":null},
			{"Name":"web","Options":{"url":"https://u:geheim@nas/dav"}}]}`,
			`{"Volumes":[{"Name":"media","Options":{"type":"cifs","device":"//nas/media","o":"username=u,password=•••,vers=3.0"}},{"Name":"data","Options":null},
			{"Name":"web","Options":{"url":"https://u:•••@nas/dav"}}]}`,
		},
		"events": {
			`[{"Type":"container","Action":"exec_create: /bin/sh -c redis-cli -a geheim ping","status":"exec_create: /bin/sh -c redis-cli -a geheim ping","Actor":{"Attributes":{"name":"web","app.token":"geheim"}}},
			{"Action":"health_status: unhealthy","Actor":{"Attributes":{"name":"web"}}}]`,
			`[{"Type":"container","Action":"exec_create","status":"exec_create","Actor":{"Attributes":{"name":"web","app.token":"•••"}}},
			{"Action":"health_status: unhealthy","Actor":{"Attributes":{"name":"web"}}}]`,
		},
		"no JSON": {`{"Env":["PASSWORD=geheim"]`, `null`},
	} {
		got := string(forViewer(json.RawMessage(c.in)))
		var g, w any
		if json.Unmarshal([]byte(got), &g) != nil || json.Unmarshal([]byte(c.want), &w) != nil || !reflect.DeepEqual(g, w) || strings.Contains(got, "geheim") {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
		if strings.Contains(c.in, "9007199254740993") && !strings.Contains(got, "9007199254740993") {
			t.Errorf("%s: a large number changed: %s", name, got)
		}
	}
}

func TestViewerMay(t *testing.T) {
	for _, c := range []struct {
		path  string
		query map[string]string
		ok    bool
	}{
		{"/containers/web/top", nil, true},
		{"/containers/web/top", map[string]string{"ps_args": "eww"}, false},
		{"/containers/json", map[string]string{"all": "1"}, true},
		{"/distribution/registry.example/x/json", nil, false},
	} {
		if err := viewerMay(c.path, c.query); (err == nil) != c.ok || (err != nil && !errors.Is(err, ErrAdminOnly)) {
			t.Errorf("%s %v: %v", c.path, c.query, err)
		}
	}
}

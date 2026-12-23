package publish

import (
	"strings"
	"testing"
)

func TestOptionsBlockRoundTrip(t *testing.T) {
	o := HostOptions{Gzip: true, MaxBody: "0", ConnectTimeout: 2, ReadTimeout: 600, SendTimeout: 600,
		AllowOnly: []string{"10.42.0.0/16", "192.0.2.7"}, SecurityHeaders: true, FrameAncestors: "'self' https://example.com", Permissions: "camera=(), microphone=(self)"}
	if err := o.Validate(); err != nil {
		t.Fatal(err)
	}
	own := "# own line\nproxy_buffering off;"
	adv := withOptions(own, o)
	if !strings.HasPrefix(adv, own+"\n") || !strings.Contains(adv, optionsBegin) || !strings.HasSuffix(adv, optionsEnd) {
		t.Fatalf("block:\n%s", adv)
	}
	for _, l := range []string{"gzip on;", "client_max_body_size 0;", "proxy_connect_timeout 2s;", "allow 10.42.0.0/16;", "allow 192.0.2.7;", "deny all;",
		`more_set_headers "Content-Security-Policy: frame-ancestors 'self' https://example.com";`, `more_set_headers "Permissions-Policy: camera=(), microphone=(self)";`} {
		if !strings.Contains(adv, l) {
			t.Errorf("missing %q", l)
		}
	}
	got, _ := optionsOf(adv)
	if got.Summary() != o.Summary() {
		t.Errorf("read back %+v", got)
	}
	if ownAdvanced(adv) != own {
		t.Errorf("own advanced %q", ownAdvanced(adv))
	}
	// Again gives the same, and empty options remove the block.
	if withOptions(adv, o) != adv {
		t.Error("not stable")
	}
	if withOptions(adv, HostOptions{}) != own {
		t.Errorf("remove: %q", withOptions(adv, HostOptions{}))
	}
	if t.Failed() {
		t.Log(adv)
	}
}

func TestOptionsLeaveManualAlone(t *testing.T) {
	own := "client_max_body_size 10g;\nadd_header x-content-type-options nosniff;\nlocation /api {\n  gzip off;\n}\nallow 192.0.2.0/24;"
	o := HostOptions{Gzip: true, MaxBody: "0", SecurityHeaders: true, AllowOnly: []string{"10.42.0.0/16"}}
	adv := withOptions(own, o)
	block := strings.TrimPrefix(adv, own+"\n")
	block = block[strings.Index(block, "}\n")+2:] // after the JSON line
	for _, bad := range []string{"client_max_body_size", "X-Content-Type-Options", "allow", "deny"} {
		if strings.Contains(block, bad) {
			t.Errorf("block sets %s, which is set by hand:\n%s", bad, block)
		}
	}
	// gzip off inside a location is not a server-level setting.
	if !strings.Contains(block, "gzip on;") || !strings.Contains(block, "Referrer-Policy") {
		t.Errorf("block lacks gzip or referrer:\n%s", block)
	}
	m := manualOptions(adv)
	if m["client_max_body_size"] != "10g" || m["header X-Content-Type-Options"] != "nosniff" || m["gzip"] != "" {
		t.Errorf("manual %v", m)
	}
}

func TestOptionsValidate(t *testing.T) {
	for _, o := range []HostOptions{
		{MaxBody: "10x"}, {MaxBody: "1m; evil"}, {ConnectTimeout: 90}, {ReadTimeout: -1},
		{AllowOnly: []string{"0.0.0.0/0"}}, {AllowOnly: []string{"everyone"}},
		{FrameAncestors: "'self'; script-src *"}, {FrameAncestors: `"x"`}, {Permissions: `camera=(); evil`}, {Permissions: `camera="x"`},
	} {
		if err := o.Validate(); err == nil {
			t.Errorf("%+v accepted", o)
		}
	}
	o := HostOptions{AllowOnly: []string{" 10.42.1.5/16 ", "10.42.0.0/16", ""}}
	if err := o.Validate(); err != nil || len(o.AllowOnly) != 1 || o.AllowOnly[0] != "10.42.0.0/16" {
		t.Errorf("normalise: %v %v", o.AllowOnly, err)
	}
}

func TestKeepSnippetKeepsOptions(t *testing.T) {
	cur := withOptions("proxy_buffering off;", HostOptions{Gzip: true})
	got, err := keepSnippet(cur, "proxy_buffering on;")
	if err != nil || !strings.Contains(got, "proxy_buffering on;") || !strings.Contains(got, "gzip on;") {
		t.Fatalf("%v\n%s", err, got)
	}
	if _, err := keepSnippet(cur, optionsBegin); err == nil {
		t.Error("marker accepted in own Advanced")
	}
}

func TestHostOf(t *testing.T) {
	for in, want := range map[string]string{"https://CSS.example.com/a.css": "css.example.com", "css.example.com:8443/x": "css.example.com", "": ""} {
		if got := hostOf(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestPlanOptions(t *testing.T) {
	npm := &NPMRead{Hosts: []NPMHost{
		{ID: 1, DomainNames: []string{"a.example.com"}, AdvancedConfig: "client_max_body_size 1g;"},
		{ID: 2, DomainNames: []string{"b.example.com"}, AdvancedConfig: withOptions("", HostOptions{Gzip: true})},
		{ID: 3, DomainNames: []string{"c.example.com"}},
	}}
	s := &Service{}
	var p Plan
	err := s.planOptions(npm, Action{Action: ActOptions, Hosts: []int{1, 2}, Options: &HostOptions{Gzip: true, MaxBody: "0"}}, &p)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Hosts) != 2 || p.Hosts[0].HostID != 1 || p.Hosts[1].HostID != 2 {
		t.Fatalf("hosts %+v", p.Hosts)
	}
	a := p.Hosts[0].Body["advanced_config"].(string)
	if !strings.HasPrefix(a, "client_max_body_size 1g;\n") || strings.Count(a, "client_max_body_size") != 1 || !strings.Contains(a, "gzip on;") {
		t.Errorf("host 1:\n%s", a)
	}
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "client_max_body_size") {
		t.Errorf("warnings %v", p.Warnings)
	}
	if p.Hosts[0].Old["advanced_config"] != "client_max_body_size 1g;" {
		t.Error("old value not kept for the diff")
	}
	// Same options again: nothing to do.
	var q Plan
	if err := s.planOptions(npm, Action{Action: ActOptions, HostID: 2, Options: &HostOptions{Gzip: true}}, &q); err == nil {
		t.Error("no-op plan accepted")
	}
}

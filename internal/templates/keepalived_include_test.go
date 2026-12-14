package templates

import (
	"slices"
	"strings"
	"testing"

	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

const confNoInclude = `vrrp_instance VI_51 {
    virtual_ipaddress {
        192.168.113.153/24 dev eth0
    }
}
`

func TestWithKeepalivedInclude(t *testing.T) {
	steps := []Step{
		{Step: protocol.Step{Package: &protocol.PackageStep{Names: []string{"keepalived"}}}},
		{Step: protocol.Step{File: &protocol.FileStep{Path: KeepalivedConf, Content: confNoInclude}}},
	}
	got := withKeepalivedInclude(steps)
	if len(got) != 2 || !HasKeepalivedInclude(got[1].File.Content) || !strings.HasSuffix(got[1].File.Content, KeepalivedInclude+"\n") {
		t.Fatalf("geen include: %+v", got)
	}
	// Een tweede keer verandert niets.
	again := withKeepalivedInclude(got)
	if len(again) != 2 || again[1].File.Content != got[1].File.Content {
		t.Fatalf("niet idempotent: %+v", again)
	}
}

func TestKeepalivedVIPLoss(t *testing.T) {
	if got := KeepalivedVIPs(confNoInclude); !slices.Equal(got, []string{"192.168.113.153"}) {
		t.Fatalf("vips %v", got)
	}
	// Zoals op 6/12: het DB-VIP staat in conf.d en de include ontbreekt.
	lost := KeepalivedVIPLoss(confNoInclude, []string{"192.168.113.153", "192.168.113.155"}, []string{"192.168.113.155"})
	if !slices.Equal(lost, []string{"192.168.113.155"}) {
		t.Fatalf("verlies %v", lost)
	}
	with := confNoInclude + "\n" + KeepalivedInclude + "\n"
	if lost := KeepalivedVIPLoss(with, []string{"192.168.113.153", "192.168.113.155"}, []string{"192.168.113.155"}); len(lost) != 0 {
		t.Fatalf("verlies met include %v", lost)
	}
	// Een include in commentaar telt niet.
	if HasKeepalivedInclude("# include /etc/keepalived/conf.d/*.conf\n") {
		t.Fatal("include in commentaar telt mee")
	}
}

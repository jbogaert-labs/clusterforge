package plugins_test

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/bootorder"
	"github.com/Jonasz1996/clusterforge/internal/cronjobs"
	"github.com/Jonasz1996/clusterforge/internal/freeze"
	"github.com/Jonasz1996/clusterforge/internal/meldcontext"
	"github.com/Jonasz1996/clusterforge/internal/meldknoppen"
	"github.com/Jonasz1996/clusterforge/internal/monitor"
	"github.com/Jonasz1996/clusterforge/internal/plugins"
)

// The code asks whether a plugin is on by a key of its own. A key the list
// does not know counts as part of the core and is always on, so a key that
// is off by a letter would turn an optional part on for everyone.
func TestKeysOfTheMonitoringPluginsAreListed(t *testing.T) {
	for _, key := range []string{
		monitor.Plugin, monitor.CorePlugin, monitor.CausePlugin, monitor.TemplatePlugin, monitor.PublicationPlugin, monitor.DrillPlugin,
		cronjobs.MissedPlugin, meldknoppen.Plugin, meldcontext.Plugin,
	} {
		p, ok := plugins.Find(key)
		if !ok {
			t.Errorf("the plugin list does not know %q", key)
			continue
		}
		if key != monitor.Plugin && (p.Default || !p.Experimental) {
			t.Errorf("%q: default %v, experimental %v; an extra is off until someone turns it on", key, p.Default, p.Experimental)
		}
	}
}

// The change freeze asks whether its plugin is on by the key of its own
// package; a freeze nobody turned on must hold nothing back.
func TestKeyOfTheChangeFreezeIsListed(t *testing.T) {
	p, ok := plugins.Find(freeze.Plugin)
	if !ok {
		t.Fatalf("the plugin list does not know %q", freeze.Plugin)
	}
	if p.Default || !p.Experimental {
		t.Errorf("%q: default %v, experimental %v; off until someone turns it on", freeze.Plugin, p.Default, p.Experimental)
	}
	if len(p.Loops) != 1 || len(p.API) != 1 || len(p.Web) != 1 || len(p.Events) != 1 {
		t.Errorf("%q: loops %v, API %v, web %v, events %v", freeze.Plugin, p.Loops, p.API, p.Web, p.Events)
	}
}

// The start order is a page and an API of its own; with the plugin off
// neither answers.
func TestKeyOfTheStartupOrderIsListed(t *testing.T) {
	p, ok := plugins.Find(bootorder.Plugin)
	if !ok {
		t.Fatalf("the plugin list does not know %q", bootorder.Plugin)
	}
	if p.Default || !p.Experimental {
		t.Errorf("%q: default %v, experimental %v; off until someone turns it on", bootorder.Plugin, p.Default, p.Experimental)
	}
	if len(p.Loops) != 0 || len(p.API) != 1 || len(p.Web) != 1 || len(p.Events) != 1 {
		t.Errorf("%q: loops %v, API %v, web %v, events %v", bootorder.Plugin, p.Loops, p.API, p.Web, p.Events)
	}
}

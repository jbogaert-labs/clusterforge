package plugins_test

import (
	"testing"

	"github.com/Jonasz1996/clusterforge/internal/cronjobs"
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

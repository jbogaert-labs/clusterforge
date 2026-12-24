package publish

// What a read-only user sees of the publishing: every site, problem and
// change, without the own nginx text of a host. Such text can hold a password
// or a key, for example in proxy_set_header. The account and the mail address
// that ClusterForge uses for NPM are for administrators too.

// ForViewer gives the settings as a read-only user sees them.
func (s Settings) ForViewer() Settings {
	s.NPMIdentity, s.Defaults.LetsEncryptEmail = "", ""
	return s
}

// ForViewer gives the overview as a read-only user sees it. HasAdvanced
// still says that a host has nginx text of its own.
func (o Overview) ForViewer() Overview {
	o.Settings = o.Settings.ForViewer()
	hosts := make([]HostView, len(o.Hosts))
	for i, h := range o.Hosts {
		h.Advanced = ""
		hosts[i] = h
	}
	o.Hosts = hosts
	return o
}

// ForViewer gives the change as a read-only user sees it: Summary says what
// changed, the values themselves are for whoever can put them back.
func (c Change) ForViewer() Change {
	c.Old, c.New = map[string]any{}, map[string]any{}
	return c
}

package publish

import (
	"context"
	"slices"
	"sort"
	"strings"
)

// PublishedName is one name that ClusterForge publishes through NPM: a name
// of a proxy host it made or took over. The monitoring gives every such name
// a website check.
type PublishedName struct {
	// Domain is the name, in lower case.
	Domain string
	// HTTPS says the proxy host has a certificate.
	HTTPS bool
	// Guarded says an access list of NPM stands before the site: a visitor
	// without its login, or from another address, gets 401 or 403.
	Guarded bool
	// Known says NPM listed the proxy host when ClusterForge last read it,
	// and On that it was switched on then. Without Known, HTTPS and Guarded
	// are what ClusterForge wants the proxy host to be.
	Known, On bool
}

// PublishedNames gives the names of the proxy hosts ClusterForge manages,
// by name. What a proxy host is now comes from the last time ClusterForge
// read NPM; a proxy host that NPM did not list then is still given, from
// what ClusterForge keeps about it, without Known: whether it is gone or NPM
// lost its hosts cannot be told apart from here. A wildcard name is left
// out, because there is no single site to ask.
func (s *Service) PublishedNames(ctx context.Context) ([]PublishedName, error) {
	managed, err := s.managed(ctx)
	if err != nil {
		return nil, err
	}
	out := []PublishedName{}
	if len(managed) == 0 {
		return out, nil
	}
	var npm NPMRead
	if _, _, err := s.read(ctx, "npm", &npm); err != nil {
		return nil, err
	}
	live := map[int]NPMHost{}
	for _, h := range npm.Hosts {
		live[h.ID] = h
	}
	ids := make([]int, 0, len(managed))
	for id := range managed {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	seen := map[string]bool{}
	for _, id := range ids {
		m := managed[id]
		var p PublishedName
		var names []string
		if h, ok := live[id]; ok {
			names = h.DomainNames
			p.HTTPS, p.Guarded, p.Known, p.On = h.CertID() > 0, h.AccessListID > 0, true, h.IsEnabled()
		} else {
			names = desiredNames(m)
			p.HTTPS, p.Guarded = toInt(m.Desired["certificate_id"]) > 0, toInt(m.Desired["access_list_id"]) > 0
		}
		for _, n := range names {
			n = strings.ToLower(strings.TrimSpace(n))
			if n == "" || strings.HasPrefix(n, "*.") || seen[n] {
				continue
			}
			seen[n] = true
			p.Domain = n
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Domain < out[j].Domain })
	return out, nil
}

// desiredNames are the names ClusterForge keeps for a proxy host it manages.
func desiredNames(m managedHost) []string {
	var names []string
	if list, ok := m.Desired["domain_names"].([]any); ok {
		for _, v := range list {
			if n, ok := v.(string); ok {
				names = append(names, n)
			}
		}
	}
	if len(names) == 0 {
		names = []string{m.Domain}
	}
	return names
}

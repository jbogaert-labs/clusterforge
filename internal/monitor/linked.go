package monitor

import "github.com/google/uuid"

// maxLinkDepth bounds how deep linked templates are followed; a cycle
// stops at the templates already on the host.
const maxLinkDepth = 8

// addLinked gives every host the templates that its templates link, after
// the templates themselves, so their macros lose against the linking
// template's (Zabbix: the template linked directly wins).
func (cfg *engConfig) addLinked() {
	byName := make(map[string]uuid.UUID, len(cfg.templates))
	for id, t := range cfg.templates {
		byName[t.name] = id
	}
	for _, h := range cfg.hosts {
		next := h.templates
		for depth := 0; depth < maxLinkDepth && len(next) > 0; depth++ {
			var found []uuid.UUID
			for _, id := range next {
				t := cfg.templates[id]
				if t == nil {
					continue
				}
				for _, name := range t.linked {
					lid, ok := byName[name]
					if !ok || containsID(h.templates, lid) {
						continue
					}
					h.templates = append(h.templates, lid)
					found = append(found, lid)
				}
			}
			next = found
		}
	}
}

// markInfra adds to the templates that check the machine what those link,
// all the way down: what a template for a kind of node brings along checks
// the machine too.
func (cfg *engConfig) markInfra() {
	byName := make(map[string]uuid.UUID, len(cfg.templates))
	for id, t := range cfg.templates {
		byName[t.name] = id
	}
	next := make([]uuid.UUID, 0, len(cfg.infra))
	for id := range cfg.infra {
		next = append(next, id)
	}
	for depth := 0; depth < maxLinkDepth && len(next) > 0; depth++ {
		var found []uuid.UUID
		for _, id := range next {
			t := cfg.templates[id]
			if t == nil {
				continue
			}
			for _, name := range t.linked {
				if lid, ok := byName[name]; ok && !cfg.infra[lid] {
					cfg.infra[lid] = true
					found = append(found, lid)
				}
			}
		}
		next = found
	}
}

func containsID(ids []uuid.UUID, id uuid.UUID) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

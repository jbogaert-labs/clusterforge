package monitor

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Ingest (step 20): a value read for an item goes through the item's
// preprocessing, is recorded, and goes on to the items that depend on it.

// maxDependentDepth bounds chains of dependent items, as Zabbix does.
const maxDependentDepth = 3

type hostItems struct {
	byKey      map[string]*engItem
	dependents map[string][]*engItem
}

// hostItems gives the items that apply to a host by key; an item on the
// host itself wins over one from a template.
func (cfg *engConfig) hostItems(h *engHost) *hostItems {
	cfg.indexMu.Lock()
	defer cfg.indexMu.Unlock()
	if cfg.index == nil {
		cfg.index = map[uuid.UUID]*hostItems{}
	}
	if hi := cfg.index[h.id]; hi != nil {
		return hi
	}
	hi := &hostItems{byKey: map[string]*engItem{}, dependents: map[string][]*engItem{}}
	for i := range cfg.items {
		it := &cfg.items[i]
		if !applies(h, it.templateID, it.hostID) {
			continue
		}
		if old, ok := hi.byKey[it.key]; ok && old.hostID != nil && it.hostID == nil {
			continue
		}
		hi.byKey[it.key] = it
	}
	for _, it := range hi.byKey {
		if it.masterKey != "" {
			hi.dependents[it.masterKey] = append(hi.dependents[it.masterKey], it)
		}
	}
	cfg.index[h.id] = hi
	return hi
}

// ingestValue preprocesses and records a value of an item on a host, then
// feeds its dependent items.
func (s *Service) ingestValue(ctx context.Context, cfg *engConfig, h *engHost, key, value, errText string, at time.Time) {
	s.ingestDepth(ctx, cfg, h, key, value, errText, at, 0)
}

func (s *Service) ingestDepth(ctx context.Context, cfg *engConfig, h *engHost, key, value, errText string, at time.Time, depth int) {
	hi := cfg.hostItems(h)
	res := ppResult{value: value, err: errText}
	if it := hi.byKey[key]; it != nil && len(it.pre) > 0 {
		res = s.preprocess(h.id, key, it.pre, value, errText, at, func(v string) string { return expandMacros(cfg, h, v) })
	}
	if res.discard {
		return
	}
	if res.err != "" {
		s.forgetSent(cfg, h, key)
	}
	s.Record(ctx, h.id, key, at, res.value, res.err)
	if depth >= maxDependentDepth {
		return
	}
	for _, d := range hi.dependents[key] {
		de := res.err
		if de != "" {
			de = "master-item " + key + ": " + de
		}
		s.ingestDepth(ctx, cfg, h, d.key, res.value, de, at, depth+1)
	}
}

// forgetSent makes the steps of an item that drop an unchanged value keep
// the next one. After a check that failed, or that said the item does not
// apply, the value that follows is news even when it is the one the item
// had: it ends the error. Dropped, the item would show that error, and
// count as an item without a value, until its value changes or its
// heartbeat passes.
func (s *Service) forgetSent(cfg *engConfig, h *engHost, key string) {
	it := cfg.hostItems(h).byKey[key]
	if it == nil {
		return
	}
	s.eng.mu.Lock()
	defer s.eng.mu.Unlock()
	for i, st := range it.pre {
		if st.Type != "DISCARD_UNCHANGED" && st.Type != "DISCARD_UNCHANGED_HEARTBEAT" {
			continue
		}
		if state := s.eng.pp[ppKey{h.id, key, i}]; state != nil {
			state.hasSent = false
		}
	}
}

// ingestNA records that an item and its dependent items do not apply to a
// host.
func (s *Service) ingestNA(ctx context.Context, cfg *engConfig, h *engHost, key, why string, at time.Time, depth int) {
	s.forgetSent(cfg, h, key)
	s.recordNA(ctx, h.id, key, at, why)
	if depth >= maxDependentDepth {
		return
	}
	for _, d := range cfg.hostItems(h).dependents[key] {
		s.ingestNA(ctx, cfg, h, d.key, why, at, depth+1)
	}
}

// collectCalculated evaluates the calculated items that are due; the
// formula (params.params, as in the Zabbix export) reads the values of the
// same host: last(//vfs.fs.size[/,used])/last(//vfs.fs.size[/,total])*100.
func (s *Service) collectCalculated(ctx context.Context, cfg *engConfig, now time.Time) {
	type job struct {
		h       *engHost
		key     string
		formula string
	}
	var jobs []job
	s.eng.mu.Lock()
	for _, h := range cfg.hosts {
		if h.isCluster || h.mode == "zabbix" {
			continue
		}
		for _, it := range cfg.items {
			if it.typ != "calculated" || !applies(h, it.templateID, it.hostID) {
				continue
			}
			ref := itemRef{h.id, it.key}
			if d, ok := s.eng.due[ref]; ok && now.Before(d) {
				continue
			}
			s.eng.due[ref] = now.Add(cfg.delay(h, it.delay))
			f, _ := it.params["params"].(string)
			jobs = append(jobs, job{h, it.key, f})
		}
	}
	started := s.eng.started
	s.eng.mu.Unlock()
	for _, j := range jobs {
		v, err := s.calculate(cfg, j.h, j.formula, now, started)
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		s.ingestValue(ctx, cfg, j.h, j.key, v, errText, now)
	}
}

var errNoFormula = errors.New("berekend item zonder formule")

func (s *Service) calculate(cfg *engConfig, h *engHost, formula string, now, started time.Time) (string, error) {
	if formula == "" {
		return "", errNoFormula
	}
	e, err := ParseExpression(formula)
	if err != nil {
		return "", err
	}
	v, ok := e.valueIn(&evalCtx{now: now, started: started, hist: s.historyOf(h.id), reach: s.reachOf(h.id, started),
		macros: func(n, c string) (string, bool) { return cfg.macro(h, n, c) }})
	if !ok {
		return "", errors.New("formule kan nog niet berekend worden: een waarde ontbreekt")
	}
	return v, nil
}

// mapValues fills Mapped for the values whose item has a value map, from
// the templates of the host.
func (s *Service) mapValues(ctx context.Context, host uuid.UUID, vals []ItemValue) {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return
	}
	var h *engHost
	for _, x := range cfg.hosts {
		if x.id == host {
			h = x
		}
	}
	if h == nil {
		return
	}
	hi := cfg.hostItems(h)
	for i := range vals {
		it := hi.byKey[vals[i].Key]
		if it == nil || it.valueMap == "" || vals[i].Value == "" {
			continue
		}
		if vm, ok := cfg.valueMap(h, it); ok {
			vals[i].Mapped = mapValue(vm, vals[i].Value)
		}
	}
}

// valueMap finds the value map of an item: in its own template first, then
// in the other templates of the host.
func (cfg *engConfig) valueMap(h *engHost, it *engItem) (ValueMap, bool) {
	ids := h.templates
	if it.templateID != nil {
		ids = append([]uuid.UUID{*it.templateID}, ids...)
	}
	for _, id := range ids {
		if t := cfg.templates[id]; t != nil {
			for _, vm := range t.valueMaps {
				if vm.Name == it.valueMap {
					return vm, true
				}
			}
		}
	}
	return ValueMap{}, false
}

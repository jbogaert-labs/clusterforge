package monitor

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/sealing"
)

// Secrets of the monitoring in the database: secret macros, the credentials
// of items and discovery rules, the SNMP secrets of subnet rules and the key
// of the sender CA are stored sealed with the master key. They are opened
// where a row is read, so the rest of the package only sees plain values.

// sealer seals and opens for the whole package: rows are read by plain scan
// functions, and a server has one master key.
var sealer atomic.Pointer[sealing.Sealer]

// SetSealer lets the monitoring seal its secrets, and seals the ones that
// are already stored.
func (s *Service) SetSealer(x *sealing.Sealer) {
	sealer.Store(x)
	x.AddSweep("server_secrets monitoring", x.SweepServerSecrets(s.pool, senderCAKeySecret))
	x.AddSweep("mon_hosts", s.sweepMacros("mon_hosts"))
	x.AddSweep("mon_templates", s.sweepMacros("mon_templates"))
	x.AddSweep("mon_items", s.sweepItems)
	x.AddSweep("mon_discovery_rules", s.sweepRules)
	x.AddSweep("mon_subnet_rules", s.sweepSubnets)
}

func sealValue(v, aad string) string { return sealer.Load().Seal(v, aad) }

var openFailed sync.Map

// openValue gives a stored value back. One that cannot be opened stays as
// it is, so saving the row does not lose it; the log says it once.
func openValue(v, aad string) string {
	out, err := sealer.Load().Open(v, aad)
	if err != nil {
		if _, seen := openFailed.LoadOrStore(aad, true); !seen {
			slog.Warn("monitoring: opening a secret failed", "what", aad, "err", err)
		}
		return v
	}
	return out
}

func macroAAD(name string) string { return "mon_macro:" + name }

// jsMacros is the stored form of macros, with the secret ones sealed.
func jsMacros(ms []Macro) []byte {
	out := slices.Clone(ms)
	for i, m := range out {
		if m.Secret {
			out[i].Value = sealValue(m.Value, macroAAD(m.Macro))
		}
	}
	return js(out)
}

// unjsMacros reads stored macros.
func unjsMacros(raw []byte, dst *[]Macro) {
	unjs(raw, dst)
	for i, m := range *dst {
		if sealing.Sealed(m.Value) {
			(*dst)[i].Value = openValue(m.Value, macroAAD(m.Macro))
		}
	}
}

func paramAAD(name string) string { return "mon_param:" + name }

func sealParams(p map[string]any) map[string]any {
	var out map[string]any
	for _, k := range secretParams {
		if !isSecretParam(k, p[k]) {
			continue
		}
		if out == nil {
			out = make(map[string]any, len(p))
			for k, v := range p {
				out[k] = v
			}
		}
		out[k] = sealValue(p[k].(string), paramAAD(k))
	}
	if out == nil {
		return p
	}
	return out
}

func openParams(p map[string]any) {
	for _, k := range secretParams {
		if v, ok := p[k].(string); ok && sealing.Sealed(v) {
			p[k] = openValue(v, paramAAD(k))
		}
	}
}

// jsParams is the stored form of item parameters, credentials sealed.
func jsParams(p map[string]any) []byte { return js(sealParams(p)) }

// unjsParams reads stored item parameters.
func unjsParams(raw []byte, dst *map[string]any) {
	unjs(raw, dst)
	openParams(*dst)
}

// jsPrototypes and unjsPrototypes do the same for the items a discovery
// rule makes.
func jsPrototypes(in []ItemInput) []byte {
	out := slices.Clone(in)
	for i := range out {
		out[i].Params = sealParams(out[i].Params)
	}
	return js(out)
}

func unjsPrototypes(raw []byte, dst *[]ItemInput) {
	unjs(raw, dst)
	for _, it := range *dst {
		openParams(it.Params)
	}
}

func subnetAAD(id uuid.UUID, field string) string {
	return "mon_subnet_rules:" + id.String() + ":" + field
}

// secretFields are the SNMP secrets with their names.
func (sn *SubnetSNMP) secretFields() map[string]*string {
	return map[string]*string{"community": &sn.Community, "authpass": &sn.AuthPass, "privpass": &sn.PrivPass}
}

// jsSubnetSNMP is the stored form of the SNMP setting of a rule; nil is NULL.
func jsSubnetSNMP(id uuid.UUID, sn *SubnetSNMP) any {
	if sn == nil {
		return nil
	}
	c := *sn
	for k, p := range c.secretFields() {
		*p = sealValue(*p, subnetAAD(id, k))
	}
	return js(c)
}

func openSubnetSNMP(id uuid.UUID, sn *SubnetSNMP) {
	for k, p := range sn.secretFields() {
		if sealing.Sealed(*p) {
			*p = openValue(*p, subnetAAD(id, k))
		}
	}
}

// sweepRows reads id and one JSON column of a table and writes back what
// seal makes of it. A row that changed in between is left for the next time.
func (s *Service) sweepRows(ctx context.Context, table, col, where string, seal func(id uuid.UUID, raw []byte) any) (int, error) {
	t, c := pgx.Identifier{table}.Sanitize(), pgx.Identifier{col}.Sanitize()
	rows, err := s.pool.Query(ctx, `SELECT id, `+c+` FROM `+t+` WHERE `+c+` IS NOT NULL AND `+where)
	if err != nil {
		return 0, err
	}
	type row struct {
		ID  uuid.UUID
		Raw []byte
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return 0, err
	}
	n := 0
	for _, r := range list {
		tag, err := s.pool.Exec(ctx, `UPDATE `+t+` SET `+c+` = $2 WHERE id = $1 AND `+c+` = $3`, r.ID, seal(r.ID, r.Raw), r.Raw)
		if err != nil {
			return n, err
		}
		n += int(tag.RowsAffected())
	}
	return n, nil
}

func (s *Service) sweepMacros(table string) func(ctx context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		return s.sweepRows(ctx, table, "macros",
			`EXISTS (SELECT 1 FROM jsonb_array_elements(CASE jsonb_typeof(macros) WHEN 'array' THEN macros ELSE '[]' END) m
				WHERE m->>'secret' = 'true' AND coalesce(m->>'value', '') <> '' AND NOT starts_with(m->>'value', '`+sealing.Prefix+`'))`,
			func(_ uuid.UUID, raw []byte) any {
				var ms []Macro
				unjs(raw, &ms)
				return jsMacros(ms)
			})
	}
}

// plainParam is SQL that is true when the parameters in expr hold a
// credential that is not sealed (a value that is only a macro is not one).
func plainParam(expr string) string {
	q := "false"
	for _, k := range secretParams {
		v := expr + "->>'" + k + "'"
		q += ` OR (coalesce(` + v + `, '') <> '' AND NOT starts_with(` + v + `, '` + sealing.Prefix + `') AND btrim(` + v + `) !~ '^\{\$.*\}$')`
	}
	return "(" + q + ")"
}

func (s *Service) sweepParams(ctx context.Context, table string) (int, error) {
	return s.sweepRows(ctx, table, "params", plainParam("params"), func(_ uuid.UUID, raw []byte) any {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		return jsParams(p)
	})
}

func (s *Service) sweepItems(ctx context.Context) (int, error) {
	return s.sweepParams(ctx, "mon_items")
}

func (s *Service) sweepRules(ctx context.Context) (int, error) {
	n, err := s.sweepParams(ctx, "mon_discovery_rules")
	if err != nil {
		return n, err
	}
	m, err := s.sweepRows(ctx, "mon_discovery_rules", "item_prototypes",
		`EXISTS (SELECT 1 FROM jsonb_array_elements(CASE jsonb_typeof(item_prototypes) WHEN 'array' THEN item_prototypes ELSE '[]' END) p
			WHERE `+plainParam("(p->'params')")+`)`,
		func(_ uuid.UUID, raw []byte) any {
			var in []ItemInput
			unjs(raw, &in)
			return jsPrototypes(in)
		})
	return n + m, err
}

func (s *Service) sweepSubnets(ctx context.Context) (int, error) {
	where := "false"
	for _, k := range []string{"community", "authpass", "privpass"} {
		where += ` OR (coalesce(snmp->>'` + k + `', '') <> '' AND NOT starts_with(snmp->>'` + k + `', '` + sealing.Prefix + `'))`
	}
	return s.sweepRows(ctx, "mon_subnet_rules", "snmp", "("+where+")", func(id uuid.UUID, raw []byte) any {
		var sn SubnetSNMP
		unjs(raw, &sn)
		return jsSubnetSNMP(id, &sn)
	})
}

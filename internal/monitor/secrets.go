package monitor

import (
	"strings"
)

// Secrets: macros marked secret and the credential parameters of items
// (password, private key, passphrase) are never sent to the browser. The
// API shows a secret macro with an empty value and a credential parameter
// as SecretMask; saving either unchanged keeps the stored value.

// SecretMask stands for a stored credential parameter.
const SecretMask = "******"

// secretParams are the item parameters that hold credentials.
var secretParams = []string{"password", "private_key", "passphrase", "community", "auth_passphrase", "priv_passphrase"}

// isSecretParam says whether an item parameter holds a credential. A
// value that is only a user macro ({$SSH.PASSWORD}) is shown as is.
func isSecretParam(k string, v any) bool {
	s, ok := v.(string)
	if !ok || s == "" {
		return false
	}
	for _, p := range secretParams {
		if k == p {
			t := strings.TrimSpace(s)
			return !(strings.HasPrefix(t, "{$") && strings.HasSuffix(t, "}"))
		}
	}
	return false
}

// MaskMacros gives a copy without the values of secret macros.
func MaskMacros(ms []Macro) []Macro {
	out := make([]Macro, len(ms))
	for i, m := range ms {
		if m.Secret {
			m.Value = ""
		}
		out[i] = m
	}
	return out
}

// MaskParams gives a copy of item parameters with credentials masked.
func MaskParams(p map[string]any) map[string]any {
	if p == nil {
		return nil
	}
	out := make(map[string]any, len(p))
	for k, v := range p {
		if isSecretParam(k, v) {
			v = SecretMask
		}
		out[k] = v
	}
	return out
}

// Masked gives the host without secret values.
func (h Host) Masked() Host {
	h.Macros = MaskMacros(h.Macros)
	return h
}

// Masked gives the template without secret values.
func (t Template) Masked() Template {
	t.Macros = MaskMacros(t.Macros)
	return t
}

// Masked gives the item without credentials.
func (it Item) Masked() Item {
	it.Params = MaskParams(it.Params)
	return it
}

// Masked gives the template, its items and links without secrets.
func (d TemplateDetail) Masked() TemplateDetail {
	d.Template = d.Template.Masked()
	items := make([]Item, len(d.ItemList))
	for i, it := range d.ItemList {
		items[i] = it.Masked()
	}
	d.ItemList = items
	return d
}

// keepSecretMacros fills secret macros saved with an empty value from the
// stored ones, and marks imported SECRET_TEXT macros secret.
func keepSecretMacros(old, in []Macro) []Macro {
	stored := map[string]Macro{}
	for _, m := range old {
		stored[m.Macro] = m
	}
	out := make([]Macro, len(in))
	for i, m := range in {
		if strings.EqualFold(m.Type, "SECRET_TEXT") {
			m.Secret = true
		}
		m.Type = ""
		if m.Secret && m.Value == "" {
			if o, ok := stored[m.Macro]; ok {
				m.Value = o.Value
			}
		}
		out[i] = m
	}
	return out
}

// keepSecretParams puts back credentials that came back masked.
func keepSecretParams(old, in map[string]any) map[string]any {
	for k, v := range in {
		if s, ok := v.(string); ok && s == SecretMask {
			if o, ok := old[k]; ok {
				in[k] = o
			} else {
				delete(in, k)
			}
		}
	}
	return in
}

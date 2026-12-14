package publish

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// akRename geeft de proxy provider pk (en zijn applicatie) in Authentik de
// nieuwe naam domain. Fix 7/12: alleen external_host PATCHen gaf HTTP 400
// "Internal host cannot be empty when forward auth is disabled": Authentik
// valideert een PATCH zonder mode alsof de provider een gewone proxy is.
// Daarom gaat mode altijd mee (en internal_host bij een gewone proxy).
// De applicatie krijgt de nieuwe launch-URL, en de naam en slug als
// ClusterForge die zelf uit de oude naam maakte.
func (s *Service) akRename(ctx context.Context, st Settings, node nodeRow, pk int, domain string, log func(string, ...any)) error {
	fail := func(what string, err error) error {
		return fmt.Errorf("provider in Authentik hernoemen (%s): %w", what, err)
	}
	call := func(method, path string, body any) ([]byte, error) {
		status, data, err := s.akCall(ctx, st, node, method, path, body)
		if err == nil && status >= 300 {
			err = fmt.Errorf("%s", akMessage(status, data))
		}
		return data, err
	}
	data, err := call(http.MethodGet, fmt.Sprintf("/providers/proxy/%d/", pk), nil)
	if err != nil {
		return fail("lezen", err)
	}
	var prov AKProxyProvider
	if err := json.Unmarshal(data, &prov); err != nil {
		return fail("lezen", err)
	}
	oldHost, external := prov.Host(), "https://"+domain
	body := akRenameBody(prov, domain)
	if _, err := call(http.MethodPatch, fmt.Sprintf("/providers/proxy/%d/", pk), body); err != nil {
		return fail("provider", err)
	}
	log("Provider %d in Authentik: %s (mode %s)", pk, external, body["mode"])
	slug := prov.AssignedAppSlug
	if slug == "" {
		return nil
	}
	data, err = call(http.MethodGet, "/core/applications/"+url.PathEscape(slug)+"/", nil)
	if err != nil {
		return fail("applicatie lezen", err)
	}
	var app AKApplication
	if err := json.Unmarshal(data, &app); err != nil {
		return fail("applicatie lezen", err)
	}
	patch, newSlug := akAppRenameBody(app, oldHost, domain, st.Domain)
	if len(patch) == 0 {
		return nil
	}
	if _, err := call(http.MethodPatch, "/core/applications/"+url.PathEscape(slug)+"/", patch); err != nil {
		return fail("applicatie", err)
	}
	if newSlug != "" && newSlug != slug {
		if _, err := s.pool.Exec(ctx, `UPDATE publish_hosts SET ak_app_slug = $2 WHERE ak_app_slug = $1`, slug, newSlug); err != nil {
			return err
		}
	}
	for k, v := range patch {
		log("Applicatie %s in Authentik: %s → %v", slug, k, v)
	}
	return nil
}

// akRenameBody is de PATCH van de provider.
func akRenameBody(prov AKProxyProvider, domain string) map[string]any {
	mode := cmp.Or(prov.Mode, "forward_single")
	body := map[string]any{"external_host": "https://" + domain, "mode": mode}
	if mode == "proxy" && prov.InternalHost != "" {
		body["internal_host"] = prov.InternalHost
	}
	if old := prov.Host(); old != "" && prov.Name == "ClusterForge: "+old {
		body["name"] = "ClusterForge: " + domain
	}
	return body
}

// akAppRenameBody is de PATCH van de applicatie, met de nieuwe slug als die
// verandert. Naam en slug alleen als ClusterForge ze uit de oude naam maakte.
func akAppRenameBody(app AKApplication, oldHost, domain, base string) (map[string]any, string) {
	patch := map[string]any{}
	external := "https://" + domain
	if app.MetaLaunchURL == "" || strings.EqualFold(strings.TrimRight(app.MetaLaunchURL, "/"), "https://"+oldHost) {
		if app.MetaLaunchURL != external {
			patch["meta_launch_url"] = external
		}
	}
	label := func(h string) string {
		if base != "" {
			return strings.TrimSuffix(h, "."+strings.ToLower(base))
		}
		return h
	}
	newSlug := ""
	if oldHost != "" {
		oldL, newL := label(oldHost), label(strings.ToLower(domain))
		if app.Slug == slugFor(oldL) && slugFor(newL) != app.Slug && slugFor(newL) != "" {
			newSlug = slugFor(newL)
			patch["slug"] = newSlug
		}
		if app.Name == appName(oldL) && appName(newL) != app.Name {
			patch["name"] = appName(newL)
		}
	}
	return patch, newSlug
}

package httpapi

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/Jonasz1996/clusterforge/internal/audit"
	"github.com/Jonasz1996/clusterforge/internal/auth"
	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
	"github.com/Jonasz1996/clusterforge/internal/meldcentrum"
	"github.com/Jonasz1996/clusterforge/internal/store"
)

// Which accounts and keys exist, who signs in and from which address is for
// administrators, like the list of accounts and the log. The pages that
// everyone reads say how many need attention, without the names.

// attentionAccounts are the lines of What should I do about accounts,
// sign-ins and keys. Their detail names them.
var attentionAccounts = []string{
	"accounts-stale", "accounts-temp-expired", "admins-no-2fa", "break-glass-no-2fa", "break-glass-untested", "login-blocked",
	"api-token-limited", "api-tokens-expiring", "api-tokens-unused", "import-tokens-expiring", "import-tokens-unused", "token-many-ips",
}

// isAdmin reports whether the request comes from an administrator.
func isAdmin(r *http.Request) bool {
	p, _ := principalFrom(r.Context())
	return p.User.Role == store.UserRoleAdmin
}

// attentionFor gives attentionShared as p may read it.
func (s *Server) attentionFor(ctx context.Context, p auth.Principal) ([]gen.AttentionItem, error) {
	items, err := s.attentionShared(ctx)
	if err != nil || p.User.Role == store.UserRoleAdmin {
		return items, err
	}
	for i := range items {
		if slices.Contains(attentionAccounts, items[i].Id) {
			items[i].Detail = ""
		}
	}
	return items, nil
}

// withoutAccounts empties the parts of the week report about accounts,
// sign-ins and keys.
func (r *weekReportOut) withoutAccounts() {
	r.API, r.Logins, r.LoginBlocks = []weekAPIToken{}, []weekLogin{}, weekLoginBlocks{Top: []weekBlockedKey{}}
	r.AdminsNo2FA, r.BreakGlass, r.BreakGlassUntested, r.Accounts = []string{}, []weekLine{}, []string{}, []weekLine{}
}

// accountEvent reports whether an event is about an account, a sign-in or a
// key. A kubeconfig is a key to a cluster in the name of an account.
func accountEvent(action string) bool {
	return slices.ContainsFunc([]string{"auth.", "user.", "api_token.", "security.import_token_", "kube.access_"},
		func(prefix string) bool { return strings.HasPrefix(action, prefix) })
}

// hiddenLines says which lines of the log the reader of a timeline does not
// see: outside, what monitorOutside gives, and for a read-only account also
// the lines about accounts and keys. nil hides nothing.
func hiddenLines(r *http.Request, outside func(audit.Entry) bool) func(audit.Entry) bool {
	if isAdmin(r) {
		return outside
	}
	return func(e audit.Entry) bool { return accountEvent(e.Action) || outside != nil && outside(e) }
}

// hiddenEvents says of which events p does not read the messages; nil for an
// administrator. A message about an account names it. A message of the
// monitoring does not always say which host it is about, so someone with a
// host-group limit reads none of them.
func (s *Server) hiddenEvents(ctx context.Context, p auth.Principal) (func(action string) bool, error) {
	if p.User.Role == store.UserRoleAdmin {
		return nil, nil
	}
	sc, err := s.monitorScopeOf(ctx, p)
	if err != nil || !sc.Restricted() {
		return accountEvent, err
	}
	return func(action string) bool { return accountEvent(action) || monitorEvent(action) }, nil
}

// withoutTitles leaves out the muted titles of the events that hide names.
func withoutTitles(muted []string, hide func(action string) bool) []string {
	return slices.DeleteFunc(slices.Clone(muted), func(key string) bool {
		kind, _, title := strings.Cut(key, "|")
		return title && hide(kind)
	})
}

// withoutProblems leaves out the messages of the events that hide names.
func withoutProblems(list []meldcentrum.Problem, hide func(action string) bool) []meldcentrum.Problem {
	return slices.DeleteFunc(list, func(p meldcentrum.Problem) bool { return hide(p.Event) })
}

// logForViewer gives lines of the log as the timeline shows them to a
// read-only account: nothing about security or the assistant, and not the
// address and session of who did it. hide is what hiddenLines gives.
func logForViewer(list []audit.Entry, hide func(audit.Entry) bool) []audit.Entry {
	list = slices.DeleteFunc(list, func(e audit.Entry) bool {
		c := events.Lookup(e.Action).Category
		return c == events.CategorySecurity || c == events.CategoryAssistant || hide(e)
	})
	for i := range list {
		list[i].IP, list[i].Session = nil, nil
		delete(list[i].Payload, "origin")
	}
	return list
}

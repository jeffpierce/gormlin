package egress

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// InternalPagesSubject is the tool subject a role lists to let its agent
// navigate to the browser's own pages.
const InternalPagesSubject = "browser.internal_pages"

// InternalPageScheme returns the scheme when raw opens one of the browser's
// own pages (chrome://, devtools://, chrome-extension://), also behind view-source:.
func InternalPageScheme(raw string) (string, bool) {
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(text), "view-source:") {
		text = strings.TrimSpace(text[len("view-source:"):])
	}
	u, err := url.Parse(text)
	if err != nil {
		return "", false
	}
	switch s := strings.ToLower(u.Scheme); s {
	case "chrome", "devtools", "chrome-extension":
		return s, true
	}
	return "", false
}

// ToolListAllows reports whether a role's tool list grants subject: "*", the
// subject's family, or the subject itself. A nil list grants every tool.
func ToolListAllows(list *[]string, subject string) bool {
	if list == nil {
		return true
	}
	family, _, _ := strings.Cut(subject, ".")
	for _, item := range *list {
		if item == "*" || item == family || item == subject {
			return true
		}
	}
	return false
}

// CheckInternalPage refuses an agent's navigation to a browser-internal page
// unless the agent's role grants browser.internal_pages. Prime always has every
// tool. tools returns the agent's role tool list (nil: no list).
func (g *Guard) CheckInternalPage(ctx context.Context, agent, raw string, tools func(context.Context, string) (*[]string, error)) error {
	scheme, internal := InternalPageScheme(raw)
	if !internal || agent == string(seam.StandingAgentID) || g.full(ctx) {
		return nil
	}
	if tools == nil {
		return fmt.Errorf("egress: the role of agent %s could not be read for the %s:// check: no role source", agent, scheme)
	}
	list, err := tools(ctx, agent)
	if err != nil {
		return fmt.Errorf("egress: the role of agent %s could not be read for the %s:// check: %w", agent, scheme, err)
	}
	if ToolListAllows(list, InternalPagesSubject) {
		return nil
	}
	return g.refuse(agent, seam.EgressDefault, scheme+"://", "is a browser-internal page and the role lacks "+InternalPagesSubject, "navigation")
}

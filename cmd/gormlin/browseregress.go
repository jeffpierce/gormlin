package main

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// checkAgentDestination applies the agent's egress policy and the
// browser-internal-page rule before an agent-origin navigation reaches the
// adapter. The operator's toolbar and address bar are never filtered. A
// refusal is logged by the guard with the agent, destination and rule.
func (b *browserWiring) checkAgentDestination(ctx context.Context, url string) error {
	origin := tools.OriginFromContext(ctx)
	if b.toolbarOrigin.Kind != "" && origin.Kind == b.toolbarOrigin.Kind {
		return nil
	}
	agent := browserEgressAgent(ctx)
	if b.egress == nil {
		return errors.New("egress: no guard is wired, so the agent's destination cannot be checked")
	}
	if err := b.egress.CheckInternalPage(ctx, agent, url, b.agentTools); err != nil {
		return err
	}
	return b.egress.CheckBrowserDefaultURL(ctx, agent, url)
}

func browserEgressAgent(ctx context.Context) string {
	if agent := tools.ExecutionContextFrom(ctx).StandingAgentID; agent != "" {
		return string(agent)
	}
	return tools.OriginFromContext(ctx).ID
}

// egressErrorCode names the refusal for the receipt: a policy denial or a
// check that could not run.
func egressErrorCode(err error) string {
	var denied *egress.Denied
	if errors.As(err, &denied) {
		return "egress_denied"
	}
	return "egress_check_failed"
}

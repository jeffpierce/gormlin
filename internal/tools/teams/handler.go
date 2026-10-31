package teams

import (
	"context"
	"encoding/json"
	"fmt"

	teamsdomain "github.com/jeffpierce/gormlin/internal/teams"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Poster is the Teams authority as this tool sees it.
type Poster interface {
	PostAsAgent(ctx context.Context, agentID, channelRef, body string) (teamsdomain.AgentPost, error)
}

type Config struct {
	Lifetime context.Context
	Teams    Poster
}

type request struct {
	Channel string `json:"channel"`
	Text    string `json:"text"`
}

type reply struct {
	Posted    bool     `json:"posted"`
	Channel   string   `json:"channel"`
	MessageID string   `json:"message_id"`
	Woken     []string `json:"woken"`
	Failed    []string `json:"not_woken,omitempty"`
	Hop       int      `json:"agent_post_number"`
	MaxHops   int      `json:"agent_posts_allowed_per_operator_post"`
}

// Handler posts as the calling agent. The agent id is the host-stamped
// standing agent of this execution; arguments cannot replace it.
func Handler(cfg Config) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if cfg.Lifetime == nil || cfg.Lifetime.Err() != nil || cfg.Teams == nil {
			return errorResult("Teams is unavailable."), nil
		}
		var p request
		if err := json.Unmarshal(call.Arguments, &p); err != nil {
			return errorResult(`teams takes {"channel": "<channel name>", "text": "<what to post>"}.`), nil
		}
		agent := string(tools.ExecutionContextFrom(ctx).StandingAgentID)
		if agent == "" {
			return errorResult("Teams could not tell which agent is posting."), nil
		}
		post, err := cfg.Teams.PostAsAgent(ctx, agent, p.Channel, p.Text)
		if err != nil {
			return errorResult(fmt.Sprintf("Not posted: %v", err)), nil
		}
		return tools.JSONResult(reply{Posted: true, Channel: post.ChannelName, MessageID: post.MessageID, Woken: post.Woken,
			Failed: post.Failed, Hop: post.Hop, MaxHops: post.MaxHops})
	}
}

func errorResult(message string) tools.ToolResult {
	result := tools.TextResult(message)
	result.IsError = true
	return result
}

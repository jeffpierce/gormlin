package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestAnthropicRelatedGoalReferenceReachesWireWithoutLifecycleAuthorityOrLoggedBody(t *testing.T) {
	for _, state := range []seam.GoalState{seam.GoalPaused, seam.GoalStopped, seam.GoalBlocked} {
		t.Run(string(state), func(t *testing.T) {
			var output bytes.Buffer
			codec := anthropicRequestCodec{maxTokens: 512, logger: slog.New(slog.NewJSONHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))}
			req := seam.DispatchRequest{Command: seam.SendCommand{Input: seam.TextContent("Describe the saved goal.")},
				Binding: seam.BindingCoordinate{VendorModelID: "claude-haiku-5-5"},
				RelatedGoalContext: []seam.GoalReferenceContext{{GoalID: "related", Revision: 7, State: state,
					Spec: seam.GoalSpec{Objective: "PRIVATE_REFERENCE_OBJECTIVE"}}}}
			body, err := codec.EncodeBody(req)
			if err != nil {
				t.Fatal(err)
			}
			facts := inspectAnthropicWireContext(req, body)
			if !facts.RelatedGoalsInSystem || !facts.HostExactSystemBlock || facts.GoalPolicyInSystem {
				t.Fatal("final serialized system lost reference context or claimed an active goal policy")
			}
			var receipt map[string]any
			for _, line := range strings.Split(output.String(), "\n") {
				var record map[string]any
				if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "anthropic final wire host context" {
					receipt = record
				}
			}
			section := provider.RelatedGoalContextInstructions(req.RelatedGoalContext)
			if receipt["related_goal_context_count"] != float64(1) || receipt["related_goal_context_in_system"] != true ||
				receipt["related_goal_context_bytes"] != float64(len(section)) || receipt["related_goal_context_sha256"] != wireContextDigest([]byte(section)) || receipt["host_control_events"] != float64(0) {
				t.Fatal("body-free final-wire receipt lacks exact reference bytes or distinguishes lifecycle control incorrectly")
			}
			if strings.Contains(output.String(), "PRIVATE_REFERENCE_OBJECTIVE") || strings.Contains(output.String(), section) {
				t.Fatal("reference objective or section entered diagnostic output")
			}
		})
	}
}

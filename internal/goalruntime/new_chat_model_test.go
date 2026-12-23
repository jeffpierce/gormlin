package goalruntime

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The failure this guards (ruling gormlin:190, gormlin_bugs:273): a chat made
// with /new, or a chat a goal is moved into, had no model, so Send was
// disabled and the moved goal's own Resume was refused. Both now start on the
// model of the chat the operator (or the goal) came from.
func TestNewChatAndMovedGoalInheritTheSourceChatModel(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	c := conversation.NewStore(h, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err = c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	chat := func(id, from seam.OpaqueID) seam.ConversationCoordinate {
		created, err := c.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: id}, Title: string(id), FromConversationID: from})
		if err != nil {
			t.Fatal(err)
		}
		return created.Conversation
	}
	model := func(id seam.OpaqueID) seam.ConversationModelChoice {
		choice, err := c.ReadConversationModelChoice(ctx, seam.SurfaceEndpoint{}, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		return choice
	}
	empty := chat("empty", "") // Main has no model yet: nothing to inherit
	source := chat("source", "")
	route := seam.RouteModelIntent{AccountID: "acct", RouteInstanceID: "route", RouteTypeID: "type", CredentialReference: "cred",
		BillingLaneID: "lane", VendorModelID: "model-a", ExecutionMode: seam.ExecutionModeOrdinary}
	if _, err = c.SetConversationModelChoice(ctx, seam.SetConversationModelChoiceCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "pick"}, ConversationID: source.ConversationID, RouteModel: route}); err != nil {
		t.Fatal(err)
	}
	named := chat("named", source.ConversationID) // /new from the chat the operator was in
	if got := model(named.ConversationID); got.Source != "saved" || got.RouteModel == nil || !seam.SameRouteModelSelection(*got.RouteModel, route) {
		t.Fatalf("/new chat model = %+v, want the source chat's saved selection", got)
	}
	if _, err = c.PromoteConversation(ctx, seam.PromoteConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "promote"}, ConversationID: named.ConversationID}); err != nil {
		t.Fatal(err)
	}
	unnamed := chat("unnamed", "") // a caller that names no chat: Main (now "named") is the source
	if got := model(unnamed.ConversationID); got.RouteModel == nil || got.RouteModel.VendorModelID != "model-a" {
		t.Fatalf("unnamed new chat model = %+v, want Main's", got)
	}
	if got := model(empty.ConversationID); got.RouteModel != nil {
		t.Fatalf("empty chat should still have no model before the move: %+v", got)
	}

	g := goals.NewStore(h, NewTargetResolver(c), nil)
	g.SetMoveModelChoiceInheritor(c)
	spec := seam.GoalSpec{Objective: "move me", Target: seam.GoalTarget{StandingAgentID: source.StandingAgentID, Original: source}}
	operator := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
	goal, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, operator)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "move", Action: seam.GoalMove, GoalID: goal.GoalID, MoveTo: empty.ConversationID}, operator); err != nil {
		t.Fatal(err)
	}
	if got := model(empty.ConversationID); got.RouteModel == nil || got.RouteModel.VendorModelID != "model-a" {
		t.Fatalf("moved-into chat model = %+v, want the goal's source chat's", got)
	}
	for _, want := range []string{`"cause":"new_chat","from_conversation_id":"` + string(source.ConversationID), `"cause":"goal_move"`, `"reason":"source_has_no_saved_selection"`} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %s", want)
		}
	}
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, "model_choice.inherit") {
			t.Log(line)
		}
	}
}

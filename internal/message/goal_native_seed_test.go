package message

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// nativeSeed is what a chat switched to a native route starts from: the saved
// rows as the new thread receives them, and the current host instructions.
func nativeSeed(t *testing.T, s *seam.GoalExecutionSnapshot, h seam.Transcript) (seed, host string) {
	t.Helper()
	root := t.TempDir()
	for i := range h.Entries {
		h.Entries[i].OperationID = seam.NewOpaqueID()
		reloadGoalFrame(t, root, &h.Entries[i])
	}
	job := &dispatchJob{op: &opState{goalExecution: s}, binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeNativeAgent}}
	req := seam.DispatchRequest{Binding: job.binding, History: h, Command: seam.SendCommand{Input: seam.TextContent("switched")}, GoalInstructions: acceptedGoalInstructions(s)}
	job.setHarnessKeyframe(&req, "[hs fixture]")
	p, err := (&Authority{}).prepareHostContext(context.Background(), job, nil, req, nil)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	history, _ := p.History.NativeSeedHistory()
	for _, entry := range history.Entries {
		for _, block := range entry.Input.Blocks {
			b.WriteString(block.Text)
		}
	}
	return b.String(), provider.HostContextInstructions(p) + currentHost(p)
}

func TestNativeSeedLeavesOutEarlierGoals(t *testing.T) {
	goalA := promptSnapshot()
	afterA := func() seam.Transcript { return retainGoalTurn(goalTurn(t, goalA, seam.Transcript{})) }
	revised := promptSnapshot()
	revised.GoalRevision++
	revised.Spec.Objective = "second objective"
	replaced := promptSnapshot()
	replaced.GoalID, replaced.Spec.Objective = "another", "second objective"

	for name, c := range map[string]struct {
		history seam.Transcript
		now     *seam.GoalExecutionSnapshot
		want    string
	}{
		"stopped":                    {afterA(), nil, ""},
		"stopped, then a turn":       {retainGoalTurn(goalTurn(t, nil, afterA())), nil, ""},
		"revised":                    {afterA(), revised, "second objective"},
		"replaced":                   {afterA(), replaced, "second objective"},
		"replaced, then a turn":      {retainGoalTurn(goalTurn(t, replaced, afterA())), replaced, "second objective"},
		"still active":               {afterA(), goalA, "first objective"},
		"still active, further turn": {retainGoalTurn(goalTurn(t, goalA, afterA())), goalA, "first objective"},
	} {
		t.Run(name, func(t *testing.T) {
			seed, host := nativeSeed(t, c.now, c.history)
			if strings.Contains(seed, "objective") || strings.Contains(seed, "GORMLIN_HOST_GOAL") {
				t.Errorf("the seed carries an earlier goal block: %q", seed)
			}
			if !strings.Contains(seed, "question") || !strings.Contains(seed, "[hs fixture]") {
				t.Errorf("the seed lost the saved turn: %q", seed)
			}
			for _, objective := range []string{"first objective", "second objective"} {
				want := 0
				if objective == c.want {
					want = 1
				}
				if got := strings.Count(host, objective); got != want {
					t.Errorf("host instructions carry %q %d times, want %d", objective, got, want)
				}
			}
		})
	}
}

func TestNativeSeedKeepsOtherHostAppends(t *testing.T) {
	p := goalTurn(t, promptSnapshot(), seam.Transcript{})
	p.HostPromptAppends = append(p.HostPromptAppends,
		seam.HostPromptAppend{Text: "other host context"},
		seam.HostPromptAppend{Text: "goal control", GoalControlCount: 1},
		seam.HostPromptAppend{Text: "related goal", RelatedGoalDigest: "digest"},
		// A row saved before the mark: treated as it was.
		seam.HostPromptAppend{Text: goalHeader + "old]\nunmarked goal"})
	seed, _ := nativeSeed(t, nil, retainGoalTurn(p))
	for _, want := range []string{"other host context", "goal control", "related goal", "unmarked goal"} {
		if strings.Count(seed, want) != 1 {
			t.Errorf("the seed carries %q %d times, want once", want, strings.Count(seed, want))
		}
	}
}

// The line that ends an unmarked goal must reach the seed with that goal.
func TestNativeSeedEndsAnUnmarkedGoal(t *testing.T) {
	h := retainGoalTurn(goalTurn(t, promptSnapshot(), seam.Transcript{}))
	h.Entries[0].HostPromptAppends[0].GoalPrompt = false
	seed, _ := nativeSeed(t, nil, retainGoalTurn(goalTurn(t, nil, h)))
	if !strings.Contains(seed, "first objective") || !strings.Contains(seed, "no longer applies") {
		t.Errorf("an unmarked goal reached the seed without its ending: %q", seed)
	}
}

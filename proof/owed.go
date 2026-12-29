package main

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"os"
)

func main() {
	h, err := homes.Open(os.Args[1], nil)
	if err != nil {
		panic(err)
	}
	defer h.Close()
	s := goals.NewStore(h, nil, nil)
	apply := func(c seam.GoalCommand) seam.GoalReceipt {
		c.SchemaVersion = seam.SchemaGoalsApply
		c.CommandID = seam.NewOpaqueID()
		r, err := s.ApplyGoal(context.Background(), c, seam.GoalCommandContext{PrincipalID: "proof", Actor: seam.GoalActorOperator, DirectHumanRequest: true})
		if err != nil {
			panic(err)
		}
		return r
	}
	for _, state := range []string{"completed", "active"} {
		spec := seam.GoalSpec{Objective: "Synthetic " + state, Target: seam.GoalTarget{StandingAgentID: "agent:prime:main", Original: seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: "agent:prime:main", HeadID: seam.NewOpaqueID()}}}
		r := apply(seam.GoalCommand{Action: seam.GoalCreate, Spec: &spec})
		if state == "completed" {
			apply(seam.GoalCommand{GoalID: r.GoalID, GoalRevision: r.Revision, Action: seam.GoalComplete, Completion: &seam.GoalCompletion{Summary: "done before the runtime wrote its first accounting"}})
		}
		fmt.Println("main wrote", state, r.GoalID)
	}
}

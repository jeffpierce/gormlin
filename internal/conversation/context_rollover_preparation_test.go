package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRolloverPreparationStampsTheSavedResultRow(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	id, operation, origin := seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: seam.NewOpaqueID(), ReceiptID: seam.NewOpaqueID(), ResultSequence: 1, ChildWorkOriginID: origin,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: operation, ReceiptID: seam.NewOpaqueID()}, Outcome: seam.OutcomeCompleted}
	st.mu.Lock()
	st.results[obs.ResultID] = obs
	st.mu.Unlock()
	hub.mu.Lock()
	hub.rollovers[id] = &rolloverRecord{view: seam.ContextRollover{CommandID: id, Phase: "started"},
		start: seam.ContextRolloverStart{CommandID: id, SourceOperationID: operation}, preparing: true}
	hub.rolloverOrder = append(hub.rolloverOrder, id)
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		delete(hub.rollovers, id)
		for i, candidate := range hub.rolloverOrder {
			if candidate == id {
				hub.rolloverOrder = append(hub.rolloverOrder[:i], hub.rolloverOrder[i+1:]...)
				break
			}
		}
		hub.mu.Unlock()
	})
	if err := s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin}}); err != nil {
		t.Fatal(err)
	}
	if err := s.recordChildResultDurable(obs); err != nil {
		t.Fatal(err)
	}
	if err := s.PreparePendingContextRollovers(ctx); err != nil {
		t.Fatal(err)
	}
	if got, marked := s.ChildResultCloseoutRollover(obs.ResultID); !marked || got != id {
		t.Fatalf("projection did not adopt saved marker: %s %v", got, marked)
	}
	job, _, err := h.Jobs.ReadRetained(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil || len(rec.Results) != 1 || rec.Results[0].CloseoutRolloverCommandID != id {
		t.Fatalf("retained closeout: %+v, %v", rec.Results, err)
	}
}

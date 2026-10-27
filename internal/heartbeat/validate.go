package heartbeat

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Retired ledger migrations. The tables are gone; these stay only so the
// composition root and old tests still compile until wave C deletes them. They
// carry no SQL and create nothing.
const MigrationVersion = 56
const RouteModelMigrationVersion = 65

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "heartbeat-retired"}
}

func RouteModelMigration() ledger.Migration {
	return ledger.Migration{Version: RouteModelMigrationVersion, Name: "heartbeat-route-model-retired"}
}

func validID(id seam.OpaqueID) bool { return id != "" && len(id) <= maxIdentitySize }

func validCoordinate(c seam.ConversationCoordinate, agent seam.OpaqueID) bool {
	return validID(c.ConversationID) && validID(c.StandingAgentID) && c.StandingAgentID == agent && validID(c.HeadID) && c.Generation >= 0
}

func validBinding(b seam.WorkBindingIntent) bool {
	return validID(b.ModelBindingID) && validID(b.AccountID) && validID(b.RouteInstanceID) && validID(b.RouteTypeID) &&
		b.VendorModelID != "" && len(b.VendorModelID) <= maxIdentitySize && b.ExecutionMode.Valid() &&
		validID(seam.OpaqueID(b.CredentialReferenceID)) && validID(b.CredentialSourceID) && validID(b.BillingLaneID)
}

func validRouteModel(choice *seam.RouteModelCoordinate) bool {
	return choice != nil && choice.RouteModelIntent.Complete() && choice.ProvenanceValid() &&
		len(choice.VendorModelID) <= maxIdentitySize
}

func validSelection(binding seam.WorkBindingIntent, choice *seam.RouteModelCoordinate) bool {
	// A schedule's route is historical provenance only. The shared inbox
	// resolves the conversation's current choice when this occurrence runs.
	if binding == (seam.WorkBindingIntent{}) && choice == nil {
		return true
	}
	if choice == nil {
		return validBinding(binding)
	}
	return binding == (seam.WorkBindingIntent{}) && validRouteModel(choice)
}

func validateScheduleInput(agent seam.OpaqueID, destination seam.ConversationCoordinate, binding seam.WorkBindingIntent, route *seam.RouteModelCoordinate, revision uint64, interval int64, prompt seam.Content, due time.Time) error {
	if !validID(agent) || !validCoordinate(destination, agent) || !validSelection(binding, route) || revision == 0 || interval < 30 || interval > 365*24*60*60 || due.IsZero() {
		return errors.New("heartbeat: schedule coordinates are invalid")
	}
	raw, err := json.Marshal(prompt)
	if err != nil || len(raw) == 0 || len(raw) > maxPromptBytes {
		return errors.New("heartbeat: prompt exceeds the 64 KiB bound")
	}
	if len(prompt.Blocks) == 0 {
		return errors.New("heartbeat: prompt is empty")
	}
	return nil
}

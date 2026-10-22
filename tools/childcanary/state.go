package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type savedState struct {
	Schema         string                    `json:"schema"`
	LedgerIdentity string                    `json:"ledger_identity"`
	Producer       seam.WorkProducerIdentity `json:"producer"`
	ProducerRev    int64                     `json:"producer_revision"`
	Parent         seam.ConversationMutation `json:"parent"`
	ParentEndpoint seam.SurfaceEndpoint      `json:"parent_endpoint"`
	Binding        seam.WorkBindingIntent    `json:"binding"`
	ConfigRevision uint64                    `json:"config_revision"`
	Commands       []seam.ChildCreateCommand `json:"commands"`
	Admissions     []seam.ChildAdmission     `json:"admissions"`
}

type wakeProducerState struct {
	HasOriginalAttachment bool                      `json:"has_original_attachment"`
	Identity              seam.WorkProducerIdentity `json:"identity"`
	Revision              int64                     `json:"revision"`
	Attachment            seam.AttachmentCoordinate `json:"attachment"`
	Endpoint              seam.SurfaceEndpoint      `json:"endpoint"`
}

type savedWakeState struct {
	Schema         string                    `json:"schema"`
	LedgerIdentity string                    `json:"ledger_identity"`
	Parent         seam.ConversationMutation `json:"parent"`
	Binding        seam.WorkBindingIntent    `json:"binding"`
	ConfigRevision uint64                    `json:"config_revision"`
	Producers      []wakeProducerState       `json:"producers"`
	Commands       []seam.WakeCreateCommand  `json:"commands"`
	Admissions     []seam.WakeAdmission      `json:"admissions"`
}

func writeState(root string, state savedState) error {
	if state.Schema == "" {
		state.Schema = stateSchema
	}
	return writeBounded(filepath.Join(root, stateName), state)
}

func readState(root string) (savedState, error) {
	var state savedState
	if err := readBounded(filepath.Join(root, stateName), &state); err != nil {
		return state, fmt.Errorf("read canary state: %w", err)
	}
	if state.Schema != stateSchema || state.LedgerIdentity == "" || state.Producer.ResourceID == "" || state.ParentEndpoint.EndpointID == "" || len(state.Commands) != len(state.Admissions) || len(state.Admissions) == 0 {
		return state, errors.New("canary state is incomplete or has an unsupported schema")
	}
	return state, nil
}

func writeWakeState(root string, state savedWakeState) error {
	if state.Schema == "" {
		state.Schema = stateSchema
	}
	return writeBounded(filepath.Join(root, wakeStateName), state)
}

func readWakeState(root string) (savedWakeState, error) {
	var state savedWakeState
	if err := readBounded(filepath.Join(root, wakeStateName), &state); err != nil {
		return state, fmt.Errorf("read wake canary state: %w", err)
	}
	if state.Schema != stateSchema || state.LedgerIdentity == "" || len(state.Producers) != 2 || len(state.Commands) != len(state.Admissions) || len(state.Admissions) != 2 || state.Producers[0].Endpoint.EndpointID == "" || state.Producers[1].Endpoint.EndpointID == "" {
		return state, errors.New("wake canary state is incomplete or has an unsupported schema")
	}
	return state, nil
}

func writeBounded(path string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(raw) > 2*1024*1024 {
		return fmt.Errorf("%s exceeds 2 MiB", filepath.Base(path))
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

func readBounded(path string, dst any) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if info.Size() > 2*1024*1024 {
		return fmt.Errorf("%s exceeds 2 MiB", filepath.Base(path))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

// parentResourceValidator proves the producer from its real catalog receipt
// inside the admission WriteTx. It does no provider/filesystem/network work.
func parentResourceValidator(ctx context.Context, tx *ledger.WriteTx, identity seam.WorkProducerIdentity, expectedRevision int64) error {
	if tx == nil || identity.ResourceID == "" || identity.PrincipalID == "" || identity.ConversationID == "" || identity.StandingAgentID == "" || expectedRevision <= 0 {
		return errors.New("childcanary: invalid producer resource identity")
	}
	var commandID, action, operationID, traceID, receiptID, endpointID, conversationID, raw string
	err := tx.QueryRow(ctx, `SELECT command_id,action,operation_id,trace_id,receipt_id,endpoint_id,conversation_id,result_json FROM conversation_actions WHERE receipt_id=?`, string(identity.ResourceID)).Scan(&commandID, &action, &operationID, &traceID, &receiptID, &endpointID, &conversationID, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return errors.New("childcanary: producer receipt is missing")
	}
	if err != nil {
		return err
	}
	wantAction := ""
	switch identity.Kind {
	case "conversation.new.receipt":
		wantAction = "new"
	case "conversation.resume.receipt":
		wantAction = "resume"
	default:
		return errors.New("childcanary: unsupported producer receipt kind")
	}
	if action != wantAction || receiptID != string(identity.ResourceID) || conversationID != string(identity.ConversationID) || commandID == "" || operationID == "" || traceID == "" || endpointID == "" {
		return errors.New("childcanary: producer receipt does not name the parent resource")
	}
	var mutation seam.ConversationMutation
	if err := json.Unmarshal([]byte(raw), &mutation); err != nil {
		return fmt.Errorf("childcanary: decode parent receipt: %w", err)
	}
	if mutation.ReceiptID != identity.ResourceID || mutation.Conversation != (seam.ConversationCoordinate{ConversationID: identity.ConversationID, StandingAgentID: identity.StandingAgentID, HeadID: mutation.Conversation.HeadID, Generation: mutation.Conversation.Generation}) || mutation.CatalogRevision != expectedRevision {
		return errors.New("childcanary: parent receipt coordinate or producer revision changed")
	}
	var principal string
	if err := tx.QueryRow(ctx, `SELECT principal_id FROM conversation_principals WHERE singleton=1`).Scan(&principal); err != nil {
		return err
	}
	if principal != string(identity.PrincipalID) {
		return errors.New("childcanary: producer principal is not the ledger principal")
	}
	var standing string
	if err := tx.QueryRow(ctx, `SELECT standing_agent_id FROM conversations WHERE conversation_id=?`, string(identity.ConversationID)).Scan(&standing); err != nil {
		return err
	}
	if standing != string(identity.StandingAgentID) {
		return errors.New("childcanary: parent standing agent changed")
	}
	return nil
}

func parentCoordinate(m seam.ConversationMutation) seam.ConversationCoordinate { return m.Conversation }

func producerFor(p *profile, lifetime context.Context, identity seam.WorkProducerIdentity, revision int64) (*conversation.WorkProducer, error) {
	validator := func(ctx context.Context, tx *ledger.WriteTx, got seam.WorkProducerIdentity, rev int64) error {
		if got != identity || rev != revision {
			return errors.New("childcanary: producer identity or revision changed")
		}
		return parentResourceValidator(ctx, tx, got, rev)
	}
	tx, err := p.ledger.BeginWrite(p.ctx)
	if err != nil {
		return nil, fmt.Errorf("validate saved producer resource: %w", err)
	}
	if err = validator(p.ctx, tx, identity, revision); err != nil {
		_ = tx.Rollback()
		return nil, fmt.Errorf("validate saved producer resource: %w", err)
	}
	if err = tx.Rollback(); err != nil {
		return nil, fmt.Errorf("close producer validation transaction: %w", err)
	}
	return p.store.NewWorkProducer(lifetime, identity, validator)
}

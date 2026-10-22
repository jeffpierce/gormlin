package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	modelChoiceConversationAction = "conversation-model-choice-set"
	modelChoiceDefaultAction      = "principal-model-choice-default-set"
)

type modelChoiceScope struct {
	conversationID     seam.OpaqueID
	attachmentID       seam.OpaqueID
	attachmentRevision int64
}

func (scope modelChoiceScope) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		ConversationID     seam.OpaqueID `json:"conversation_id,omitempty"`
		AttachmentID       seam.OpaqueID `json:"attachment_id,omitempty"`
		AttachmentRevision int64         `json:"attachment_revision,omitempty"`
	}{scope.conversationID, scope.attachmentID, scope.attachmentRevision})
}

type modelChoiceSelection struct {
	AccountID           seam.OpaqueID              `json:"account_id"`
	RouteInstanceID     seam.OpaqueID              `json:"route_instance_id"`
	RouteTypeID         seam.OpaqueID              `json:"route_type_id"`
	CredentialReference seam.CredentialReferenceID `json:"credential_reference_id"`
	BillingLaneID       seam.OpaqueID              `json:"billing_lane_id"`
	VendorModelID       string                     `json:"vendor_model_id"`
	ExecutionMode       seam.ExecutionMode         `json:"execution_mode"`
	ExplicitUnverified  bool                       `json:"explicit_unverified,omitempty"`
}

func selectionOf(choice seam.RouteModelIntent) modelChoiceSelection {
	return modelChoiceSelection{AccountID: choice.AccountID, RouteInstanceID: choice.RouteInstanceID,
		RouteTypeID: choice.RouteTypeID, CredentialReference: choice.CredentialReference,
		BillingLaneID: choice.BillingLaneID, VendorModelID: choice.VendorModelID,
		ExecutionMode: choice.ExecutionMode, ExplicitUnverified: choice.ExplicitUnverified}
}

func modelChoiceDigest(action string, owner seam.CatalogActionOwner, scope modelChoiceScope, choice seam.RouteModelIntent, effort ...*string) (string, error) {
	var override *string
	if len(effort) > 0 {
		override = effort[0]
	}
	body, err := json.Marshal(struct {
		Action   string               `json:"action"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
		Scope    modelChoiceScope     `json:"scope"`
		Choice   modelChoiceSelection `json:"choice"`
		Effort   *string              `json:"effort,omitempty"`
	}{Action: action, Endpoint: owner.Endpoint, Scope: scope, Choice: selectionOf(choice), Effort: override})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func readModelChoiceCommandAck(ctx context.Context, tx *ledger.WriteTx, action string, owner seam.CatalogActionOwner,
	scope modelChoiceScope, choice seam.RouteModelIntent, effort ...*string) (string, bool, error) {
	if owner.CommandID == "" {
		return "", false, catalogError(seam.CodeConversationActionConflict, "command_missing", "A model choice requires a command identity.")
	}
	if _, err := endpointStateTx(ctx, tx, owner.Endpoint); err != nil {
		return "", false, err
	}
	digest, err := modelChoiceDigest(action, owner, scope, choice, effort...)
	if err != nil {
		return "", false, err
	}
	var oldAction, oldDigest, principal, endpoint string
	var endpointGeneration int64
	var oldConversation, oldAttachment sql.NullString
	var oldAttachmentRevision sql.NullInt64
	var result string
	err = tx.QueryRow(ctx, `SELECT action,request_digest,principal_id,endpoint_id,endpoint_generation,
		conversation_id,attachment_id,attachment_revision,result_json
		FROM conversation_model_choice_commands WHERE command_id=?`, string(owner.CommandID)).Scan(
		&oldAction, &oldDigest, &principal, &endpoint, &endpointGeneration,
		&oldConversation, &oldAttachment, &oldAttachmentRevision, &result)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	conversationMatches := (!oldConversation.Valid && scope.conversationID == "") ||
		(oldConversation.Valid && oldConversation.String == string(scope.conversationID))
	attachmentMatches := (!oldAttachment.Valid && scope.attachmentID == "") ||
		(oldAttachment.Valid && oldAttachment.String == string(scope.attachmentID))
	attachmentRevisionMatches := (!oldAttachmentRevision.Valid && scope.attachmentRevision == 0) ||
		(oldAttachmentRevision.Valid && oldAttachmentRevision.Int64 == scope.attachmentRevision)
	if oldAction != action || oldDigest != digest || principal != string(owner.Endpoint.PrincipalID) ||
		endpoint != string(owner.Endpoint.EndpointID) || endpointGeneration != owner.Endpoint.Generation ||
		!conversationMatches || !attachmentMatches || !attachmentRevisionMatches {
		return "", false, catalogError(seam.CodeConversationActionConflict, "command_changed", "This command identity already records a different model choice.")
	}
	return result, true, nil
}

func rejectModelChoiceCommandCollision(ctx context.Context, tx *ledger.WriteTx, commandID seam.OpaqueID) error {
	var used int
	err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM operations WHERE command_id=?) +
		(SELECT count(*) FROM dispatch_intents WHERE command_id=?) +
		(SELECT count(*) FROM conversation_actions WHERE command_id=?)`,
		string(commandID), string(commandID), string(commandID)).Scan(&used)
	if err != nil {
		return err
	}
	if used != 0 {
		return catalogError(seam.CodeConversationActionConflict, "command_used_by_operation", "This command identity already belongs to another action or message operation.")
	}
	return nil
}

func insertModelChoiceCommandAck(ctx context.Context, tx *ledger.WriteTx, action string, owner seam.CatalogActionOwner,
	scope modelChoiceScope, choice seam.RouteModelIntent, result []byte, effort ...*string) error {
	digest, err := modelChoiceDigest(action, owner, scope, choice, effort...)
	if err != nil {
		return err
	}
	var conversationID, attachmentID any
	var attachmentRevision any
	if scope.conversationID != "" {
		conversationID = string(scope.conversationID)
	}
	if scope.attachmentID != "" {
		attachmentID, attachmentRevision = string(scope.attachmentID), scope.attachmentRevision
	}
	_, err = tx.Exec(ctx, `INSERT INTO conversation_model_choice_commands(
		command_id,action,request_digest,principal_id,endpoint_id,endpoint_generation,
		conversation_id,attachment_id,attachment_revision,result_json,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(owner.CommandID), action, digest, string(owner.Endpoint.PrincipalID),
		string(owner.Endpoint.EndpointID), owner.Endpoint.Generation, conversationID, attachmentID,
		attachmentRevision, string(result), time.Now().UTC().Format(time.RFC3339Nano))
	return err
}

func modelDefaultRevisionTx(ctx context.Context, tx *ledger.WriteTx, principal seam.OpaqueID) (int64, error) {
	var revision int64
	err := tx.QueryRow(ctx, `SELECT revision FROM model_choice_defaults WHERE principal_id=?`, string(principal)).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return revision, err
}

func routeModelIntentPointer(choice seam.RouteModelIntent) *seam.RouteModelIntent {
	copy := choice
	return &copy
}

func (s *Store) logModelChoiceCommand(commandID seam.OpaqueID, action string, endpoint seam.SurfaceEndpoint,
	conversationID seam.OpaqueID, choice seam.RouteModelIntent, revision int64, replay bool) {
	s.log.Info("conversation.model_choice.command", "module", "conversation", "command_id", commandID,
		"action", action, "principal_id", endpoint.PrincipalID, "endpoint_id", endpoint.EndpointID,
		"conversation_id", conversationID, "account_id", choice.AccountID, "route_instance_id", choice.RouteInstanceID,
		"billing_lane_id", choice.BillingLaneID, "vendor_model_id", choice.VendorModelID,
		"revision", revision, "replay", replay)
}

func (s *Store) logModelChoiceCommandFailure(commandID seam.OpaqueID, action string, endpoint seam.SurfaceEndpoint,
	conversationID seam.OpaqueID, choice seam.RouteModelIntent, revision int64, err error) {
	code, cause := seam.CodeProtocolUnqualified, "unclassified"
	var typed seam.TypedError
	if errors.As(err, &typed) {
		code = typed.Code
		if typed.UnderlyingCause.Type != "" {
			cause = typed.UnderlyingCause.Type
		} else {
			cause = string(typed.Code)
		}
	}
	fields := []any{"module", "conversation", "command_id", commandID, "action", action,
		"principal_id", endpoint.PrincipalID, "endpoint_id", endpoint.EndpointID,
		"conversation_id", conversationID, "account_id", choice.AccountID,
		"route_instance_id", choice.RouteInstanceID, "billing_lane_id", choice.BillingLaneID,
		"vendor_model_id", choice.VendorModelID, "code", code, "cause", cause}
	if revision > 0 {
		fields = append(fields, "revision", revision)
	}
	s.log.Warn("conversation.model_choice.command_failed", fields...)
}

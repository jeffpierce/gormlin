package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/onboardinglocal"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.OnboardingLocalModelsSchema] = struct{}{}
	schemaTable[KindCommand][seam.OnboardingLocalModelsSchema] = struct{}{}
	schemaTable[KindReply][seam.OnboardingLocalModelsSchema] = struct{}{}
}

type localModelQuery struct {
	Action         string `json:"action"`
	OperationID    string `json:"operation_id,omitempty"`
	ModelBindingID string `json:"model_binding_id,omitempty"`
}

type localModelCommand struct {
	Action           string `json:"action"`
	CommandID        string `json:"command_id,omitempty"`
	OperationID      string `json:"operation_id,omitempty"`
	ModelBindingID   string `json:"model_binding_id,omitempty"`
	ExpectedRevision uint64 `json:"expected_revision,omitempty"`
	Model            string `json:"model,omitempty"`
}

func (r *Router) routeOnboardingLocal(env Envelope, deps Deps, log *slog.Logger) {
	if deps.OnboardingLocal == nil || deps.Endpoint == nil || deps.Endpoint.EndpointID == "" || deps.Endpoint.PrincipalID == "" || deps.Endpoint.Generation < 1 || deps.OnboardingLocal.Owner() != deps.Endpoint.PrincipalID {
		r.replyError(env, seam.CodeRouteUnavailable, "Local model onboarding is unavailable for this host endpoint.", log)
		return
	}
	lane := seam.LaneDiagnostic
	var query localModelQuery
	var command localModelCommand
	if env.Kind == KindQuery {
		if !decodeLocal(env.Payload, &query) || (query.Action != "read" && query.Action != "read_setup") || (query.Action == "read_setup" && query.ModelBindingID != "") {
			r.replyError(env, seam.CodeProtocolUnqualified, "Local model query requires action read or read_setup.", log)
			return
		}
	} else if env.Kind == KindCommand {
		if !decodeLocal(env.Payload, &command) || (command.Action != "pull" && command.Action != "cancel" && command.Action != "install_and_pull_embedding") {
			r.replyError(env, seam.CodeProtocolUnqualified, "Local model command requires pull, cancel, or install_and_pull_embedding.", log)
			return
		}
		lane = seam.LaneCommand
		if command.Action == "pull" && (command.CommandID == "" || command.Model == "" || command.ExpectedRevision == 0) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Pull requires command_id, expected_revision, and model.", log)
			return
		}
		if command.Action == "cancel" && command.OperationID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Cancel requires operation_id.", log)
			return
		}
		if command.Action == "install_and_pull_embedding" && (command.CommandID == "" || command.Model != "" || command.ModelBindingID != "" || command.ExpectedRevision != 0) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Embedding setup accepts command_id only.", log)
			return
		}
	} else {
		r.replyError(env, seam.CodeBridgeUnknownSchema, "Local model schema does not accept this message kind.", log)
		return
	}
	if deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Host admission lanes are unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecovery(lane, env.CorrelationID, func(ctx context.Context) {
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var snapshot seam.LocalModelSnapshot
		var err error
		if env.Kind == KindQuery {
			if query.Action == "read_setup" {
				snapshot, err = deps.OnboardingLocal.ReadSetup(readCtx, query.OperationID)
			} else {
				snapshot, err = deps.OnboardingLocal.Read(readCtx, query.OperationID, query.ModelBindingID)
			}
		} else if command.Action == "pull" {
			snapshot, err = deps.OnboardingLocal.StartPull(readCtx, command.CommandID, command.ExpectedRevision, command.Model, command.ModelBindingID)
		} else if command.Action == "install_and_pull_embedding" {
			snapshot, err = deps.OnboardingLocal.StartEmbeddingSetup(readCtx, command.CommandID)
		} else {
			snapshot, err = deps.OnboardingLocal.Cancel(readCtx, command.OperationID)
		}
		if err != nil {
			code, message := localModelError(err)
			r.replyError(env, code, message, log)
			return
		}
		kind, payload := Outbound(KindReply, seam.OnboardingLocalModelsSchema, env.CorrelationID, snapshot)
		r.post(kind, payload, env.CorrelationID)
		log.Info("onboarding local model bridge reply", "action", actionName(env.Kind, command.Action), "inventory_observed", snapshot.InventoryObserved, "inventory_error", snapshot.InventoryError)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func decodeLocal(raw []byte, target any) bool {
	if len(raw) > 4096 {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

func localModelError(err error) (seam.Code, string) {
	var typed *onboardinglocal.Error
	if errors.As(err, &typed) {
		switch typed.Cause {
		case "configuration_stale", "configuration_changed":
			return seam.CodeConfigStale, typed.Message
		case "invalid_request", "invalid_endpoint":
			return seam.CodeProtocolUnqualified, typed.Message
		case "command_conflict":
			return seam.CodeConfigConflict, typed.Message
		case "target_mismatch":
			return seam.CodeConfigConflict, typed.Message
		}
	}
	return seam.CodeRouteUnavailable, err.Error()
}

func actionName(kind Kind, command string) string {
	if kind == KindQuery {
		return "read"
	}
	return command
}

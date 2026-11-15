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

type (
	localModelQuery   = seam.LocalModelQuery
	localModelCommand = seam.LocalModelCommand
)

func (r *Router) routeOnboardingLocal(env Envelope, deps Deps, log *slog.Logger) {
	if deps.OnboardingLocal == nil || deps.Endpoint == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Local model onboarding is unavailable for this host endpoint.", log)
		return
	}
	lane := seam.LaneDiagnostic
	var query localModelQuery
	var command localModelCommand
	if env.Kind == KindQuery {
		if !decodeLocal(env.Payload, &query) || (query.Action != "read" && query.Action != "read_setup" && query.Action != "list_setup_jobs") || ((query.Action == "read_setup" || query.Action == "list_setup_jobs") && query.ModelBindingID != "") || (query.Action == "list_setup_jobs" && (query.OperationID != "" || query.Limit < 0)) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Local model query requires a valid read, read_setup, or list_setup_jobs request.", log)
			return
		}
	} else if env.Kind == KindCommand {
		if !decodeLocal(env.Payload, &command) || (command.Action != "pull" && command.Action != "cancel" && command.Action != "cancel_setup" && command.Action != "install_and_pull_embedding" && command.Action != "acknowledge_setup_outcome" && command.Action != "retry_setup_persistence" && command.Action != "recover_setup_process" && command.Action != "check_owned_process_cleanup") {
			r.replyError(env, seam.CodeProtocolUnqualified, "Local model command requires a supported action.", log)
			return
		}
		lane = seam.LaneCommand
		if command.Action == "pull" && (command.CommandID == "" || command.Model == "") {
			r.replyError(env, seam.CodeProtocolUnqualified, "Pull requires command_id and model.", log)
			return
		}
		if (command.Action == "cancel" || command.Action == "cancel_setup") && command.OperationID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Cancel requires operation_id.", log)
			return
		}
		if (command.Action == "acknowledge_setup_outcome" || command.Action == "retry_setup_persistence" || command.Action == "recover_setup_process" || command.Action == "check_owned_process_cleanup") && (command.JobID == "" || command.ExpectedVersion == "") {
			r.replyError(env, seam.CodeProtocolUnqualified, "Setup recovery requires an exact job and its observed version.", log)
			return
		}
		if command.Action == "recover_setup_process" && (command.ResourceID == "" || command.CommandID == "") {
			r.replyError(env, seam.CodeProtocolUnqualified, "Process recovery requires an exact resource and command id.", log)
			return
		}
		if command.Action == "check_owned_process_cleanup" && command.ResourceID == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "A cleanup check requires an exact resource.", log)
			return
		}
		if command.Action == "install_and_pull_embedding" && (command.CommandID == "" || command.Model != "" || command.ModelBindingID != "" ||
			command.SetupAction == "" || command.ExpectedConfigRevision == 0 || command.ExpectedEndpoint == "" || command.ExpectedModel == "") {
			r.replyError(env, seam.CodeProtocolUnqualified, "Embedding setup requires command_id and the observed setup action and target.", log)
			return
		}
	} else {
		r.replyError(env, seam.CodeBridgeUnknownSchema, "Local model schema does not accept this message kind.", log)
		return
	}
	setupRequest := query.Action == "read_setup" || query.Action == "list_setup_jobs" || command.Action == "install_and_pull_embedding" || command.Action == "cancel_setup" || command.Action == "acknowledge_setup_outcome" || command.Action == "retry_setup_persistence" || command.Action == "recover_setup_process" || command.Action == "check_owned_process_cleanup"
	setupOwner, hasSetupOwner := deps.OnboardingLocal.(seam.OnboardingEmbeddingSetupOwner)
	principal := deps.Endpoint.PrincipalID
	if setupRequest && (!hasSetupOwner || principal == "") {
		r.replyError(env, seam.CodeRouteUnavailable, "Embedding setup requires an identified operator and its durable owner.", log)
		return
	}
	if deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Host admission lanes are unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(lane, env, func(ctx context.Context) {
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var snapshot seam.LocalModelSnapshot
		var reply any
		var err error
		if env.Kind == KindQuery {
			if query.Action == "list_setup_jobs" {
				reply, err = setupOwner.ListSetupJobsForPrincipal(readCtx, principal, query.Cursor, query.Limit)
			} else if query.Action == "read_setup" {
				snapshot, err = setupOwner.ReadSetupForPrincipal(readCtx, principal, query.OperationID)
			} else {
				snapshot, err = deps.OnboardingLocal.Read(readCtx, query.OperationID, query.ModelBindingID)
			}
		} else if command.Action == "acknowledge_setup_outcome" {
			reply, err = setupOwner.AcknowledgeSetupJob(readCtx, principal, command.JobID, command.ExpectedVersion)
		} else if command.Action == "retry_setup_persistence" {
			reply, err = setupOwner.RetrySetupPersistence(readCtx, principal, command.JobID, command.ExpectedVersion)
		} else if command.Action == "recover_setup_process" {
			reply, err = setupOwner.RecoverSetupProcess(readCtx, principal, command.JobID, command.ResourceID, command.ExpectedVersion, command.CommandID)
		} else if command.Action == "check_owned_process_cleanup" {
			reply, err = setupOwner.CheckOwnedProcessCleanup(readCtx, principal, command.JobID, command.ResourceID, command.ExpectedVersion)
		} else if command.Action == "pull" {
			snapshot, err = deps.OnboardingLocal.StartPull(readCtx, command.CommandID, command.Model, command.ModelBindingID)
		} else if command.Action == "install_and_pull_embedding" {
			snapshot, err = setupOwner.StartEmbeddingSetupForPrincipal(readCtx, principal, command.CommandID, seam.LocalModelSetupConsent{
				Action: command.SetupAction, ConfigRevision: command.ExpectedConfigRevision,
				Endpoint: command.ExpectedEndpoint, Model: command.ExpectedModel})
		} else if command.Action == "cancel_setup" {
			snapshot, err = setupOwner.CancelSetupForPrincipal(readCtx, principal, command.OperationID)
		} else {
			snapshot, err = deps.OnboardingLocal.Cancel(readCtx, command.OperationID)
		}
		if err != nil {
			code, message := localModelError(err)
			r.replyError(env, code, message, log)
			return
		}
		if reply == nil {
			reply = snapshot
		}
		kind, payload := OutboundWire(KindReply, seam.OnboardingLocalModelsSchema, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
		log.Info("onboarding local model bridge reply", "action", actionName(env.Kind, string(command.Action)), "inventory_observed", snapshot.InventoryObserved, "inventory_error", snapshot.InventoryError)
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
		case "setup_recovery_required":
			return seam.CodeSetupRecoveryRequired, typed.Message
		case "setup_recovery_other_operator":
			return seam.CodeSetupRecoveryOtherOperator, typed.Message
		case "configuration_stale", "configuration_changed":
			return seam.CodeConfigStale, typed.Message
		case "invalid_request", "invalid_endpoint":
			return seam.CodeProtocolUnqualified, typed.Message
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

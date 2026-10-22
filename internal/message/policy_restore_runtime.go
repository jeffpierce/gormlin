package message

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) restorePolicyDefinitions(ctx context.Context, job *dispatchJob, state policyCheckpointState) error {
	command := job.cmd
	definition, failure := a.resolveStandingAgent(ctx, job.op.configRevision, &command)
	if failure != nil {
		return *failure
	}
	if !policyJSONEqual(acceptedStandingAgent(definition), job.policyAccepted.AgentDefinition) {
		return errors.New("message: restored standing instructions differ from original accepted references")
	}
	job.agentDefinition = definition
	definitions, err := json.Marshal(job.hostDefinitions)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(definitions)
	if hex.EncodeToString(digest[:]) != state.HostDefinitionsDigest {
		return errors.New("message: original policy tool catalog is unavailable in this host")
	}
	job.skills = nil
	if a.readSkillCatalog != nil {
		catalog, err := a.readSkillCatalog(ctx, job.op.configRevision)
		if err != nil {
			return err
		}
		job.skills = seam.CloneSkillCatalog(catalog)
	}
	actual := ""
	if job.skills != nil {
		actual = job.skills.Digest
	}
	if actual != state.SkillCatalogDigest {
		return errors.New("message: original policy skill catalog is unavailable")
	}
	return nil
}

func (a *Authority) restorePolicyNativeControl(ctx context.Context, job *dispatchJob, req *seam.DispatchRequest, pending policyRequestState) error {
	if pending.Continuation == nil {
		return errors.New("message: native policy checkpoint has no pending continuation")
	}
	if a.nativeContextCheckpoints != nil && pending.Continuation.SourceReceipt != "" {
		unresolved, err := a.nativeContextCheckpoints.LoadUnresolvedNativeContextCompaction(ctx,
			nativeCompactionTarget(job), pending.Continuation.SourceReceipt)
		if err != nil {
			return err
		}
		if unresolved != nil {
			return errors.New("message: pending native compaction requires actual effect reconciliation")
		}
	}
	if store, ok := a.store.(seam.RecoveryStore); ok {
		attempts, err := store.LoadRecoveryAttempts(ctx, job.cmd.ConversationID, job.cmd.ConversationHeadID)
		if err != nil {
			return err
		}
		for _, attempt := range attempts {
			if attempt.OperationID == job.op.operationID {
				return errors.New("message: retained native turn requires reconciliation before policy continuation")
			}
		}
	}
	job.policyNativeDecision = pending.Continuation
	control, failure := a.continuationControl(ctx, job, req.History, req.Credential, a.logWith(job.op.operationID, job.op.traceID))
	job.policyNativeDecision = nil
	if failure != nil {
		return *failure
	}
	if control == nil || !policyJSONEqual(control.Decision, *pending.Continuation) ||
		!policyJSONEqual(control.StandingInstructions, pending.InstructionRefs) {
		return errors.New("message: pending native continuation could not be reconstructed exactly")
	}
	req.Continuation = control
	job.policyRuntimeControl = control
	return nil
}

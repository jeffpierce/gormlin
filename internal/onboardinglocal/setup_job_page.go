package onboardinglocal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type setupJobsCursor struct {
	Principal string                 `json:"principal"`
	Config    string                 `json:"config"`
	Retained  jobfiles.RetainedStamp `json:"retained"`
	Live      uint64                 `json:"live"`
	Session   string                 `json:"session"`
	After     time.Time              `json:"after"`
	ID        string                 `json:"id"`
}

type setupJobCandidate struct {
	ID        string
	CreatedAt time.Time
}

func setupJobWire(view SetupJobView) seam.LocalModelSetupJob {
	row := seam.LocalModelSetupJob{
		JobID: view.JobID, OperationID: view.OperationID, Operation: view.Operation,
		SetupAction: view.Consent.Action, ApprovedConsent: view.Consent, JobState: view.JobState,
		EffectPhase: view.EffectPhase, EffectState: view.EffectState,
		EffectAcknowledged: view.EffectAcknowledged, CleanupUnconfirmed: view.CleanupUnconfirmed,
		PersistenceInFlight: view.PersistenceInFlight,
		CancelRequested:     view.CancelRequested, CreatedAt: view.CreatedAt, UpdatedAt: view.UpdatedAt,
		Archived: view.Archived, Version: view.Version,
	}
	row.Resources = make([]seam.LocalModelSetupResource, 0, len(view.Resources))
	for _, resource := range view.Resources {
		item := seam.LocalModelSetupResource{ResourceID: resource.ID, Kind: resource.Kind, State: resource.State, RecoveryState: resource.RecoveryState}
		if check, ok := view.CleanupChecks[resource.ID]; ok {
			item.CleanupCheckAvailable = check.available
			item.CleanupCheckState = check.state
			item.CleanupCheckRootExited = check.rootExited
			item.CleanupCheckGroupEmpty = check.groupEmpty
		}
		switch {
		case view.Archived:
			item.RecoveryUnavailableReason = "archived"
		case view.OwnerActive:
			item.RecoveryUnavailableReason = "owner_active"
		case resource.Kind != "process":
			item.RecoveryUnavailableReason = "unsupported_resource"
		case runtime.GOOS != "linux" && runtime.GOOS != "darwin":
			item.RecoveryUnavailableReason = "platform_unsupported"
		case resource.RecoveryState != "":
			item.RecoveryUnavailableReason = "already_attempted"
		case resource.State == "released" || resource.State == "not_created":
			item.RecoveryUnavailableReason = "already_settled"
		case !recoverableSetupProcess(resource):
			item.RecoveryUnavailableReason = "identity_unconfirmed"
		default:
			item.RecoveryAvailable = true
		}
		row.Resources = append(row.Resources, item)
	}
	return row
}

func invalidSetupJobsCursor() error {
	return &Error{Cause: "invalid_request", Message: "The setup job cursor is invalid or changed. Refresh the list."}
}

// ListSetupJobsForPrincipal returns one page of the fully qualified retained
// view. The cursor binds the exact ordered projection to this principal; a
// changed record or placement requires a fresh first page.
func (m *Manager) listSetupJobsForPrincipalOwned(ctx context.Context, principal seam.OpaqueID, cursor string, limit int) (seam.LocalModelSetupJobsPage, error) {
	var page seam.LocalModelSetupJobsPage
	if ctx == nil || principal == "" || len(cursor) > 1024 || limit < 0 || limit > 100 {
		return page, invalidSetupJobsCursor()
	}
	if err := ctx.Err(); err != nil {
		return page, err
	}
	if m.trySetupPinRelease() {
		return seam.LocalModelSetupJobsPage{SchemaVersion: seam.OnboardingLocalModelsSchema, Jobs: []seam.LocalModelSetupJob{},
			ConfigurationError: "setup_release_pending", SetupReleasePending: true}, nil
	}
	store, err := m.readSetupJobStore()
	if err != nil {
		return page, err
	}
	if _, err := m.retainedStampForRead(ctx, store, ""); errors.Is(err, jobfiles.ErrWriteUnconfirmed) {
		return m.setupPartialRecoveryPage(ctx, principal, cursor, limit)
	} else if err != nil {
		return page, unavailableSetupStorage()
	}
	if limit == 0 {
		limit = 50
	}
	revision, endpoint, model, configErr := m.embeddingConfig(ctx)
	if ctx.Err() != nil {
		return page, ctx.Err()
	}
	m.setupMu.Lock()
	locked := true
	defer func() {
		if locked {
			m.setupMu.Unlock()
		}
	}()
	if err := ctx.Err(); err != nil {
		return page, err
	}
	store, err = m.readSetupJobStore()
	if err != nil {
		return page, err
	}
	live, ok := m.setupProjectionVersion()
	if !ok {
		return page, unavailableSetupStorage()
	}
	session, ok := m.setupProjectionSession()
	if !ok {
		return page, unavailableSetupStorage()
	}
	raw, err := json.Marshal([5]any{principal, revision, endpoint, model, configErr != nil})
	if err != nil {
		return page, unavailableSetupStorage()
	}
	digest := sha256.Sum256(raw)
	config := hex.EncodeToString(digest[:])
	principalDigest := sha256.Sum256([]byte(principal))
	qualified := hex.EncodeToString(principalDigest[:])
	var decoded setupJobsCursor
	if cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil {
			return page, invalidSetupJobsCursor()
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&decoded); err != nil || decoder.Decode(&struct{}{}) != io.EOF ||
			decoded.Principal != qualified || decoded.Config != config || decoded.ID == "" || decoded.Live != live || decoded.Session != session || decoded.Retained != store.RetainedStamp() {
			return page, invalidSetupJobsCursor()
		}
	}
	candidates := make([]setupJobCandidate, 0, limit+1)
	stamp, err := m.scanSetupJobs(ctx, func(job jobfiles.Job, archived bool, body setupJobBody) error {
		if body.PrincipalID != principal || (cursor != "" && !setupJobAfter(job.CreatedAt, job.ID, decoded.After, decoded.ID)) {
			return nil
		}
		candidates = append(candidates, setupJobCandidate{ID: job.ID, CreatedAt: job.CreatedAt})
		sort.Slice(candidates, func(i, j int) bool {
			return setupJobAfter(candidates[j].CreatedAt, candidates[j].ID, candidates[i].CreatedAt, candidates[i].ID)
		})
		if len(candidates) > limit+1 {
			candidates = candidates[:limit+1]
		}
		return nil
	})
	if err != nil {
		return page, err
	}
	if cursor != "" && stamp != decoded.Retained {
		return page, invalidSetupJobsCursor()
	}
	more := len(candidates) > limit
	if more {
		candidates = candidates[:limit]
	}
	rows := make([]seam.LocalModelSetupJob, 0, len(candidates))
	for _, candidate := range candidates {
		view, err := m.ReadSetupJob(ctx, principal, candidate.ID)
		if err != nil || !view.CreatedAt.Equal(candidate.CreatedAt) {
			return page, unavailableSetupStorage()
		}
		row := setupJobWire(view)
		if configErr == nil {
			cleanup := view.CleanupUnconfirmed || view.CleanupAtRisk
			blocks := setupRecoveryRelevant(endpoint, setupConsentFrom(view.Consent), cleanup) &&
				(setupRecoveryPending(view, cleanup) || view.JobState == "running" || view.JobState == "held")
			row.BlocksCurrentAction = &blocks
		}
		rows = append(rows, row)
	}
	page = seam.LocalModelSetupJobsPage{
		SchemaVersion: seam.OnboardingLocalModelsSchema,
		Jobs:          rows,
		TotalExact:    true,
	}
	if configErr != nil {
		page.ConfigurationError = "config_unavailable"
	}
	if more {
		last := candidates[len(candidates)-1]
		encoded, err := json.Marshal(setupJobsCursor{Principal: qualified, Config: config, Retained: stamp, Live: live, Session: session, After: last.CreatedAt, ID: last.ID})
		if err != nil {
			return seam.LocalModelSetupJobsPage{}, unavailableSetupStorage()
		}
		page.NextCursor = base64.RawURLEncoding.EncodeToString(encoded)
	}
	if err := ctx.Err(); err != nil {
		return seam.LocalModelSetupJobsPage{}, err
	}
	locked = false
	m.setupMu.Unlock()
	currentRevision, currentEndpoint, currentModel, currentErr := m.embeddingConfig(ctx)
	currentLive, ok := m.setupProjectionVersion()
	if !ok || currentLive != live || store.RetainedStamp() != stamp || currentRevision != revision || currentEndpoint != endpoint || currentModel != model || (currentErr != nil) != (configErr != nil) {
		return seam.LocalModelSetupJobsPage{}, unavailableSetupStorage()
	}
	return page, nil
}

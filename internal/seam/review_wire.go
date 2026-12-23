package seam

// Closed string sets on the review and run-artifact wire. The page narrows on
// these, so each is a named type with its constants; tools/wiregen turns them
// into TypeScript literal unions.

type ReviewDisposition string

const (
	ReviewAdded     ReviewDisposition = "added"
	ReviewModified  ReviewDisposition = "modified"
	ReviewDeleted   ReviewDisposition = "deleted"
	ReviewUnchanged ReviewDisposition = "unchanged"
)

type ReviewProposalState string

const (
	ReviewProposed          ReviewProposalState = "proposed"
	ReviewChangesRequested  ReviewProposalState = "changes_requested"
	ReviewRejected          ReviewProposalState = "rejected"
	ReviewApproved          ReviewProposalState = "approved"
	ReviewLanding           ReviewProposalState = "landing"
	ReviewLanded            ReviewProposalState = "landed"
	ReviewPartiallyLanded   ReviewProposalState = "partially_landed"
	ReviewFailed            ReviewProposalState = "failed"
	ReviewInterrupted       ReviewProposalState = "interrupted"
	ReviewRevertQueued      ReviewProposalState = "revert_queued"
	ReviewReverting         ReviewProposalState = "reverting"
	ReviewReverted          ReviewProposalState = "reverted"
	ReviewPartiallyReverted ReviewProposalState = "partially_reverted"
	ReviewRevertInterrupted ReviewProposalState = "revert_interrupted"
	// ReviewShown is a commit range an agent opened for reading (dag review_show); nothing can be decided on it.
	ReviewShown ReviewProposalState = "shown"
)

type ReviewQueryAction string

const (
	ReviewQueryList           ReviewQueryAction = "list"
	ReviewQueryProposal       ReviewQueryAction = "proposal"
	ReviewQueryRecovery       ReviewQueryAction = "recovery"
	ReviewQueryRevertRecovery ReviewQueryAction = "revert_recovery"
	ReviewQueryFile           ReviewQueryAction = "file"
	// ReviewQueryShown names the change an agent last put in the pane: its proposal carries only the ids.
	ReviewQueryShown ReviewQueryAction = "shown"
)

type ReviewCommandAction string

const (
	ReviewCmdApprove         ReviewCommandAction = "approve"
	ReviewCmdRequestChanges  ReviewCommandAction = "request_changes"
	ReviewCmdReject          ReviewCommandAction = "reject"
	ReviewCmdOpenEditor      ReviewCommandAction = "open_editor"
	ReviewCmdReconcile       ReviewCommandAction = "reconcile"
	ReviewCmdRepairIndex     ReviewCommandAction = "repair_index"
	ReviewCmdRevert          ReviewCommandAction = "revert"
	ReviewCmdReconcileRevert ReviewCommandAction = "reconcile_revert"
	ReviewCmdRepairRevert    ReviewCommandAction = "repair_revert"
	// ReviewCmdCancelLanding stops an approved change's landing while no ref has moved (internal/review/landing_cancel.go).
	ReviewCmdCancelLanding ReviewCommandAction = "cancel_landing"
)

type ReviewDiffLineKind string

const (
	ReviewLineContext ReviewDiffLineKind = "context"
	ReviewLineAdded   ReviewDiffLineKind = "added"
	ReviewLineRemoved ReviewDiffLineKind = "removed"
	ReviewLineHunk    ReviewDiffLineKind = "hunk"
	ReviewLineNote    ReviewDiffLineKind = "note"
)

type ReviewRecoveryState string

const (
	ReviewRecoveryUnresolved            ReviewRecoveryState = "unresolved"
	ReviewRecoveryNotApplied            ReviewRecoveryState = "not_applied"
	ReviewRecoveryLanded                ReviewRecoveryState = "landed"
	ReviewRecoveryMergeAvailable        ReviewRecoveryState = "merge_available"
	ReviewRecoveryPartiallyLanded       ReviewRecoveryState = "partially_landed"
	ReviewRecoveryIndexRepairAvailable  ReviewRecoveryState = "index_repair_available"
	ReviewRecoveryReverted              ReviewRecoveryState = "reverted"
	ReviewRecoveryPartiallyReverted     ReviewRecoveryState = "partially_reverted"
	ReviewRecoveryRevertRepairAvailable ReviewRecoveryState = "revert_repair_available"
)

type ReviewRepositoryState string

const (
	ReviewRepoPending               ReviewRepositoryState = "pending"
	ReviewRepoRunning               ReviewRepositoryState = "running"
	ReviewRepoRefPending            ReviewRepositoryState = "ref_pending"
	ReviewRepoCompleted             ReviewRepositoryState = "completed"
	ReviewRepoFailed                ReviewRepositoryState = "failed"
	ReviewRepoInterrupted           ReviewRepositoryState = "interrupted"
	ReviewRepoNotApplied            ReviewRepositoryState = "not_applied"
	ReviewRepoLanded                ReviewRepositoryState = "landed"
	ReviewRepoIndexRepairAvailable  ReviewRepositoryState = "index_repair_available"
	ReviewRepoUnresolved            ReviewRepositoryState = "unresolved"
	ReviewRepoReverted              ReviewRepositoryState = "reverted"
	ReviewRepoRevertRepairAvailable ReviewRepositoryState = "revert_repair_available"
)

type ReviewActionState string

const (
	ReviewActionQueued          ReviewActionState = "queued"
	ReviewActionRunning         ReviewActionState = "running"
	ReviewActionRefPending      ReviewActionState = "ref_pending"
	ReviewActionCompleted       ReviewActionState = "completed"
	ReviewActionPartial         ReviewActionState = "partial"
	ReviewActionFailed          ReviewActionState = "failed"
	ReviewActionInterrupted     ReviewActionState = "interrupted"
	ReviewActionLaunching       ReviewActionState = "launching"
	ReviewActionLaunched        ReviewActionState = "launched"
	ReviewActionReconciling     ReviewActionState = "reconciling"
	ReviewActionRepairingIndex  ReviewActionState = "repairing_index"
	ReviewActionReconciled      ReviewActionState = "reconciled"
	ReviewActionRepairingRevert ReviewActionState = "repairing_revert"
	// ReviewActionRejected is the receipt of a reject command (internal/review/reject.go).
	ReviewActionRejected ReviewActionState = "rejected"
	// A landing asked to stop before its ref update, and one stopped with the
	// repository read back at its state before the landing.
	ReviewActionCancelRequested ReviewActionState = "cancel_requested"
	ReviewActionCancelled       ReviewActionState = "cancelled"
)

type ReviewFeedbackStage string

const (
	ReviewStageQueued    ReviewFeedbackStage = "queued"
	ReviewStagePlanned   ReviewFeedbackStage = "planned"
	ReviewStageAdmission ReviewFeedbackStage = "admission"
	ReviewStageDispatch  ReviewFeedbackStage = "dispatch"
	ReviewStageResult    ReviewFeedbackStage = "result"
)

type ReviewOriginKind string

const (
	ReviewOriginWorkerProposal ReviewOriginKind = "worker_proposal"
	ReviewOriginRunReviewSet   ReviewOriginKind = "run_review_set"
)

type RunArtifactKind string

const (
	RunArtifactCode     RunArtifactKind = "code"
	RunArtifactDocument RunArtifactKind = "document"
	RunArtifactLog      RunArtifactKind = "log"
)

type RunArtifactState string

const (
	RunArtifactStateUncommitted     RunArtifactState = "uncommitted"
	RunArtifactStateCommitted       RunArtifactState = "committed"
	RunArtifactStateOutsideByDesign RunArtifactState = "outside_by_design"
	RunArtifactStateCommandExit     RunArtifactState = "command_exit"
	RunArtifactStateRetained        RunArtifactState = "retained"
	RunArtifactStateAbsent          RunArtifactState = "absent"
	RunArtifactStateDeleted         RunArtifactState = "deleted"
)

type RunArtifactActionKind string

const (
	RunArtifactActionOpen RunArtifactActionKind = "open"
	RunArtifactActionDiff RunArtifactActionKind = "diff"
)

type RunArtifactOpenEffect string

const (
	RunArtifactEffectNone                RunArtifactOpenEffect = ""
	RunArtifactEffectEditorLaunched      RunArtifactOpenEffect = "editor_launched"
	RunArtifactEffectReviewDiffLoaded    RunArtifactOpenEffect = "review_diff_loaded"
	RunArtifactEffectExternalUnconfirmed RunArtifactOpenEffect = "external_effect_unconfirmed"
)

type RunArtifactOpenState string

const (
	RunArtifactOpenLaunched    RunArtifactOpenState = "launched"
	RunArtifactOpenLoaded      RunArtifactOpenState = "loaded"
	RunArtifactOpenFailed      RunArtifactOpenState = "failed"
	RunArtifactOpenInterrupted RunArtifactOpenState = "interrupted"
	RunArtifactOpenDeleted     RunArtifactOpenState = "deleted"
)

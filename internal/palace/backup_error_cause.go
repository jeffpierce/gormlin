package palace

// backup_error_cause.go — ruling 72 for the third producer family in this
// package: "`backup_errors.go` likewise. A test fabricating a TypedError on a fake
// service is not coverage; point it at the leaf."
//
// W-native; no quarry provenance. The quarry has no backup receipt, no command
// identity and no typed error for backup at all (backup.go's header says so), so
// there is nothing to lift.
//
// Named split of internal/palace/backup_errors.go at the classification boundary,
// for CLAUDE.md's 300-line bound, and the same shape graph_error_cause.go and
// projection_error_cause.go take. Every backup refusal is constructed by one of
// backup_errors.go's eleven wrappers, each of which passes a FIXED cause token —
// there is no call site here that passes a message as its cause — so this family
// needs the exact-cause layer and keeps the (code, phase) layer only as the guard
// that a wrapper added later still reaches the wire classified.
//
// THE ONE JUDGEMENT IN THIS TABLE is that an unreadable, undecodable or
// identity-mismatched ARTIFACT is dependency-unavailable and not internal-error.
// A backup artifact is a file on disk this host wrote earlier and may no longer be
// able to read: that is a dependency it reached for and could not use, and the
// operator's next action is to look at the artifact. internal-error would tell
// them to look at Gormlin. The distinction matters more here than anywhere else in
// the package, because palace-backup.v1.md's whole point is that "the backup
// failed" and "the backup was taken and is not trustworthy" must stay
// distinguishable — and a VERIFY that finds a mismatch is not a refusal at all but
// a reply with ok=false, which never reaches this table.

import "github.com/jeffpierce/gormlin/internal/seam"

// backupRefusalByCause maps the backup family's cause tokens onto the closed wire
// vocabulary. Grouped by the contract row each group is copied from.
var backupRefusalByCause = map[string]seam.RefusalCause{
	// malformed-request: "An envelope, payload, or control body is not the shape its
	// schema requires." validBackupMutation's refusals: a missing command id, a
	// field that belongs to another action, an absent target dir for a restore.
	"backup_protocol_unqualified": seam.RefusalMalformedRequest,

	// dependency-unavailable: "A required host dependency could not be reached."
	// The artifact, the set directory and the named database — see the file header for why
	// these are not internal-error.
	"backup_artifact_unreadable":  seam.RefusalDependencyUnavailable,
	"backup_artifact_undecodable": seam.RefusalDependencyUnavailable,
	"backup_identity_mismatch":    seam.RefusalDependencyUnavailable,

	// target-not-found: "The named binding, route, source, or record does not
	// resolve." A restore naming a database the catalog does not have: ruling 18
	// says restore never creates one, so the request was well formed and named
	// something that is not there.
	//
	// A SET ID WITH NO RECORDED RECEIPT is deliberately NOT in this group, even
	// though it reads like one: backupSetNotFoundError passes
	// `backup_artifact_unreadable`, because palace-backup.v1.md:268-270 puts "an
	// absent or unreadable database, artifact or target" under that one cause and
	// its closed list has no set-not-found token. Minting one here would be this
	// leaf diverging from an accepted contract's vocabulary, so the classification
	// follows the token the contract assigns and the exact condition stays in
	// underlying_cause plus the message ("No recorded Palace backup set %q").
	// Reported to the prime as a contract-vocabulary question, not decided here.
	"backup_database_not_catalogued": seam.RefusalTargetNotFound,

	// request-too-large: "A message or reply exceeded its declared byte bound."
	// Ruling 53's 512 MiB artifact bound.
	"backup_bound_exceeded": seam.RefusalRequestTooLarge,

	// generation-stale: "The caller's generation or revision is behind the host's."
	// Both the caller's expected_generation fence and the re-acquire that ran out of
	// attempts under a moving database.
	"backup_generation_moved": seam.RefusalGenerationStale,

	// revision-conflict: "A compare-and-set or commit lost a race to another
	// writer." A set directory that already exists, a command id replayed with a
	// different payload, and a receipt that would not persist are all this: the
	// command lost its place to something else that had already written.
	"backup_commit_conflict": seam.RefusalRevisionConflict,

	// malformed-request for the unusable TARGET: a restore target that is not an
	// empty directory is a request shaped wrongly for rehearsal-only restore
	// (ruling 15), not a missing dependency — the operator changes the request.
	"backup_target_unusable": seam.RefusalMalformedRequest,
}

// backupRefusalCodePhase keys the fallback layer, for a wrapper added later whose
// token this table does not yet name.
type backupRefusalCodePhase struct {
	code  seam.Code
	phase seam.Phase
}

// backupRefusalByCode covers every (code, phase) pair backup_errors.go's wrappers
// construct today.
var backupRefusalByCode = map[backupRefusalCodePhase]seam.RefusalCause{
	{seam.CodeProtocolUnqualified, seam.PhaseValidation}: seam.RefusalMalformedRequest,
	{seam.CodeRouteUnavailable, seam.PhaseValidation}:    seam.RefusalDependencyUnavailable,
	{seam.CodeRouteUnavailable, seam.PhaseRouting}:       seam.RefusalDependencyUnavailable,
	{seam.CodeGenerationStale, seam.PhaseCommit}:         seam.RefusalGenerationStale,
	{seam.CodeCommitConflict, seam.PhaseCommit}:          seam.RefusalRevisionConflict,
}

// backupRefusalCause is ruling 72's mapping for this family: the exact cause first,
// the (code, phase) pair second, unclassified third.
func backupRefusalCause(code seam.Code, phase seam.Phase, cause string) seam.RefusalCause {
	if mapped, ok := backupRefusalByCause[cause]; ok {
		return mapped.Wire()
	}
	return backupRefusalByCode[backupRefusalCodePhase{code: code, phase: phase}].Wire()
}

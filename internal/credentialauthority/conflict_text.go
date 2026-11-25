package credentialauthority

// Conflict refusals mean the credential store no longer matches what a change
// was prepared against. One sentence for every kind ("reload them before
// retrying") told nobody what to do, so the words follow the kind. The kind
// itself stays in the error's underlying cause for the log.

const (
	// A different account, source, reference or generation is now saved: the
	// refusal that stops a credential being bound to the wrong account.
	conflictTextIdentity = "This change was prepared for a different account or credential than the one now saved, so it was not applied. Start the change again."
	// Gormlin's own saving steps came out of order; nothing for the person to fix.
	conflictTextSequence = "Gormlin's own steps for saving this credential ran out of order. Try the action again; if it repeats, the log names the cause."
	// A save was started but its outcome could not be read back.
	conflictTextUnconfirmed = "Gormlin could not confirm whether this credential change was saved. Check the account in Providers before trying again."
	conflictTextExists      = "This sign-in is already saved, so it was not added again."
	conflictTextDefault     = "This credential change no longer matches what is saved, so it was not applied. Try the action again."
)

var conflictTexts = map[string]string{
	"source_exists": conflictTextExists,

	"prepared_identity": conflictTextIdentity, "prepared_reference_identity": conflictTextIdentity,
	"prepared_source_identity": conflictTextIdentity, "prepared_generation_identity": conflictTextIdentity,
	"reference_identity": conflictTextIdentity, "metadata_identity_mismatch": conflictTextIdentity,
	"metadata_generation_mismatch": conflictTextIdentity, "enroll_plan_identity": conflictTextIdentity,
	"replace_plan_identity": conflictTextIdentity, "register_plan_identity": conflictTextIdentity,
	"reference_plan_identity": conflictTextIdentity, "source_account_mismatch": conflictTextIdentity,
	"prepared_source_changed": conflictTextIdentity, "prepared_reference_changed": conflictTextIdentity,
	"prepared_generation_changed": conflictTextIdentity, "prepared_historical_generation": conflictTextIdentity,

	"subject_batch_state": conflictTextSequence, "subject_batch_read_state": conflictTextSequence,
	"subject_batch_application_required": conflictTextSequence, "subject_batch_authority": conflictTextSequence,
	"prepared_already_committed": conflictTextUnconfirmed, "prepared_already_applied": conflictTextUnconfirmed,
	"prepared_not_applied": conflictTextSequence, "prepared_authority": conflictTextSequence,
	"prepared_duplicate": conflictTextSequence, "prepared_join_target": conflictTextSequence,
	"prepared_settings_write_unconfirmed": conflictTextUnconfirmed, "prepared_publication_readback": conflictTextUnconfirmed,
	"subject_commit_readback_required": conflictTextUnconfirmed, "subject_commit_readback_not_committed": conflictTextUnconfirmed,
}

func conflictText(kind string) string {
	if text, ok := conflictTexts[kind]; ok {
		return text
	}
	return conflictTextDefault
}

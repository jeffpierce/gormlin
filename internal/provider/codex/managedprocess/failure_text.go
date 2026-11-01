package managedprocess

// failureMessage is the closed sentence the user reads for one managed Codex
// process cause. It never carries a path, an environment value or a secret;
// the cause type stays on the receipt and in the broker's startup record.
func failureMessage(cause string) string {
	const noRequest = " No request was sent to Codex."
	switch cause {
	case "binary_unavailable", "explicit_options_required", "launcher_missing":
		return "Gormlin could not find or start the Codex CLI selected for this account. Check the Codex executable in Admin (reinstall or re-detect Codex), then send again." + noRequest
	case "process_open_failed":
		return "The Codex CLI did not start its app server for this account. Check that this Codex install runs on its own (`codex --version`), then send again. The \"managed Codex broker state\" log line with state=startup_failed has the details." + noRequest
	case "environment_incomplete":
		return "Gormlin could not give the Codex CLI the Windows system folder it needs to run. Restart Gormlin from a normal Windows sign-in, then send again." + noRequest
	case "home_auth_gate_failed":
		return "Gormlin could not prepare this account's private Codex home for sign-in. Send again; if it repeats, the \"managed Codex broker state\" log line has the cause." + noRequest
	case "authentication_invalidated":
		return "Codex's ChatGPT sign-in did not stay ready while Codex was starting. Send again; if it repeats, run `codex login` again." + noRequest
	case "notification_overflow":
		return "Codex sent more startup notices than Gormlin can hold, so Gormlin stopped that Codex process. Send again." + noRequest
	case "admission_affinity_mismatch":
		return "This Codex account's sign-in changed while the request was being prepared. Send again; if it repeats, check the account in Admin." + noRequest
	case "process_observation_failed":
		return "Gormlin started Codex but could not confirm which process it was, so it stopped it. Send again." + noRequest
	case "process_cleanup_unconfirmed", "home_release_failed":
		return "Gormlin could not confirm that a stopped Codex process was fully cleaned up, so requests waiting on this account were released. Wait a moment and send again; if it repeats, restart Gormlin."
	case "process_closed":
		return "The Codex process for this account exited. Send again to start a new one; check the conversation first if a reply was in progress."
	case "request_cancelled":
		return "The Codex request was stopped before it finished."
	}
	return "The managed Codex process for this account is unavailable (" + cause + "). No alternate credential or native home was selected."
}

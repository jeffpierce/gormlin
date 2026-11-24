package standingagent

import (
	"strconv"
	"strings"
)

// retiredToolActions maps each provider tool retired by the DESIGN 6.7 fold to
// its old actions in order, each with the family.action subject that now
// carries it. A whole retired name becomes all of these subjects, so a role
// neither widens nor narrows; "old.action" becomes that action's one subject.
// This is a stored-data migration table, not a runtime alias: nothing resolves
// a retired name after RewriteRetiredTools has rewritten the stored role.
var retiredToolActions = map[string][][2]string{
	"standing_agent":  {{"list", "agents.list"}, {"retired", "agents.retired"}, {"retire", "agents.retire"}, {"restore", "agents.restore"}},
	"dag_hold":        {{"hold", "dag.task_hold"}},
	"web_fetch":       {{"fetch", "browser.fetch_page"}},
	"provider_models": {{"list", "introspect.list_models"}},
	"goals": {{"read", "jobs.goal_read"}, {"create", "jobs.goal_create"}, {"revise", "jobs.goal_revise"}, {"progress", "jobs.goal_progress"},
		{"block", "jobs.goal_block"}, {"complete", "jobs.goal_complete"}, {"pause", "jobs.goal_pause"}, {"stop", "jobs.goal_stop"}, {"resume", "jobs.goal_resume"}},
	"schedule": {{"list", "agents.schedule_list"}, {"create", "agents.schedule_create"}, {"update", "agents.schedule_update"},
		{"delete", "agents.schedule_delete"}, {"pause_all", "agents.schedule_pause_all"}, {"resume_all", "agents.schedule_resume_all"}},
	"conversations": {{"list", "agents.conversation_list"}, {"archived", "agents.conversation_archived"}, {"archive", "agents.conversation_archive"},
		{"unarchive", "agents.conversation_unarchive"}, {"delete", "agents.conversation_delete"}, {"main", "agents.conversation_main"}},
	"skill":         {{"list", "introspect.skill_list"}, {"load", "introspect.skill_load"}},
	"review":        {{"publish", "dag.review_publish"}},
	"run_artifacts": {{"publish", "dag.run_artifacts_publish"}},
	"worker_control": {{"query", "jobs.worker_query"}, {"stop", "jobs.worker_stop"}, {"steer", "jobs.worker_steer"},
		{"detach", "jobs.worker_detach"}, {"read", "jobs.worker_read"}, {"history", "jobs.worker_history"}},
	"worker_recovery": {{"inspect_native", "dag.worker_inspect_native"}, {"abandon_native", "dag.worker_abandon_native"}, {"retry_native", "dag.worker_retry_native"}},
	"subagent":        {{"spawn", "spawn_agent.spawn"}, {"status", "jobs.spawn_status"}, {"cancel", "jobs.spawn_cancel"}},
	"clock":           {{"now", "introspect.clock"}},
	"todo":            {{"update", "jobs.goal_progress"}, {"update", "jobs.goal_revise"}},
	"recent_actions":  {{"list", "introspect.recent_actions"}, {"detail", "introspect.recent_action_detail"}},
	"context_compact": {{"controlled", "introspect.compact_controlled"}, {"summarize", "introspect.compact_summarize"}},
	"webmcp":          {{"list", "browser.webmcp_list"}, {"call", "browser.webmcp_call"}, {"sites", "browser.webmcp_sites"}},
}

// RetiredToolChange is one retired subject and what it became.
type RetiredToolChange struct {
	Retired string
	Became  []string
}

// RewriteRetiredTools replaces each retired subject in a role tool list with
// the subjects that now carry the same capability. Valid and unknown subjects
// stay as they are, duplicates are dropped keeping first position, and
// changes lists what was rewritten (empty when the list needed nothing).
func RewriteRetiredTools(list []string) (out []string, changes []RetiredToolChange) {
	out = make([]string, 0, len(list))
	seen := map[string]bool{}
	add := func(subject string) {
		if !seen[subject] {
			seen[subject] = true
			out = append(out, subject)
		}
	}
	for _, subject := range list {
		became := retiredSubject(subject)
		if became == nil {
			add(subject)
			continue
		}
		changes = append(changes, RetiredToolChange{Retired: subject, Became: became})
		for _, s := range became {
			add(s)
		}
	}
	return out, changes
}

func retiredSubject(subject string) []string {
	family, action, hasAction := strings.Cut(subject, ".")
	actions, ok := retiredToolActions[family]
	if !ok {
		return nil
	}
	var became []string
	for _, a := range actions {
		if !hasAction || a[0] == action {
			became = append(became, a[1])
		}
	}
	return became
}

// FormatRoleTools renders a tool list back into the role entry's first line
// ahead of its prose, the inverse of ParseRoleTools.
func FormatRoleTools(list []string, prose string) string {
	return roleToolsPrefix + strconv.Itoa(len(list)) + "]: " + strings.Join(list, ",") + "\n" + prose
}

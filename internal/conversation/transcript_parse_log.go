package conversation

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// logParsed writes the one line that says a transcript file was parsed into
// memory: which conversation, how big, how long, how long the caller waited
// for the conversation's lock, and who asked. It is the witness that a tab
// nobody opened is not parsed: after a restart it appears for the
// conversations a person or a turn opened, and for no others.
//
// caller is the lock site of the asker (the exact function that needed the
// parse); reason groups it: open_ui (the hydrate reply of a chat a person
// opened, and only that), snapshot_read (a whole committed read for a turn, an
// export or a tool), child_result (a child run read for a result), recovery
// (the start and recovery passes that read result and admission lines),
// result_ref (a result line's address), inbox_wake (an inbox source lookup),
// commit (a turn's own appends and reads), coordinate (a head/owner read the
// summary could not answer), meta (a title/lineage read the summary could not
// answer, meta_read.go), boot_pass:<site> (a restart pass), other.
//
// A parse is one INFO line only when it is big or slow or waited on a lock;
// the rest are DEBUG, and every one is counted in the per-caller summary line
// (transcript_parse_tally.go).
//
// cache says what became of the parsed state: kept in the parse cache, kept
// again after the cache had dropped it (a re-read the byte budget caused), or
// not kept (a one-time read, transcript_read_once.go).
func (f *TranscriptFiles) logParsed(conversationID string, bytes int64, state *transcriptFileState, parse time.Duration, cache string) {
	caller, wait := "unknown", time.Duration(0)
	if holder := f.convEntry(conversationID).holder.Load(); holder != nil {
		caller, wait = holder.site, holder.wait
	}
	noteTranscriptRead(caller, readParsed, "", bytes, parse)
	f.noteBootParsedRead(conversationID, bytes, len(state.ordered))
	level := slog.LevelDebug
	if bytes >= parseLogBytes || parse >= parseLogSlow || wait >= parseLogSlow {
		level = slog.LevelInfo
	}
	slog.Default().Log(context.Background(), level, "conversation transcript parsed", "module", string(seam.ModuleConversation),
		"conversation_id", conversationID, "bytes", bytes, "lines", len(state.ordered), "parse_ms", parse.Milliseconds(),
		"lock_wait_ms", wait.Milliseconds(), "reason", parseReason(caller), "caller", caller, "throwaway_view", f.quiet, "cache", cache)
}

// What a parse did with the state it made (the cache attribute above).
const (
	parseKept      = "kept"
	parseKeptAgain = "kept_after_eviction"
	parseNotKept   = "not_kept"
)

// transcriptFileBytes is the size of the transcript file, 0 when it is absent.
func transcriptFileBytes(path string) int64 {
	if info, err := statTranscript(path); err == nil {
		return info.Size()
	}
	return 0
}

// A parse is logged at INFO from this size or time up; below it the line is DEBUG.
const (
	parseLogBytes = 4 << 20
	parseLogSlow  = 250 * time.Millisecond
)

func parseReason(site string) string {
	switch site {
	case "coordinate":
		return "coordinate"
	case "read_meta":
		return "meta"
	case "hydrate":
		return "open_ui"
	case "committed_snapshot", "committed_snapshot_after", "historical_export":
		return "snapshot_read"
	case "child_run_read":
		return "child_result"
	case "terminal_results":
		return "recovery"
	case "read_ref":
		return "result_ref"
	case "wake_by_source":
		return "inbox_wake"
	case "append", "append_copied", "prepared_message", "find_result", "read_entry", "read_message", "fact_lines",
		"confirm_operator_facts", "reconcile_fact":
		return "commit"
	case "has_line", "inbox_unclaimed", "inbox_claim_history", "catalog_facts", "activity":
		return "boot_pass:" + site
	}
	if strings.HasPrefix(site, "work_replay") || strings.HasPrefix(site, "goal_") {
		return "boot_pass:" + site
	}
	return "other"
}

package introspect

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/tools"
)

const (
	defaultLogLimit = 50
	maxLogLimit     = 500
	maxLogRunes     = 20000
)

type logWindow struct {
	since, until time.Time
	enabled      bool
}

func runLogs(ctx context.Context, req familyRequest, source LogSource) (result tools.ToolResult, runErr error) {
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	matched, truncated := 0, false
	decision, cause := "rejected", "invalid_request"
	defer func() {
		exec := tools.ExecutionContextFrom(ctx)
		slog.InfoContext(ctx, "introspect.logs", "receipt", true, "module", "introspect", "operation_id", exec.OperationID,
			"decision", decision, "cause", cause, "mode", mode, "filter_length", utf8.RuneCountInString(req.Filter),
			"matches", matched, "truncated", truncated)
	}()
	if mode != "where" && mode != "search" && mode != "tail" {
		return tools.ToolResult{}, fmt.Errorf("logs mode must be where, search, or tail")
	}
	if req.Turns != nil || req.SessionID != "" {
		return tools.ToolResult{}, fmt.Errorf("logs does not accept turns or session_id")
	}
	limit, err := parseLogLimit(req.Limit)
	if err != nil {
		return tools.ToolResult{}, err
	}
	window, err := parseLogWindow(req.Since, req.Until)
	if err != nil {
		return tools.ToolResult{}, err
	}
	if mode == "where" && (req.Filter != "" || req.Since != "" || req.Until != "" || req.Limit != "") {
		return tools.ToolResult{}, fmt.Errorf("logs where does not accept filter, since, until, or limit")
	}
	if mode == "search" {
		if strings.TrimSpace(req.Filter) == "" {
			return tools.ToolResult{}, fmt.Errorf("logs search requires a text or regular expression filter")
		}
		if utf8.RuneCountInString(req.Filter) > 256 {
			return tools.ToolResult{}, fmt.Errorf("logs filter is limited to 256 characters")
		}
	} else if req.Filter != "" || req.Since != "" || req.Until != "" {
		return tools.ToolResult{}, fmt.Errorf("logs %s does not accept filter, since, or until", mode)
	}
	if source == nil {
		cause = "source_unavailable"
		return tools.ToolResult{}, fmt.Errorf("Gormlin log location is unavailable")
	}
	info, err := source(ctx)
	if err != nil {
		cause = "source_failed"
		return tools.ToolResult{}, fmt.Errorf("read Gormlin log location: %w", err)
	}
	files, err := logFiles(info)
	if err != nil {
		cause = "source_invalid"
		return tools.ToolResult{}, err
	}
	var payload map[string]any
	switch mode {
	case "where":
		payload, matched, err = renderLogWhere(ctx, info, files)
	case "search":
		var filter *regexp.Regexp
		filter, err = regexp.Compile("(?i)" + req.Filter)
		if err != nil {
			return tools.ToolResult{}, fmt.Errorf("logs filter must be a valid regular expression")
		}
		var lines []string
		var stats scanStats
		lines, stats, err = scanLogs(ctx, files, limit, filter, window)
		matched = stats.matches
		truncated = stats.matches > limit
		payload = map[string]any{"mode": mode, "filter_length": utf8.RuneCountInString(req.Filter), "since": optionalTime(window.since, req.Since), "until": optionalTime(window.until, req.Until), "limit": limit, "matches": stats.matches, "lines": stringsToAny(lines), "truncated": truncated}
		addScanNote(payload, stats)
		if truncated {
			appendNote(payload, fmt.Sprintf("Showing the newest %d of %d matching lines; raise limit up to %d to see more.", len(lines), stats.matches, maxLogLimit))
		}
	case "tail":
		var lines []string
		var stats scanStats
		lines, stats, err = scanLogs(ctx, files, limit, nil, logWindow{})
		matched = stats.matches
		for left, right := 0, len(lines)-1; left < right; left, right = left+1, right-1 {
			lines[left], lines[right] = lines[right], lines[left]
		}
		payload = map[string]any{"mode": mode, "limit": limit, "total_lines": stats.matches, "lines": stringsToAny(lines), "truncated": false}
		addScanNote(payload, stats)
	}
	if err != nil {
		cause = "read_failed"
		return tools.ToolResult{}, fmt.Errorf("read Gormlin logs: %w", err)
	}
	body, wasTruncated, err := marshalCapped(payload, "segments", "lines")
	if err != nil {
		cause = "encode_failed"
		return tools.ToolResult{}, fmt.Errorf("encode Gormlin log response: %w", err)
	}
	truncated = truncated || wasTruncated
	if truncated {
		payload["truncated"] = true
		body, _ = json.Marshal(payload)
	}
	decision, cause = "returned", "mode_"+mode
	return tools.ToolResult{Content: string(body)}, nil
}

func parseLogLimit(value json.Number) (int, error) {
	if value == "" {
		return defaultLogLimit, nil
	}
	limit, err := strconv.Atoi(string(value))
	if err != nil || limit < 1 || limit > maxLogLimit {
		return 0, fmt.Errorf("logs limit must be an integer from 1 through %d", maxLogLimit)
	}
	return limit, nil
}

func parseLogWindow(since, until string) (logWindow, error) {
	window := logWindow{enabled: since != "" || until != ""}
	var err error
	if since != "" {
		window.since, err = time.Parse(time.RFC3339, since)
		if err != nil {
			return logWindow{}, fmt.Errorf("since must be an RFC 3339 timestamp")
		}
	}
	if until != "" {
		window.until, err = time.Parse(time.RFC3339, until)
		if err != nil {
			return logWindow{}, fmt.Errorf("until must be an RFC 3339 timestamp")
		}
	}
	if since != "" && until != "" && window.since.After(window.until) {
		return logWindow{}, fmt.Errorf("since must be earlier than or equal to until")
	}
	return window, nil
}

func optionalTime(value time.Time, raw string) any {
	if raw == "" || value.IsZero() {
		return nil
	}
	return value.Format(time.RFC3339)
}

func stringsToAny(values []string) []any {
	out := make([]any, len(values))
	for i := range values {
		out[i] = values[i]
	}
	return out
}

func addScanNote(payload map[string]any, stats scanStats) {
	var notes []string
	if stats.malformed > 0 {
		notes = append(notes, fmt.Sprintf("Skipped %d malformed log line(s).", stats.malformed))
	}
	if stats.unknownTime > 0 {
		notes = append(notes, fmt.Sprintf("Skipped %d matching line(s) without a usable timestamp for the requested time window.", stats.unknownTime))
	}
	if stats.unavailable > 0 {
		notes = append(notes, fmt.Sprintf("Skipped %d file(s) that rotated or were pruned before they could be read.", stats.unavailable))
	}
	if len(notes) > 0 {
		payload["note"] = strings.Join(notes, " ")
	}
}

func renderLogWhere(ctx context.Context, info diag.RetentionInfo, files []logFile) (map[string]any, int, error) {
	activeBytes, activeExists := int64(0), false
	if size, ok, err := regularFileSize(info.ActivePath); err != nil {
		return nil, 0, err
	} else if ok {
		activeBytes, activeExists = size, true
	}
	segments := make([]any, 0, len(files)-1)
	missingSegments := 0
	for _, file := range files[1:] {
		if _, ok, err := regularFileSize(file.path); err != nil {
			return nil, 0, err
		} else if !ok {
			missingSegments++
			continue
		}
		entry := map[string]any{"path": file.path, "compressed": file.compressed, "bytes": file.bytes}
		rangeSource := "file_modified"
		if file.compressed {
			rangeSource = "segment_filename"
		} else {
			start, end, ok, err := legacyTimeRange(ctx, file)
			if err != nil {
				return nil, 0, err
			}
			if ok {
				file.start, file.end = start.UnixNano(), end.UnixNano()
				rangeSource = "log_records"
			}
		}
		entry["time_range_source"] = rangeSource
		if file.start != 0 {
			entry["start"] = time.Unix(0, file.start).UTC().Format(time.RFC3339Nano)
		}
		if file.end != 0 {
			entry["end"] = time.Unix(0, file.end).UTC().Format(time.RFC3339Nano)
		}
		segments = append(segments, entry)
	}
	keepingDays := info.Keeping.Hours() / 24
	maxAgeDays := info.MaxAge.Hours() / 24
	summary := fmt.Sprintf("Keeping %.1f days, %s of %s", keepingDays, formatLogBytes(info.CompressedBytes), formatLogBytes(info.BudgetBytes))
	if info.Keeping <= 0 {
		summary = fmt.Sprintf("Keeping up to %.0f days, %s of %s", maxAgeDays, formatLogBytes(info.CompressedBytes), formatLogBytes(info.BudgetBytes))
	}
	retention := map[string]any{"summary": summary, "keeping_days": keepingDays, "max_age_days": maxAgeDays, "compressed_bytes": info.CompressedBytes, "budget_bytes": info.BudgetBytes, "oldest": nil}
	if !info.Oldest.IsZero() {
		retention["oldest"] = info.Oldest.UTC().Format(time.RFC3339Nano)
	}
	current := map[string]any{"path": info.ActivePath, "exists": activeExists, "bytes": activeBytes}
	payload := map[string]any{"mode": "where", "directory": info.Directory, "current_file": current, "segments": segments, "retention": retention, "truncated": false}
	if missingSegments > 0 {
		payload["note"] = fmt.Sprintf("%d segment(s) rotated or were pruned while location was being read.", missingSegments)
	}
	return payload, len(segments), nil
}

func formatLogBytes(value int64) string {
	if value >= 1<<30 {
		return fmt.Sprintf("%.1f GiB", float64(value)/(1<<30))
	}
	return fmt.Sprintf("%.0f MB", float64(value)/1_000_000)
}

func marshalCapped(payload map[string]any, arrayFields ...string) ([]byte, bool, error) {
	body, err := json.Marshal(payload)
	if err != nil || utf8.RuneCount(body) <= maxLogRunes {
		return body, false, err
	}
	payload["truncated"] = true
	appendNote(payload, "Output reached the 20000 rune cap; older lines or segments were omitted.")
	for _, field := range arrayFields {
		values, ok := payload[field].([]any)
		if !ok {
			continue
		}
		for len(values) > 0 {
			values = values[:len(values)-1]
			payload[field] = values
			body, err = json.Marshal(payload)
			if err != nil {
				return nil, false, err
			}
			if utf8.RuneCount(body) <= maxLogRunes {
				return body, true, nil
			}
		}
	}
	body, err = json.Marshal(payload)
	if err != nil {
		return nil, false, err
	}
	if utf8.RuneCount(body) > maxLogRunes {
		return nil, false, fmt.Errorf("log response metadata exceeds the output limit")
	}
	return body, true, nil
}

func appendNote(payload map[string]any, addition string) {
	if current, ok := payload["note"].(string); ok && current != "" {
		payload["note"] = current + " " + addition
		return
	}
	payload["note"] = addition
}

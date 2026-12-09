package conversation

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxReplaySelectedBytes = 16 << 20

// streamWorkReplay reads only the supplied postings from one immutable cut.
// Locators from overlapping postings are merged by ordinal, so each selected
// line is read once and callbacks always observe transcript append order.
// Message entries without committed publication membership are omitted.
func streamWorkReplay(ctx context.Context, pin transcriptIndexPin, queries []transcriptIndexQuery, visit func(transcriptFileLine, transcriptIndexLocator) error) (report transcriptIndexReadReport, err error) {
	started := time.Now()
	var cut transcriptIndexSnapshot
	if pin != nil {
		cut = pin.Metadata()
	}
	receipt := transcriptIndexReceipt{Caller: "work_replay", Site: "work_replay_stream", Reason: "selected_postings",
		ReadID: string(seam.NewOpaqueID()), ConversationID: cut.Binding.Identity.ConversationID,
		TranscriptID: cut.Binding.Identity.TranscriptID, Sidecar: "pinned", SidecarVersion: cut.SidecarVersion,
		CapturedEOF: cut.CapturedEOF, PrefixBytes: cut.Binding.PrefixBytes}
	receipt.TotalEntries = cut.Binding.LastOrdinal
	defer func() {
		receipt.transcriptIndexReadReport = report
		receipt.Elapsed = time.Since(started)
		if err != nil {
			receipt.Outcome, receipt.Cause = "refused", sidecarCause(err)
		} else {
			receipt.Outcome = "qualified"
		}
		slog.DebugContext(ctx, transcriptIndexReadMessage, receipt.logArgs()...)
	}()
	if pin == nil || visit == nil {
		return report, sidecarFailure(transcriptIndexUnavailable, fmt.Errorf("work replay: pinned stream and visitor are required"))
	}
	if cut.Tail.Cause != "" {
		return report, sidecarFailure(cut.Tail.Cause, fmt.Errorf("work replay: pinned transcript has an incomplete tail"))
	}
	if cut.CapturedEOF != cut.Binding.PrefixBytes {
		return report, sidecarFailure(transcriptIndexSnapshotChanged, fmt.Errorf("work replay: pinned transcript cut is not complete"))
	}
	selected := make(map[int]transcriptIndexLocator)
	for _, query := range queries {
		if query.Posting == transcriptIndexAll {
			return report, sidecarFailure(transcriptIndexUnavailable, fmt.Errorf("work replay: full transcript posting is not a selected replay query"))
		}
		part, iterateErr := pin.Iterate(ctx, query, func(loc transcriptIndexLocator) (bool, error) {
			if loc.Binding != cut.Binding {
				return false, sidecarFailure(transcriptIndexSnapshotChanged, fmt.Errorf("work replay: posting locator belongs to another cut"))
			}
			selected[loc.Ordinal] = loc
			return true, nil
		})
		addCommittedReport(&report, part)
		if iterateErr != nil {
			return report, iterateErr
		}
	}
	ordinals := make([]int, 0, len(selected))
	for ordinal := range selected {
		ordinals = append(ordinals, ordinal)
	}
	sort.Ints(ordinals)
	for _, ordinal := range ordinals {
		if err = ctx.Err(); err != nil {
			return report, err
		}
		loc := selected[ordinal]
		if loc.Size > maxReplaySelectedBytes {
			return report, sidecarFailure(transcriptIndexEvidenceUnreadable, fmt.Errorf("work replay: selected line exceeds its bound"))
		}
		if loc.Kind == "message" {
			publication, membershipReport, membershipErr := transcriptIndexCommittedMembership(ctx, pin, loc)
			addCommittedReport(&report, membershipReport)
			if membershipErr != nil {
				return report, membershipErr
			}
			if publication == 0 {
				continue
			}
		}
		line, lineReport, readErr := pin.ReadLine(ctx, loc)
		addCommittedReport(&report, lineReport)
		if readErr != nil {
			return report, readErr
		}
		report.SelectedEntries++
		if err = visit(line, loc); err != nil {
			return report, err
		}
	}
	return report, nil
}

// replayFields retains offsets, not values, so unrelated arbitrarily large
// JSON values do not consume memory proportional to their body size.
func replayFields(ctx context.Context, file *os.File, span replayJSONSpan, names ...string) (map[string]replayJSONSpan, error) {
	if span.end <= span.start {
		return nil, fmt.Errorf("work replay: missing JSON object")
	}
	fields, err := replayJSONFields(ctx, io.NewSectionReader(file, span.start, span.end-span.start), names...)
	if err != nil {
		return nil, err
	}
	for key, value := range fields {
		if value.end > value.start {
			fields[key] = replayJSONSpan{value.start + span.start, value.end + span.start}
		}
	}
	return fields, nil
}

func replayField(file *os.File, span replayJSONSpan, out any, limit int64) error {
	if span.end <= span.start {
		return nil
	}
	if span.end-span.start > limit {
		return fmt.Errorf("work replay: selected retained field exceeds its bound")
	}
	return json.NewDecoder(io.NewSectionReader(file, span.start, span.end-span.start)).Decode(out)
}

func replayLine(ctx context.Context, file *os.File, fields map[string]replayJSONSpan, conversation, id string, origin, command, operation seam.OpaqueID) (transcriptFileLine, error) {
	var line transcriptFileLine
	for key, value := range map[string]any{
		"version": &line.Version, "entry_id": &line.EntryID, "kind": &line.Kind,
		"conversation_id": &line.ConversationID, "transcript_id": &line.TranscriptID,
		"conversation_generation": &line.ConversationGeneration, "operation_id": &line.OperationID, "role": &line.Role,
		"fact": &line.Fact,
	} {
		if err := replayField(file, fields[key], value, 64<<10); err != nil {
			return line, err
		}
	}
	switch line.Kind {
	case "message":
		m, err := replayMessage(ctx, file, fields["message"])
		if err != nil {
			return line, err
		}
		line.Message = m
		if line.OperationID == "" {
			line.OperationID = m.OperationID
		}
		if m.OperationID == "" {
			m.OperationID = line.OperationID
		}
	case "fact":
		if fields["value"].end > fields["value"].start {
			line.Value = json.RawMessage("null")
		}
	case "result":
		if fields["result"].end > fields["result"].start {
			line.Result = json.RawMessage("null")
		}
	case "admission":
		if err := replayAdmissionFields(ctx, file, fields, &line, origin, command); err != nil {
			return line, err
		}
	}
	if err := validateTranscriptLine(line, conversation, id); err != nil {
		return line, fmt.Errorf("work replay: invalid transcript line: %w", err)
	}
	return line, nil
}

func replayMessage(ctx context.Context, file *os.File, span replayJSONSpan) (*TranscriptFileMessage, error) {
	fields, err := replayFields(ctx, file, span, "message_id", "conversation_id", "conversation_generation", "operation_id", "role", "content")
	if err != nil {
		return nil, err
	}
	m := &TranscriptFileMessage{}
	for key, value := range map[string]any{"message_id": &m.MessageID, "conversation_id": &m.ConversationID, "conversation_generation": &m.Generation, "operation_id": &m.OperationID, "role": &m.Role} {
		if err := replayField(file, fields[key], value, 64<<10); err != nil {
			return nil, err
		}
	}
	if fields["content"].end > fields["content"].start {
		m.Content = json.RawMessage("null")
	}
	return m, nil
}

// scanReplayLines validates every JSON value while retaining only bounded
// selected fields. Whitespace cannot contain a literal newline inside JSONL.
func scanReplayLines(ctx context.Context, file *os.File, size int64, visit func(map[string]replayJSONSpan) error) error {
	p := replayJSON{r: bufio.NewReaderSize(io.NewSectionReader(file, 0, size), 64<<10), ctx: ctx}
	for {
		if _, err := p.peek(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		fields := make(map[string]replayJSONSpan)
		for _, name := range []string{"version", "entry_id", "kind", "conversation_id", "transcript_id", "conversation_generation", "operation_id", "role", "message", "result", "sent_keyframe", "host_prompt_appends", "accepted", "operator_grant", "origin", "fact", "value", "work_replay"} {
			fields[name] = replayJSONSpan{}
		}
		if err := p.value(fields); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("work replay: invalid transcript JSON: %w", err)
		}
		p.space()
		if !p.consume('\n') {
			return fmt.Errorf("work replay: incomplete transcript line")
		}
		if err := visit(fields); err != nil {
			return err
		}
	}
}

package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const nativeSessionLookbackLimit = 128

type nativeOutcomeLookup func(context.Context, string) (string, time.Time, bool, error)

type nativeSessionLookbackError struct {
	cause string
}

func (e *nativeSessionLookbackError) Error() string { return e.cause }

type nativeSessionRead struct {
	pin    transcriptIndexPin
	report transcriptIndexReadReport
}

func (r *nativeSessionRead) count(io transcriptIndexReadReport) {
	r.report.TranscriptBytesRead += io.TranscriptBytesRead
	r.report.TranscriptBytesDecoded += io.TranscriptBytesDecoded
	r.report.LinesDecoded += io.LinesDecoded
	r.report.MetadataBytesRead += io.MetadataBytesRead
}

func (r *nativeSessionRead) page(ctx context.Context, section transcriptIndexSection, key string, out any) error {
	raw, io, err := r.pin.ReadSectionPage(ctx, section, key)
	r.count(io)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: fmt.Errorf("decode %s page %q: %w", section, key, err)}
	}
	return nil
}

// continuationNativeSession finds only the committed native-session fact and
// later head outcomes the native adapter needs to decide whether its thread
// still owns the conversation.
func continuationNativeSession(ctx context.Context, files *TranscriptFiles, conversationID, headID string, generation int64) (nativeSessionFact, *seam.ContinuationThreadSource, bool, error) {
	return continuationNativeSessionFrom(ctx, files, files.FindOperationOutcome, conversationID, headID, generation)
}

func continuationNativeSessionFrom(ctx context.Context, reader transcriptIndexReader, findOutcome nativeOutcomeLookup, conversationID, headID string, generation int64) (fact nativeSessionFact, source *seam.ContinuationThreadSource, found bool, resultErr error) {
	started := time.Now()
	readID := newUUID()
	r := nativeSessionRead{}
	requestedFrom, requestedTo := int64(1), generation
	readFrom, readTo := int64(-1), int64(-1)
	defer func() {
		var cause string
		var typed *transcriptIndexError
		if errors.As(resultErr, &typed) {
			cause = string(typed.Cause)
		}
		var refusal *nativeSessionLookbackError
		if errors.As(resultErr, &refusal) {
			cause = refusal.cause
		}
		level := slog.LevelInfo
		outcome := "qualified"
		if resultErr != nil {
			level, outcome = slog.LevelWarn, "refused"
		}
		slog.Default().Log(ctx, level, "conversation.native_session.lookback",
			"module", string(seam.ModuleConversation), "read_id", readID, "conversation_id", conversationID,
			"requested_from_generation", requestedFrom, "requested_to_generation", requestedTo,
			"read_from_generation", readFrom, "read_to_generation", readTo,
			"lookback_limit", nativeSessionLookbackLimit, "selected_entries", r.report.LinesDecoded,
			"transcript_bytes_read", r.report.TranscriptBytesRead, "transcript_bytes_decoded", r.report.TranscriptBytesDecoded,
			"metadata_bytes_read", r.report.MetadataBytesRead, "elapsed_ms", time.Since(started).Milliseconds(),
			"outcome", outcome, "cause", cause)
	}()
	opts := transcriptIndexReadOptions{Caller: "native_session_lookback", Site: "native_session_lookback",
		Reason: "native_continuation", ReadID: readID, Requirement: transcriptIndexStrict}
	pin, io, err := reader.acquireTranscriptIndex(ctx, conversationID, opts)
	r.count(io)
	if err != nil {
		resultErr = err
		return nativeSessionFact{}, nil, false, err
	}
	defer func() {
		if closeErr := pin.Close(); closeErr != nil {
			resultErr = errors.Join(resultErr, closeErr)
		}
	}()
	r.pin = pin
	snapshot := pin.Metadata()
	if snapshot.Tail.Cause != "" {
		err = &transcriptIndexError{Cause: transcriptIndexTailIncomplete, Err: errors.New("strict native lookback pinned an uncertain tail")}
		resultErr = err
		return nativeSessionFact{}, nil, false, err
	}
	var catalog transcriptIndexCatalog
	if err = r.page(ctx, transcriptIndexCatalogSection, "", &catalog); err != nil {
		resultErr = err
		return nativeSessionFact{}, nil, false, err
	}
	if err = catalog.committedError(); err != nil {
		resultErr = err
		return nativeSessionFact{}, nil, false, err
	}
	requestedFrom = catalog.firstGeneration()
	if catalog.Head == nil || generation > catalog.Head.Generation || generation < catalog.firstGeneration() {
		return nativeSessionFact{}, nil, false, nil
	}
	current, err := nativeSessionReadHead(ctx, &r, conversationID, generation)
	if err != nil {
		resultErr = err
		return nativeSessionFact{}, nil, false, err
	}
	readFrom, readTo = generation, generation
	if current.HeadID != headID {
		return nativeSessionFact{}, nil, false, nil
	}

	heads := map[int64]Head{generation: current}
	turnless := map[int64]bool{}
	var selected *nativeSessionFact
	var candidates int
	iterReport, err := pin.Iterate(ctx, transcriptIndexQuery{
		Posting: transcriptIndexByFact, Key: factNativeSession, NewestFirst: true, Limit: nativeSessionLookbackLimit + 1,
	}, func(loc transcriptIndexLocator) (bool, error) {
		if candidates == nativeSessionLookbackLimit {
			return false, &nativeSessionLookbackError{cause: "native_session_lookback_limit"}
		}
		candidates++
		line, lineIO, readErr := pin.ReadLine(ctx, loc)
		r.count(lineIO)
		if readErr != nil {
			return false, readErr
		}
		if line.Kind != factKinds || line.Fact != factNativeSession {
			return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("native-session posting points to another fact")}
		}
		var fact nativeSessionFact
		if err := json.Unmarshal(line.Value, &fact); err != nil {
			return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
		}
		if fact.Generation > generation || fact.Generation < catalog.firstGeneration() {
			return true, nil
		}
		if readFrom < 0 || fact.Generation < readFrom {
			readFrom = fact.Generation
		}
		if fact.Generation > readTo {
			readTo = fact.Generation
		}
		head, ok := heads[fact.Generation]
		if !ok {
			var headErr error
			head, headErr = nativeSessionReadHead(ctx, &r, conversationID, fact.Generation)
			if headErr != nil {
				return false, headErr
			}
			heads[fact.Generation] = head
		}
		if head.HeadID != fact.HeadID {
			return true, nil
		}
		if fact.Generation > 0 && fact.Generation <= generation &&
			(fact.Session.ProviderSessionID == "" || fact.Session.ProviderTurnID == "") {
			turnless[fact.Generation] = true
		}
		if fact.Session.ProviderSessionID == "" || fact.Session.ProviderTurnID == "" {
			return true, nil
		}
		selected = &fact
		return false, nil
	})
	r.count(iterReport)
	if err != nil {
		resultErr = err
		return nativeSessionFact{}, nil, false, err
	}
	if selected == nil {
		return nativeSessionFact{}, nil, false, nil
	}
	if selected.Generation == generation {
		return *selected, nil, true, nil
	}
	requestedFrom, requestedTo = selected.Generation+1, generation
	if generation-selected.Generation > nativeSessionLookbackLimit {
		err = &nativeSessionLookbackError{cause: "native_session_lookback_limit"}
		resultErr = err
		return nativeSessionFact{}, nil, false, err
	}
	readFrom, readTo = requestedFrom, requestedTo
	later, err := nativeSessionTurnsAfter(ctx, &r, findOutcome, conversationID, heads, selected.Generation, generation, turnless)
	if err != nil {
		resultErr = err
		return nativeSessionFact{}, nil, false, err
	}
	slog.Default().DebugContext(ctx, "conversation.native_session.earlier_line",
		"module", string(seam.ModuleConversation), "conversation_id", conversationID, "head_id", headID,
		"generation", generation, "line_head_id", selected.HeadID, "line_generation", selected.Generation,
		"thread_id", selected.Session.ProviderSessionID, "later_heads", len(later), "read_id", readID)
	return *selected, &seam.ContinuationThreadSource{HeadID: seam.OpaqueID(selected.HeadID),
		Generation: int(selected.Generation), Later: later}, true, nil
}

func nativeSessionReadHead(ctx context.Context, r *nativeSessionRead, conversationID string, generation int64) (Head, error) {
	var head Head
	if err := r.page(ctx, transcriptIndexCatalogSection, indexedHeadKey(generation), &head); err != nil {
		return Head{}, err
	}
	if head.Generation != generation || head.ConversationID != conversationID || head.HeadID == "" {
		return Head{}, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("native-session head page has mismatched coordinates")}
	}
	return head, nil
}

func nativeSessionTurnsAfter(ctx context.Context, r *nativeSessionRead, findOutcome nativeOutcomeLookup, conversationID string,
	heads map[int64]Head, from, to int64, turnless map[int64]bool) ([]seam.ContinuationLaterTurn, error) {
	var out []seam.ContinuationLaterTurn
	remaining := nativeSessionLookbackLimit
	for generation := from + 1; generation <= to; generation++ {
		head, ok := heads[generation]
		if !ok {
			var err error
			head, err = nativeSessionReadHead(ctx, r, conversationID, generation)
			if err != nil {
				return nil, err
			}
			heads[generation] = head
		}
		turn := seam.ContinuationLaterTurn{HeadID: seam.OpaqueID(head.HeadID), Generation: int(generation), NativeLine: turnless[generation]}
		var selected *seam.Result
		io, err := r.pin.Iterate(ctx, transcriptIndexQuery{Posting: transcriptIndexByGeneration, Generation: generation, Limit: remaining + 1}, func(loc transcriptIndexLocator) (bool, error) {
			if remaining == 0 {
				return false, &nativeSessionLookbackError{cause: "native_session_lookback_limit"}
			}
			remaining--
			if loc.Kind != "result" {
				return true, nil
			}
			line, lineIO, err := r.pin.ReadLine(ctx, loc)
			r.count(lineIO)
			if err != nil {
				return false, err
			}
			if line.Kind != "result" {
				return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: errors.New("generation posting points to a non-result")}
			}
			var result seam.Result
			if err := json.Unmarshal(line.Result, &result); err != nil {
				return false, &transcriptIndexError{Cause: transcriptIndexEvidenceUnreadable, Err: err}
			}
			if int64(result.ConversationGeneration) != generation || result.OperationID == "" {
				return true, nil
			}
			outcome, _, found, err := findOutcome(ctx, string(result.OperationID))
			if err != nil {
				return false, err
			}
			if !found || outcome != string(result.Outcome) {
				return true, nil
			}
			copy := result
			selected = &copy
			return true, nil
		})
		r.count(io)
		if err != nil {
			return nil, err
		}
		if selected != nil {
			turn.OperationID, turn.Outcome = selected.OperationID, selected.Outcome
			turn.Binding = selected.ActualBinding
			turn.RouteModel = seam.CloneRouteModelCoordinate(selected.ActualRouteModel)
		}
		out = append(out, turn)
	}
	return out, nil
}

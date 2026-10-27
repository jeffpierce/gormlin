package conversation

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const transcriptFileVersion = 1

// TranscriptFileRef is an SQL-side address into one append-only JSONL file.
// Content is never copied into this reference.
type TranscriptFileRef struct {
	TranscriptID string `json:"transcript_id"`
	EntryID      string `json:"entry_id"`
	Digest       string `json:"digest"`
}

// TranscriptFileMessage mirrors the persisted transcript fields that Message
// owns, including host metadata that Message intentionally excludes from
// default JSON serialization. Content remains canonical seam.Content JSON.
type TranscriptFileMessage struct {
	MessageID            string                         `json:"message_id"`
	ConversationID       string                         `json:"conversation_id"`
	Generation           int64                          `json:"conversation_generation"`
	Role                 string                         `json:"role"`
	OperationID          string                         `json:"operation_id,omitempty"`
	Outcome              seam.Outcome                   `json:"outcome,omitempty"`
	CreatedAt            time.Time                      `json:"created_at"`
	Content              json.RawMessage                `json:"content"`
	InboxItems           []seam.InboxItem               `json:"inbox_items,omitempty"`
	AcceptedAt           *time.Time                     `json:"accepted_at,omitempty"`
	WorkingTurns         *seam.WorkingTurnSequence      `json:"working_turns,omitempty"`
	Provenance           *seam.TranscriptProvenance     `json:"provenance,omitempty"`
	AgentDefinition      *seam.AcceptedAgentDefinition  `json:"agent_definition,omitempty"`
	FinalAssistantReport *seam.AssistantReportReference `json:"final_assistant_report,omitempty"`
	SentKeyframe         *string                        `json:"sent_keyframe,omitempty"`
	HostPromptAppends    []seam.HostPromptAppend        `json:"host_prompt_appends,omitempty"`
}

type transcriptFileLine struct {
	Version                int                     `json:"version"`
	EntryID                string                  `json:"entry_id"`
	Kind                   string                  `json:"kind"`
	ConversationID         string                  `json:"conversation_id"`
	TranscriptID           string                  `json:"transcript_id"`
	ConversationGeneration int64                   `json:"conversation_generation"`
	OperationID            string                  `json:"operation_id,omitempty"`
	Role                   string                  `json:"role,omitempty"`
	At                     time.Time               `json:"at"`
	Message                *TranscriptFileMessage  `json:"message,omitempty"`
	Result                 json.RawMessage         `json:"result,omitempty"`
	InputDigest            string                  `json:"input_digest,omitempty"`
	SentKeyframe           *string                 `json:"sent_keyframe,omitempty"`
	HostPromptAppends      []seam.HostPromptAppend `json:"host_prompt_appends,omitempty"`
	Fact                   string                  `json:"fact,omitempty"`
	Value                  json.RawMessage         `json:"value,omitempty"`
	// digest is the SHA-256 of the line's bytes on disk, recorded in the SQL
	// reference row. Reads never compare it: the JSONL line is the transcript.
	digest string
}

// lineDigest is the SQL-side digest of one JSONL line, without its newline.
func lineDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

type transcriptFileState struct {
	byID    map[string]transcriptFileLine
	ordered []transcriptFileLine
}

// TranscriptFiles implements the quarry's append-only JSONL generation model
// for a conversation's canonical bodies. ConversationID is the stable logical
// and physical identity here because this domain has no transcript rotation;
// head generation remains an entry coordinate, never a physical file ID.
type TranscriptFiles struct {
	root string
	mu   sync.Mutex
	open map[string]*transcriptFileState
}

// NewTranscriptFiles binds the transcript authority to an explicit absolute
// root selected by the profile owner.
func NewTranscriptFiles(root string) (*TranscriptFiles, error) {
	if !filepath.IsAbs(root) {
		return nil, errors.New("conversation transcript root must be an absolute path")
	}
	clean := filepath.Clean(root)
	if err := os.MkdirAll(clean, 0o700); err != nil {
		return nil, fmt.Errorf("create conversation transcript root: %w", err)
	}
	return &TranscriptFiles{root: clean, open: make(map[string]*transcriptFileState)}, nil
}

// TranscriptID follows the quarry's gen:<hex identity> convention. The file
// name uses the same bytes without a colon for Windows path compatibility.
func TranscriptID(conversationID string) (string, error) {
	if strings.TrimSpace(conversationID) == "" {
		return "", errors.New("conversation transcript identity is empty")
	}
	return "gen:" + hex.EncodeToString([]byte(conversationID)), nil
}

func (f *TranscriptFiles) path(conversationID string) (string, string, error) {
	id, err := TranscriptID(conversationID)
	if err != nil {
		return "", "", err
	}
	name := "gen-" + strings.TrimPrefix(id, "gen:") + ".jsonl"
	return filepath.Join(f.root, name), id, nil
}

func messageEntryID(conversationID string, generation int64, role string) string {
	return digestID(conversationID + "\x00message\x00" + fmt.Sprint(generation) + "\x00" + role)
}

func resultEntryID(conversationID, operationID string, generation int64) string {
	return digestID(conversationID + "\x00result\x00" + operationID + "\x00" + fmt.Sprint(generation))
}

func digestID(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func (f *TranscriptFiles) state(conversationID string) (*transcriptFileState, string, string, error) {
	path, transcriptID, err := f.path(conversationID)
	if err != nil {
		return nil, "", "", err
	}
	if state := f.open[conversationID]; state != nil {
		return state, path, transcriptID, nil
	}
	state, err := loadTranscriptFile(path, conversationID, transcriptID)
	if err != nil {
		return nil, "", "", err
	}
	f.open[conversationID] = state
	return state, path, transcriptID, nil
}

func loadTranscriptFile(path, conversationID, transcriptID string) (*transcriptFileState, error) {
	state := &transcriptFileState{byID: make(map[string]transcriptFileLine)}
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open conversation transcript %q: %w", transcriptID, err)
	}
	defer file.Close()
	reader := bufio.NewReader(file)
	for lineNumber := 1; ; lineNumber++ {
		raw, readErr := reader.ReadBytes('\n')
		if len(raw) > 0 {
			terminated := raw[len(raw)-1] == '\n'
			if !terminated {
				break // Ignore only a torn final JSONL line.
			}
			var line transcriptFileLine
			body := bytes.TrimSuffix(raw, []byte{'\n'})
			if err := json.Unmarshal(body, &line); err != nil {
				return nil, fmt.Errorf("decode conversation transcript %q line %d: %w", transcriptID, lineNumber, err)
			}
			line.digest = lineDigest(body)
			if err := validateTranscriptLine(line, conversationID, transcriptID); err != nil {
				return nil, fmt.Errorf("validate conversation transcript %q line %d: %w", transcriptID, lineNumber, err)
			}
			if _, exists := state.byID[line.EntryID]; exists {
				return nil, fmt.Errorf("conversation transcript %q repeats entry %s", transcriptID, line.EntryID)
			}
			state.byID[line.EntryID] = line
			state.ordered = append(state.ordered, line)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return nil, fmt.Errorf("read conversation transcript %q: %w", transcriptID, readErr)
		}
	}
	return state, nil
}

func validateTranscriptLine(line transcriptFileLine, conversationID, transcriptID string) error {
	if line.Version != transcriptFileVersion || line.ConversationID != conversationID || line.TranscriptID != transcriptID || line.EntryID == "" {
		return errors.New("identity or format version mismatch")
	}
	switch line.Kind {
	case "message":
		if line.Message == nil || line.Message.MessageID == "" || line.Message.ConversationID != conversationID ||
			line.Message.Generation != line.ConversationGeneration || line.Message.Role != line.Role ||
			(line.Role != "user" && line.Role != "assistant") || len(line.Message.Content) == 0 {
			return errors.New("malformed message entry")
		}
	case "result":
		if line.OperationID == "" || len(line.Result) == 0 || line.InputDigest == "" {
			return errors.New("malformed terminal result entry")
		}
	case "fact":
		if line.Fact == "" || len(line.Value) == 0 {
			return errors.New("malformed conversation fact entry")
		}
	default:
		return errors.New("unknown transcript entry kind")
	}
	return nil
}

func (f *TranscriptFiles) appendLine(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, path, transcriptID, err := f.state(conversationID)
	if err != nil {
		return TranscriptFileRef{}, err
	}
	line.Version, line.TranscriptID, line.ConversationID = transcriptFileVersion, transcriptID, conversationID
	if err := validateTranscriptLine(line, conversationID, transcriptID); err != nil {
		return TranscriptFileRef{}, err
	}
	if prior, exists := state.byID[line.EntryID]; exists {
		if !sameTranscriptEntry(prior, line) && !reusesFlattenedLine(prior, line) {
			return TranscriptFileRef{}, fmt.Errorf("conversation transcript entry %s conflicts with retry", line.EntryID)
		}
		return transcriptRef(prior), nil
	}
	if err := repairTornTranscriptTail(path); err != nil {
		return TranscriptFileRef{}, err
	}
	data, err := json.Marshal(line)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("encode conversation transcript entry: %w", err)
	}
	line.digest = lineDigest(data)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("open conversation transcript for append: %w", err)
	}
	if _, err = file.Write(append(data, '\n')); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		delete(f.open, conversationID)
		return TranscriptFileRef{}, fmt.Errorf("append conversation transcript entry: %w", err)
	}
	state.byID[line.EntryID] = line
	state.ordered = append(state.ordered, line)
	return transcriptRef(line), nil
}

// AppendMessage durably appends or reuses one committed message line. Its
// stable key is conversation/generation/role, matching the domain's one pair
// per committed generation. On an assistant retry, it returns the first
// synced message ID instead of creating an orphan duplicate identity.
func (f *TranscriptFiles) AppendMessage(ctx context.Context, message Message, generation int64, role, operationID string) (Message, TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return Message{}, TranscriptFileRef{}, err
	}
	if message.CreatedAt.IsZero() {
		message.CreatedAt = time.Now().UTC()
	}
	message.Generation, message.Role, message.OperationID = generation, role, operationID
	entry := TranscriptFileMessage{
		MessageID: message.MessageID, ConversationID: message.ConversationID, Generation: generation,
		Role: role, OperationID: operationID, Outcome: message.Outcome, CreatedAt: message.CreatedAt.UTC(),
		Content: append(json.RawMessage(nil), message.Content...), InboxItems: append([]seam.InboxItem(nil), message.InboxItems...),
		AcceptedAt: message.AcceptedAt, WorkingTurns: message.WorkingTurns, Provenance: message.Provenance,
		AgentDefinition: message.AgentDefinition, FinalAssistantReport: message.FinalAssistantReport,
		SentKeyframe: message.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), message.HostPromptAppends...),
	}
	line := transcriptFileLine{EntryID: messageEntryID(message.ConversationID, generation, role), Kind: "message",
		ConversationGeneration: generation, OperationID: operationID, Role: role, At: message.CreatedAt.UTC(), Message: &entry}
	ref, err := f.appendLine(message.ConversationID, line)
	if err != nil {
		return Message{}, TranscriptFileRef{}, err
	}
	f.mu.Lock()
	stored := f.open[message.ConversationID].byID[ref.EntryID]
	f.mu.Unlock()
	if stored.Message == nil {
		return Message{}, TranscriptFileRef{}, errors.New("conversation transcript message reference is malformed")
	}
	return Message{
		MessageID: stored.Message.MessageID, ConversationID: stored.Message.ConversationID,
		Generation: stored.Message.Generation, Role: stored.Message.Role, OperationID: stored.Message.OperationID,
		Outcome: stored.Message.Outcome, CreatedAt: stored.Message.CreatedAt,
		Content: append(json.RawMessage(nil), stored.Message.Content...), InboxItems: append([]seam.InboxItem(nil), stored.Message.InboxItems...),
		AcceptedAt: stored.Message.AcceptedAt, WorkingTurns: stored.Message.WorkingTurns, Provenance: stored.Message.Provenance,
		AgentDefinition: stored.Message.AgentDefinition, FinalAssistantReport: stored.Message.FinalAssistantReport,
		SentKeyframe: stored.Message.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), stored.Message.HostPromptAppends...),
	}, ref, nil
}

// AppendResult stores a complete terminal result as a JSONL body entry. The
// caller records only its exact reference in the SQL workflow projection.
func (f *TranscriptFiles) AppendResult(ctx context.Context, conversationID, operationID string, generation int64,
	inputDigest string, result json.RawMessage, sentKeyframe *string, appends []seam.HostPromptAppend) (TranscriptFileRef, error) {
	if err := ctx.Err(); err != nil {
		return TranscriptFileRef{}, err
	}
	if len(result) == 0 || inputDigest == "" || operationID == "" {
		return TranscriptFileRef{}, errors.New("conversation transcript result identity is incomplete")
	}
	line := transcriptFileLine{EntryID: resultEntryID(conversationID, operationID, generation), Kind: "result",
		ConversationGeneration: generation, OperationID: operationID, InputDigest: inputDigest,
		At: time.Now().UTC(), Result: append(json.RawMessage(nil), result...), SentKeyframe: sentKeyframe,
		HostPromptAppends: append([]seam.HostPromptAppend(nil), appends...)}
	return f.appendLine(conversationID, line)
}

// ReadEntry returns the transcript line an SQL-side reference names.
func (f *TranscriptFiles) ReadEntry(ctx context.Context, conversationID string, ref TranscriptFileRef) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	line, ok := state.byID[ref.EntryID]
	if !ok {
		return nil, fmt.Errorf("conversation transcript entry %s is missing", ref.EntryID)
	}
	if line.Kind == "message" && line.Message != nil {
		return append(json.RawMessage(nil), line.Message.Content...), nil
	}
	if line.Kind == "result" {
		return append(json.RawMessage(nil), line.Result...), nil
	}
	return nil, errors.New("conversation transcript reference has an unsupported entry kind")
}

// ReadMessage returns every field of the committed message line a reference
// names.
func (f *TranscriptFiles) ReadMessage(ctx context.Context, conversationID string, ref TranscriptFileRef) (Message, error) {
	if err := ctx.Err(); err != nil {
		return Message{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return Message{}, err
	}
	line, ok := state.byID[ref.EntryID]
	if !ok || line.Kind != "message" || line.Message == nil {
		return Message{}, fmt.Errorf("conversation transcript message entry %s is missing", ref.EntryID)
	}
	m := line.Message
	return Message{
		MessageID: m.MessageID, ConversationID: m.ConversationID, Generation: m.Generation,
		Role: m.Role, OperationID: m.OperationID, Outcome: m.Outcome, CreatedAt: m.CreatedAt,
		Content: append(json.RawMessage(nil), m.Content...), InboxItems: append([]seam.InboxItem(nil), m.InboxItems...),
		AcceptedAt: m.AcceptedAt, WorkingTurns: m.WorkingTurns, Provenance: m.Provenance,
		AgentDefinition: m.AgentDefinition, FinalAssistantReport: m.FinalAssistantReport,
		SentKeyframe: m.SentKeyframe, HostPromptAppends: append([]seam.HostPromptAppend(nil), m.HostPromptAppends...),
	}, nil
}

func (f *TranscriptFiles) FindResult(ctx context.Context, conversationID, operationID string, generation int64) (json.RawMessage, string, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, "", false, err
	}
	line, ok := state.byID[resultEntryID(conversationID, operationID, generation)]
	if !ok {
		return nil, "", false, nil
	}
	return append(json.RawMessage(nil), line.Result...), line.InputDigest, true, nil
}

// Lines returns a stable ordered view for migration receipts and standalone
// inspection. It never joins through SQL.
func (f *TranscriptFiles) Lines(ctx context.Context, conversationID string) ([]json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return nil, err
	}
	lines := append([]transcriptFileLine(nil), state.ordered...)
	sortTranscriptLines(lines)
	out := make([]json.RawMessage, len(lines))
	for i, line := range lines {
		out[i], err = json.Marshal(line)
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// transcriptRef addresses a cached line by the digest of its on-disk bytes.
func transcriptRef(line transcriptFileLine) TranscriptFileRef {
	return TranscriptFileRef{TranscriptID: line.TranscriptID, EntryID: line.EntryID, Digest: line.digest}
}

func sameTranscriptEntry(a, b transcriptFileLine) bool {
	// At is append bookkeeping. A retry must reuse the synced line even if the
	// process timestamp advanced before it retried the same logical entry.
	a.At, b.At = time.Time{}, time.Time{}
	// The assistant message ID is recovered from the already-synced entry on
	// a retry; its requested ID may have been freshly minted before the crash.
	if a.Kind == "message" && a.Role == "assistant" && a.Message != nil && b.Message != nil {
		left, right := *a.Message, *b.Message
		left.MessageID, right.MessageID = "", ""
		left.CreatedAt, right.CreatedAt = time.Time{}, time.Time{}
		a.Message, b.Message = &left, &right
	} else if a.Kind == "message" && a.Message != nil && b.Message != nil {
		left, right := *a.Message, *b.Message
		left.CreatedAt, right.CreatedAt = time.Time{}, time.Time{}
		a.Message, b.Message = &left, &right
	}
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

func repairTornTranscriptTail(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open conversation transcript for recovery: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, info.Size()-1); err != nil {
		return err
	}
	if last[0] == '\n' {
		return nil
	}
	const blockSize = 32 * 1024
	position := info.Size()
	buffer := make([]byte, blockSize)
	for position > 0 {
		start := position - blockSize
		if start < 0 {
			start = 0
		}
		chunk := buffer[:position-start]
		if _, err := file.ReadAt(chunk, start); err != nil {
			return err
		}
		if index := bytes.LastIndexByte(chunk, '\n'); index >= 0 {
			if err := file.Truncate(start + int64(index+1)); err != nil {
				return fmt.Errorf("truncate torn conversation transcript tail: %w", err)
			}
			return file.Sync()
		}
		position = start
	}
	if err := file.Truncate(0); err != nil {
		return fmt.Errorf("truncate torn conversation transcript file: %w", err)
	}
	return file.Sync()
}

func sortTranscriptLines(lines []transcriptFileLine) {
	sort.Slice(lines, func(i, j int) bool {
		if lines[i].ConversationGeneration != lines[j].ConversationGeneration {
			return lines[i].ConversationGeneration < lines[j].ConversationGeneration
		}
		if lines[i].Kind != lines[j].Kind {
			return lines[i].Kind < lines[j].Kind
		}
		return lines[i].EntryID < lines[j].EntryID
	})
}

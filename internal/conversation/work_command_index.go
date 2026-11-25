package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// workCommandIndex says, for one transcript folder (its active home and its
// archive, compressed or not), which retained transcripts hold
//
//   - an admission line or a work decision of a command id. Those two lines
//     are all that readRetainedWorkCommand recognises, so a transcript the
//     index does not name for a command cannot hold that command, and the
//     duplicate-send guard reads only the transcripts the index names instead
//     of every retained byte;
//   - a terminal result line of an operation id, which is all that
//     FindOperationOutcome reads, so it parses the one transcript named
//     instead of every conversation.
//
// It is built once per process from the transcripts (build): boot starts it
// after the first window is published (StartWorkCommandIndex), and a lookup
// that comes first starts it and waits. It is kept by this process's own
// writes, the only writes a transcript gets (writeTranscriptBytes):
// appendLineLocked adds the id before the line's bytes are written, so a line
// on disk is never missing from the index; a write that then fails leaves an
// extra name, which a lookup reads, finds empty and logs. A deleted transcript
// is forgotten after its file is gone. Archiving and restoring keep the
// conversation id, so they change nothing here.
type workCommandIndex struct {
	root  string // the active home; its archive is root/archive
	once  sync.Once
	ready chan struct{}

	mu        sync.Mutex
	names     map[indexKey][]string // command or operation id -> conversations whose lines name it
	unread    map[string]string     // conversation -> why its lines could not be indexed
	building  bool
	forgotten map[string]bool // deleted while the build ran; the build does not add them back
	unusable  error           // the build could not list a home; lookups read every transcript
}

// indexKey is a work command id (admission or decision) or, with operation
// set, an operation id (terminal result).
type indexKey struct {
	operation bool
	id        seam.OpaqueID
}

var workCommandIndexes sync.Map // summaryBookKey(active root) -> *workCommandIndex

func workCommandIndexFor(files *TranscriptFiles) *workCommandIndex {
	root := files.root
	if files.placementRoot != "" {
		root = files.placementRoot
	}
	key := summaryBookKey(root)
	if value, ok := workCommandIndexes.Load(key); ok {
		return value.(*workCommandIndex)
	}
	value, _ := workCommandIndexes.LoadOrStore(key, &workCommandIndex{root: filepath.Clean(root), ready: make(chan struct{}),
		names: map[indexKey][]string{}, unread: map[string]string{}, forgotten: map[string]bool{}})
	return value.(*workCommandIndex)
}

// start begins the one build of this folder's index in the background.
func (x *workCommandIndex) start() { x.once.Do(func() { go x.build() }) }

// StartWorkCommandIndex begins reading the transcripts into the work command
// and operation index in the background. Boot calls it once the chat is up,
// so the read does not compete with the first paint.
func (s *Store) StartWorkCommandIndex() {
	if files, err := s.archiveFiles(); err == nil {
		workCommandIndexFor(files).start()
	}
}

// workCommandLookup is what the index holds for one id.
type workCommandLookup struct {
	conversations []string // transcripts with a line naming the id
	unread        []string // transcripts whose lines could not be indexed; each may hold any id
	unusable      error    // the index was not built; every transcript must be read
}

// lookup waits for the build (started here if nothing started it) and
// returns the transcripts that can hold key.
func (x *workCommandIndex) lookup(ctx context.Context, key indexKey) (workCommandLookup, error) {
	x.start()
	select {
	case <-x.ready:
	case <-ctx.Done():
		return workCommandLookup{}, ctx.Err()
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	out := workCommandLookup{conversations: append([]string(nil), x.names[key]...), unusable: x.unusable}
	for conversation := range x.unread {
		out.unread = append(out.unread, conversation)
	}
	return out, nil
}

func (x *workCommandIndex) add(key indexKey, conversation string, fromBuild bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if fromBuild && x.forgotten[conversation] {
		return
	}
	for _, known := range x.names[key] {
		if known == conversation {
			return
		}
	}
	x.names[key] = append(x.names[key], conversation)
}

func (x *workCommandIndex) markUnread(conversation, cause string, fromBuild bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if fromBuild && x.forgotten[conversation] {
		return
	}
	x.unread[conversation] = cause
}

// forget drops a deleted transcript. It is called after the file is gone.
func (x *workCommandIndex) forget(conversation string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for key, conversations := range x.names {
		for i, known := range conversations {
			if known == conversation {
				conversations = append(conversations[:i:i], conversations[i+1:]...)
				break
			}
		}
		if len(conversations) == 0 {
			delete(x.names, key)
		} else {
			x.names[key] = conversations
		}
	}
	delete(x.unread, conversation)
	if x.building {
		x.forgotten[conversation] = true
	}
}

// noteWorkCommandLine indexes line before appendLineLocked writes it, and
// returns the command id it indexed ("" for a line that names none, and for a
// result line, indexed by its operation). A line whose payload cannot be read
// is marked unread, so every lookup whose id its bytes contain reads its
// transcript, as the scan before the index did. An empty id read cleanly
// names nothing and is not indexed.
func noteWorkCommandLine(f *TranscriptFiles, conversation string, line transcriptFileLine) seam.OpaqueID {
	var command seam.OpaqueID
	var err error
	switch {
	case line.Kind == "result":
		if line.OperationID != "" {
			workCommandIndexFor(f).add(indexKey{operation: true, id: seam.OpaqueID(line.OperationID)}, conversation, false)
		}
		return ""
	case line.Kind == "admission":
		command, err = admissionCommandID(line.Accepted)
	case line.Kind == factKinds && line.Fact == workDecisionFact:
		command, err = decisionCommandID(line.Value)
	default:
		return ""
	}
	if err == nil && command == "" {
		return "" // no lookup asks for an empty id, so the line is evidence of nothing
	}
	x := workCommandIndexFor(f)
	if err != nil {
		cause := err.Error()
		x.markUnread(conversation, cause, false)
		slog.Default().Warn("work command index cannot read the command id of a line being written", "module", string(seam.ModuleConversation),
			"conversation_id", conversation, "entry_id", line.EntryID, "kind", line.Kind, "cause", cause,
			"effect", "every work command lookup reads this transcript directly until the next start")
		return ""
	}
	x.add(indexKey{id: command}, conversation, false)
	return command
}

// admissionCommandID is the command_id of an admission line's accepted payload, the field readRetainedWorkCommand compares.
func admissionCommandID(accepted json.RawMessage) (seam.OpaqueID, error) {
	var value struct {
		CommandID seam.OpaqueID `json:"command_id"`
	}
	err := json.Unmarshal(accepted, &value)
	return value.CommandID, err
}

// decisionCommandID is decision.command.command_id of a work decision fact, the field readWorkDecisionFact compares.
func decisionCommandID(value json.RawMessage) (seam.OpaqueID, error) {
	var decision struct {
		Decision struct {
			Command struct {
				CommandID seam.OpaqueID `json:"command_id"`
			} `json:"command"`
		} `json:"decision"`
	}
	err := json.Unmarshal(value, &decision)
	return decision.Decision.Command.CommandID, err
}

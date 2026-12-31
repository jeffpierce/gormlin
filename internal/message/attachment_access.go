package message

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// An attached file rides the turn as an immutable object reference, so a route
// that cannot take it natively still leaves a tool able to read its actual
// bytes. The host stamps that reader on tools.ExecutionContext.ReadAttachment:
// the digest of a document this dispatch carried, a byte offset and a bounded
// limit in, base64 of exactly those bytes out, plus where the next chunk starts.
//
// A tool may name only a digest the current command, its inbox batch or its
// replayed working turns carry: never a path, never an object the turn did not
// attach.

const (
	// One call reads at most attachmentReadMaxBytes, and attachmentReadDefaultBytes
	// when the caller names no limit: a 128 MiB document becomes many pieces.
	attachmentReadDefaultBytes = 32768
	attachmentReadMaxBytes     = 65536
	attachmentReadEncoding     = "base64"
	attachmentReadSource       = "internal/message.attachmentAccess"
	attachmentReadNote         = "offset, length and size are bytes; data is base64 of exactly length bytes starting at offset"
)

// attachmentDocument is one attached file's immutable metadata.
type attachmentDocument struct {
	filename  string
	mediaType string
	size      int64
}

// attachmentAccessSet is the document set one dispatch carried. It copies
// metadata only: no job, command, inbox batch or transcript pointer survives,
// because a tool context can outlive the turn that built it.
type attachmentAccessSet struct {
	reader ImageObjectReader
	mu     sync.RWMutex
	docs   map[string]attachmentDocument
	log    *slog.Logger
}

// attachmentAccess builds the host-stamped reader for one dispatch and wires it
// onto the execution context in dispatchToolContextOn.
func (a *Authority) attachmentAccess(job *dispatchJob) func(context.Context, string, int, int) (tools.ToolResult, error) {
	set := &attachmentAccessSet{docs: map[string]attachmentDocument{}}
	if job != nil {
		job.attachmentAccessSet = set
	}
	if a == nil || job == nil {
		return set.read
	}
	if a.imageObjects != nil {
		set.reader = attachmentReader(a.imageObjects)
	}
	if a.log != nil && job.op != nil {
		set.log = a.logWith(job.op.operationID, job.op.traceID)
	}
	set.collect(job.cmd.Input.Blocks)
	for _, item := range job.inboxBoundaryBatch {
		if item.Origin == seam.InboxOriginOperator {
			set.collect(item.Content.Blocks)
		}
	}
	if job.working != nil {
		for _, turn := range job.working.Turns {
			if turn.Role == seam.WorkingTurnUser {
				set.collect(turn.Content.Blocks)
			}
		}
	}
	if set.log != nil {
		set.log.Debug("message: attachment reader built", "decision_point", "attachment_access",
			"documents", len(set.docs), "effect", "exactly these digests are readable by tools")
	}
	return set.read
}

func (s *attachmentAccessSet) collect(blocks []seam.ContentBlock) {
	for _, block := range blocks {
		if block.Type != seam.ContentBlockDocument || len(block.Data) != 0 {
			continue
		}
		ref, err := contentObjectRef(block)
		if err != nil || !validAttachmentDigest(ref.Digest) {
			continue
		}
		s.docs[ref.Digest] = attachmentDocument{filename: block.Filename, mediaType: ref.MediaType, size: ref.Size}
	}
}

// refresh adds only canonical user documents at each real provider boundary.
// The tool callback owns this metadata set, never the job or transcript.
func (s *attachmentAccessSet) refresh(req seam.DispatchRequest) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.collect(req.Command.Input.Blocks)
	collectTurns := func(turns *seam.WorkingTurnSequence) {
		if turns != nil {
			for _, turn := range turns.Turns {
				if turn.Role == seam.WorkingTurnUser {
					s.collect(turn.Content.Blocks)
				}
			}
		}
	}
	for _, entry := range req.History.Entries {
		s.collect(entry.Input.Blocks)
		for _, item := range entry.InboxItems {
			if item.Origin == seam.InboxOriginOperator {
				s.collect(item.Content.Blocks)
			}
		}
		collectTurns(entry.WorkingTurns)
	}
	collectTurns(req.WorkingTurns)
	if s.log != nil {
		s.log.Debug("message: attachment access refreshed", "decision_point", "attachment_access", "documents", len(s.docs), "cause", "canonical_user_documents")
	}
}

// attachmentReadReply is the tool result body: "end" says this is the last
// chunk and "next_offset" is where the next call starts.
type attachmentReadReply struct {
	Digest     string `json:"digest"`
	Filename   string `json:"filename"`
	MediaType  string `json:"media_type"`
	Size       int64  `json:"size"`
	Offset     int64  `json:"offset"`
	Length     int    `json:"length"`
	NextOffset *int64 `json:"next_offset"`
	End        bool   `json:"end"`
	Encoding   string `json:"encoding"`
	Data       string `json:"data"`
	Note       string `json:"note"`
}

// read serves one host-stamped attachment read.
func (s *attachmentAccessSet) read(ctx context.Context, digest string, offset, limit int) (tools.ToolResult, error) {
	if s == nil {
		return s.refuse("attachment_reader_unavailable", "this execution has no attachment reader")
	}
	if ctx != nil && ctx.Err() != nil {
		return tools.ToolResult{}, ctx.Err()
	}
	s.mu.RLock()
	doc, found := s.docs[digest]
	docCount := len(s.docs)
	s.mu.RUnlock()
	if !found {
		if !validAttachmentDigest(digest) {
			s.logRead("attachment_digest_invalid", slog.LevelWarn, "argument", boundedName(digest),
				"cause", "not a lowercase sha256 digest", "effect", "nothing read; attachments are read by digest, never by path")
			return s.refuse("attachment_digest_invalid", fmt.Sprintf(
				"attachment %q is not the digest of an attached file: name the 64-character lowercase sha256 digest from the file's note, never a path", boundedName(digest)))
		}
		s.logRead("attachment_not_attached", slog.LevelWarn, "digest", digest,
			"readable_documents", docCount, "cause", "digest is not one of this dispatch's user documents",
			"effect", "nothing read")
		return s.refuse("attachment_not_attached", fmt.Sprintf(
			"attachment %s is not a document this turn attached; %d document(s) are readable by digest", digest, docCount))
	}
	start, length, ok := attachmentRange(offset, limit, doc.size)
	if !ok {
		return s.refuse("attachment_offset_out_of_range", fmt.Sprintf(
			"attachment %s is %d bytes; offset %d is past the end", digest, doc.size, offset))
	}
	if s.reader == nil {
		return s.refuse("attachment_reader_unavailable", "no attachment object resolver is configured for this execution")
	}
	data, err := s.bytesAt(ctx, objects.Ref{Digest: digest, MediaType: doc.mediaType, Size: doc.size}, start, length)
	if err != nil {
		s.logRead("attachment_read_failed", slog.LevelWarn, "digest", digest,
			"filename", boundedName(doc.filename), "offset", start, "length", length, "size", doc.size,
			"cause", boundedName(err.Error()), "effect", "nothing read")
		return s.refuse("attachment_unreadable", fmt.Sprintf("attachment %s could not be read: %v", digest, err))
	}
	end := start+len(data) >= int(doc.size)
	reply := attachmentReadReply{
		Digest: digest, Filename: doc.filename, MediaType: doc.mediaType, Size: doc.size,
		Offset: int64(start), Length: len(data), End: end, Encoding: attachmentReadEncoding,
		Data: base64.StdEncoding.EncodeToString(data), Note: attachmentReadNote,
	}
	if !end {
		next := int64(start + len(data))
		reply.NextOffset = &next
	}
	s.logRead("attachment_read_served", slog.LevelDebug, "digest", digest,
		"filename", boundedName(doc.filename), "offset", start, "length", len(data), "size", doc.size,
		"media_type", doc.mediaType, "end", end, "next_offset", reply.NextOffset)
	body, err := json.Marshal(reply)
	if err != nil {
		return s.refuse("attachment_read_encoded_failed", fmt.Sprintf("attachment %s could not be encoded: %v", digest, err))
	}
	return tools.ToolResult{Content: string(body)}, nil
}

// bytesAt reads exactly length bytes at start, by the store's own path so a
// large document is never held in memory. The caller's store is copied, never
// changed.
func (s *attachmentAccessSet) bytesAt(ctx context.Context, ref objects.Ref, start, length int) ([]byte, error) {
	if _, ok := attachmentPathStore(s.reader); ok {
		file, err := openVerifiedAttachment(ctx, s.reader, ref)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		data := make([]byte, length)
		read, err := file.ReadAt(data, int64(start))
		if err != nil && err != io.EOF {
			return nil, err
		}
		if read != length {
			return nil, fmt.Errorf("read %d bytes of %d at offset %d", read, length, start)
		}
		return data, nil
	}
	data, err := s.reader.Read(ctx, ref)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != ref.Size {
		return nil, fmt.Errorf("saved object is %d bytes but the attachment says %d", len(data), ref.Size)
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != ref.Digest {
		return nil, fmt.Errorf("saved object digest does not match attachment")
	}
	return data[start : start+length], nil
}

// attachmentPathStore copies the resolver as a filesystem store whose per-store
// bound is the document limit, so a 128 MiB reference is valid.
func attachmentPathStore(reader ImageObjectReader) (objects.Store, bool) {
	var store objects.Store
	switch typed := reader.(type) {
	case objects.Store:
		store = typed
	case *objects.Store:
		if typed == nil {
			return objects.Store{}, false
		}
		store = *typed
	default:
		return objects.Store{}, false
	}
	if store.Limit < objects.MaxAttachmentSize {
		store.Limit = objects.MaxAttachmentSize
	}
	return store, true
}

// attachmentRange clamps one read to the document. An empty tail (offset at the
// end) is a valid read of zero bytes; an offset past the end is not.
func attachmentRange(offset, limit int, size int64) (int, int, bool) {
	if offset < 0 {
		offset = 0
	}
	if int64(offset) > size {
		return 0, 0, false
	}
	if limit <= 0 {
		limit = attachmentReadDefaultBytes
	}
	limit = min(limit, attachmentReadMaxBytes, int(size-int64(offset)))
	return offset, limit, true
}

func validAttachmentDigest(digest string) bool {
	_, err := hex.DecodeString(digest)
	return err == nil && len(digest) == 64 && digest == strings.ToLower(digest)
}

// refuse answers the model with a bounded reason and a typed host-side cause;
// no bytes were read.
func (s *attachmentAccessSet) refuse(causeType, message string) (tools.ToolResult, error) {
	return tools.ToolResult{Content: message, IsError: true, Failure: &tools.Failure{
		Kind:  tools.FailureRefused,
		Cause: seam.Cause{Source: attachmentReadSource, Type: causeType, Detail: boundedName(message)}}}, nil
}

// logRead is the decision point: Debug for a served read (a large document is
// many calls), Warn for a refusal or a failure.
func (s *attachmentAccessSet) logRead(decision string, level slog.Level, args ...any) {
	if s == nil || s.log == nil {
		return
	}
	keys := append([]any{"decision_point", "attachment_read", "decision", decision}, args...)
	s.log.Log(context.Background(), level, "message: attachment read", keys...)
}

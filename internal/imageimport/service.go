package imageimport

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

const (
	stateReceiving  = "receiving"
	stateProcessing = "processing"
	stateReady      = "ready"
	stateFailed     = "failed"
	stateAborted    = "aborted"

	maxLiveSessions     = 4
	maxTerminalSessions = 32
)

// sessionTTL is how long an upload may take, and how long a finished upload's
// record is kept for the page to read.
var sessionTTL = 2 * time.Minute

// Service owns the short-lived transport sessions and publishes only verified
// original bytes to the immutable object store.
type Service struct {
	ctx    context.Context
	cancel context.CancelFunc
	store  *objects.Store
	log    *slog.Logger
	worker chan struct{}

	mu       sync.Mutex
	closed   bool
	live     int
	sessions map[string]*session
	requests map[string]string
	wg       sync.WaitGroup
	sink     atomic.Pointer[sinkBox]
	// wake is raised when a session is added, finishes or is removed, so the
	// expiry timer is armed for the earliest session again (lifecycle.go).
	wake *statewatch.Signal
}

type sinkBox struct{ sink seam.StateChangeSink }

// SetStateChangeSink gives the service the sink a finished import is reported through.
func (s *Service) SetStateChangeSink(sink seam.StateChangeSink) { s.sink.Store(&sinkBox{sink: sink}) }

// finished reports that an upload left processing, so the page that waits for it reads it once.
func (s *Service) finished(uploadID string) {
	if box := s.sink.Load(); box != nil && box.sink != nil {
		box.sink.Changed(seam.StateTopicImageImport, uploadID, 0)
	}
}

type session struct {
	mu           sync.Mutex
	id           string
	counted      bool
	owner        string
	draftID      string
	requestID    string
	requestKey   string
	filename     string
	size         int64
	data         []byte
	offset       int64
	state        string
	expiresAt    time.Time
	terminalAt   time.Time
	deadline     time.Time
	ctx          context.Context
	cancel       context.CancelFunc
	kind         seam.ContentBlockType
	objectURI    string
	objectMedia  string
	objectSize   int64
	width        int
	height       int
	errorCode    string
	errorMessage string
}

func New(ctx context.Context, store *objects.Store, log *slog.Logger) *Service {
	if ctx == nil {
		ctx = context.Background()
	}
	if log == nil {
		log = slog.Default()
	}
	child, cancel := context.WithCancel(ctx)
	s := &Service{
		ctx: child, cancel: cancel, store: store, log: log,
		worker: make(chan struct{}, 1), sessions: make(map[string]*session),
		requests: make(map[string]string), wake: statewatch.NewSignal(),
	}
	go s.maintenance()
	return s
}

// Close cancels sessions, drops the service's addressable records, and waits
// for a decoder/publication worker that may not be interruptible mid-decode.
func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.cancel()
	all := make([]*session, 0, len(s.sessions))
	for _, ss := range s.sessions {
		all = append(all, ss)
	}
	s.sessions = make(map[string]*session)
	s.requests = make(map[string]string)
	s.live = 0
	s.mu.Unlock()
	for _, ss := range all {
		changed := false
		ss.mu.Lock()
		if ss.state == stateReceiving || ss.state == stateProcessing {
			ss.state = stateAborted
			changed = true
			ss.errorCode, ss.errorMessage = normalizeCode("closed"), "image import service closed"
			ss.data = nil
			ss.terminalAt = time.Now()
			ss.expiresAt = ss.terminalAt.Add(sessionTTL)
		}
		ss.cancel()
		ss.mu.Unlock()
		if changed {
			s.finished(ss.id)
		}
	}
	s.wg.Wait()
}

func (s *Service) Handle(ctx context.Context, owner string, req Request) (Reply, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Reply{}, protocolError("cancelled", "image import request cancelled")
	}
	if strings.TrimSpace(owner) == "" || strings.TrimSpace(req.DraftID) == "" {
		return Reply{}, protocolError("invalid_scope", "image import scope is required")
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return Reply{}, protocolError("closed", "image import service is closed")
	}
	switch req.Action {
	case "begin":
		return s.begin(owner, req)
	case "chunk":
		return s.chunk(owner, req)
	case "commit":
		return s.commit(owner, req)
	case "status":
		return s.status(owner, req)
	case "abort":
		return s.abort(owner, req)
	default:
		return Reply{}, protocolError("invalid_action", "unknown image import action")
	}
}

func protocolError(code, message string) error {
	return &Error{Code: normalizeCode(code), Message: message}
}

func normalizeCode(code string) string {
	if strings.HasPrefix(code, "ERR-IMAGE-IMPORT-") {
		return code
	}
	return "ERR-IMAGE-IMPORT-" + strings.ToUpper(strings.ReplaceAll(code, "_", "-"))
}

func requestKey(owner, draft, requestID string) string {
	return owner + "\x00" + draft + "\x00" + requestID
}

func newUploadID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", protocolError("id_unavailable", "image import upload identity unavailable")
	}
	return "img_" + hex.EncodeToString(raw[:]), nil
}

func (s *Service) find(uploadID, owner, draft string) (*session, error) {
	if strings.TrimSpace(uploadID) == "" {
		return nil, protocolError("invalid_upload", "upload id is required")
	}
	s.mu.Lock()
	ss := s.sessions[uploadID]
	s.mu.Unlock()
	if ss == nil {
		return nil, protocolError("not_found", "image import upload is unavailable")
	}
	ss.mu.Lock()
	owned := ss.owner == owner && ss.draftID == draft
	ss.mu.Unlock()
	if !owned {
		return nil, protocolError("not_owner", "image import upload is unavailable")
	}
	s.expireIfDue(ss)
	return ss, nil
}

func (s *Service) expireIfDue(ss *session) {
	now := time.Now()
	ss.mu.Lock()
	if (ss.state != stateReceiving && ss.state != stateProcessing) || (ss.ctx.Err() == nil && now.Before(ss.deadline)) {
		ss.mu.Unlock()
		return
	}
	ss.state = stateAborted
	ss.errorCode, ss.errorMessage = normalizeCode("expired"), "image import upload expired"
	if now.Before(ss.deadline) {
		ss.errorCode, ss.errorMessage = normalizeCode("cancelled"), "image import was cancelled"
	}
	ss.data = nil
	ss.terminalAt, ss.expiresAt = now, now.Add(sessionTTL)
	ss.cancel()
	ss.mu.Unlock()
	s.markNotLive(ss)
	s.trimTerminals()
	s.finished(ss.id)
}

func (s *Service) reply(ss *session) Reply {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.replyLocked()
}

func (ss *session) replyLocked() Reply {
	r := Reply{UploadID: ss.uploadID(), State: State(ss.state), Offset: ss.offset,
		Width: ss.width, Height: ss.height, ErrorCode: ss.errorCode, Error: ss.errorMessage}
	if ss.objectURI != "" {
		block := contentBlock(ss.kind, ss.objectURI, ss.objectMedia, ss.objectSize, ss.filename)
		r.Attachment = &AttachmentBlock{Type: AttachmentKind(block.Type), URI: block.URI,
			MediaType: block.MediaType, Size: block.Size, Filename: block.Filename}
	}
	return r
}

// uploadID is filled by the service map key at creation and retained in the
// session solely so replies remain stable after map eviction.
func (ss *session) uploadID() string { return ss.id }

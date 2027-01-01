package imageimport

import (
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	_ "golang.org/x/image/webp"
)

func (s *Service) process(ss *session) {
	defer s.wg.Done()
	select {
	case s.worker <- struct{}{}:
	case <-ss.ctx.Done():
		s.expireIfDue(ss)
		return
	}
	defer func() { <-s.worker }()

	ss.mu.Lock()
	data := append([]byte(nil), ss.data...)
	aborted := ss.state == stateAborted
	ss.mu.Unlock()
	if aborted {
		return
	}
	if ss.ctx.Err() != nil || !time.Now().Before(ss.deadline) {
		s.expireIfDue(ss)
		return
	}

	info, err := classify(ss.filename, data)
	if err != nil {
		var failure imageFailure
		if errors.As(err, &failure) {
			s.fail(ss, failure.code, failure.message)
		} else {
			s.fail(ss, "invalid_image", "image bytes could not be decoded")
		}
		return
	}
	ss.mu.Lock()
	aborted = ss.state == stateAborted
	ss.mu.Unlock()
	if aborted {
		return
	}
	if ss.ctx.Err() != nil || !time.Now().Before(ss.deadline) {
		s.expireIfDue(ss)
		return
	}
	if s.store == nil {
		s.fail(ss, "object_store", "image object store is unavailable")
		return
	}
	// A document attachment may be up to MaxFileBytes, which the global 32 MiB
	// object bound would refuse; a scoped store copy carries it. scope names
	// the bound that published this upload, in the receipt and on a refusal.
	store, scope := s.store, "global"
	if info.kind == seam.ContentBlockDocument {
		store, scope = documentStore(s.store), "document"
	}
	if p := info.prepared; p != nil {
		if p.Converted {
			s.log.Info("attachment image converted", "module", "imageimport", "upload_id", ss.id, "filename", logName(ss.filename),
				"cause", p.ConversionCause, "source_format", p.SourceFormat, "source_bytes", len(data), "source_width", p.SourceW,
				"source_height", p.SourceH, "orientation", p.Orientation, "media_type", p.MediaType, "bytes", len(p.Data),
				"width", p.Width, "height", p.Height)
		}
		data = p.Data
	}
	ref, err := store.Put(ss.ctx, data, info.mediaType)
	if err != nil {
		ss.mu.Lock()
		aborted = ss.state == stateAborted
		ss.mu.Unlock()
		if !aborted {
			s.log.Warn("attachment publication failed", "module", "imageimport", "upload_id", ss.id,
				"filename", logName(ss.filename), "kind", string(info.kind), "media_type", info.mediaType,
				"bytes", len(data), "store_scope", scope, "cause", err)
			s.fail(ss, "object_store", "image object publication failed")
		}
		return
	}
	ss.mu.Lock()
	if ss.state == stateAborted || ss.ctx.Err() != nil || !time.Now().Before(ss.deadline) {
		ss.mu.Unlock()
		s.expireIfDue(ss)
		return
	}
	ss.state = stateReady
	ss.data = nil
	ss.kind, ss.objectURI, ss.objectMedia, ss.objectSize = info.kind, store.URI(ref), ref.MediaType, ref.Size
	ss.width, ss.height = info.width, info.height
	ss.terminalAt, ss.expiresAt = time.Now(), time.Now().Add(sessionTTL)
	ss.cancel()
	ss.mu.Unlock()
	s.markNotLive(ss)
	s.trimTerminals()
	s.finished(ss.id)
	s.log.Info("attachment import", "module", "imageimport", "outcome", "ready", "upload_id", ss.id,
		"filename", logName(ss.filename), "kind", string(info.kind), "media_type", info.mediaType,
		"bytes", ref.Size, "digest", ref.Digest, "store_scope", scope, "width", info.width, "height", info.height)
}

func (s *Service) fail(ss *session, code, message string) {
	ss.mu.Lock()
	if ss.state == stateAborted || ss.state == stateReady || ss.state == stateFailed {
		ss.mu.Unlock()
		return
	}
	ss.state, ss.errorCode, ss.errorMessage = stateFailed, normalizeCode(code), message
	ss.data = nil
	ss.terminalAt, ss.expiresAt = time.Now(), time.Now().Add(sessionTTL)
	ss.cancel()
	ss.mu.Unlock()
	s.markNotLive(ss)
	s.trimTerminals()
	s.finished(ss.id)
	s.log.Info("attachment import", "module", "imageimport", "outcome", "refused", "upload_id", ss.id,
		"filename", logName(ss.filename), "bytes", ss.size, "error_code", normalizeCode(code), "reason", message)
}

// logName bounds a filename for the receipt; the contents are never logged.
func logName(name string) string {
	if r := []rune(name); len(r) > 80 {
		return string(r[:80]) + "..."
	}
	return name
}

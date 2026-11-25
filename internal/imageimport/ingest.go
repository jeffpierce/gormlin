package imageimport

import (
	"bytes"
	"context"
	"encoding/base64"
	"strings"
	"time"
)

func (s *Service) begin(owner string, req Request) (Reply, error) {
	if strings.TrimSpace(req.RequestID) == "" || req.Size <= 0 || req.Size > MaxFileBytes {
		return Reply{}, protocolError("invalid_metadata", "attachment size must be 1 byte to 128 MiB and a request id is required")
	}
	s.expire()
	filename := safeBasename(req.Filename)
	key := requestKey(owner, req.DraftID, req.RequestID)
	s.mu.Lock()
	if s.closed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return Reply{}, protocolError("closed", "image import service is closed")
	}
	if priorID := s.requests[key]; priorID != "" {
		prior := s.sessions[priorID]
		s.mu.Unlock()
		if prior == nil {
			return Reply{}, protocolError("not_found", "image import request is unavailable")
		}
		s.expireIfDue(prior)
		prior.mu.Lock()
		defer prior.mu.Unlock()
		if prior.size != req.Size || prior.filename != filename {
			return Reply{}, protocolError("metadata_mismatch", "image import retry metadata differs")
		}
		return prior.replyLocked(), nil
	}
	if s.live >= maxLiveSessions {
		s.mu.Unlock()
		return Reply{}, protocolError("capacity", "image import capacity is full")
	}
	uploadID, err := newUploadID()
	if err != nil {
		s.mu.Unlock()
		return Reply{}, err
	}
	deadline := time.Now().Add(sessionTTL)
	child, cancel := context.WithDeadline(s.ctx, deadline)
	ss := &session{id: uploadID, owner: owner, draftID: req.DraftID,
		requestID: req.RequestID, requestKey: key, filename: filename,
		size: req.Size, state: stateReceiving, counted: true,
		data: make([]byte, req.Size), deadline: deadline,
		expiresAt: deadline, ctx: child, cancel: cancel}
	s.sessions[uploadID] = ss
	s.requests[key] = uploadID
	s.live++
	s.mu.Unlock()
	s.wake.Raise()
	s.log.Info("image import begun", "module", "imageimport", "upload_id", uploadID, "size", req.Size)
	return s.reply(ss), nil
}

func (s *Service) chunk(owner string, req Request) (Reply, error) {
	ss, err := s.find(req.UploadID, owner, req.DraftID)
	if err != nil {
		return Reply{}, err
	}
	if len(req.Data) > encodedChunkLimit() {
		return s.reject(ss, "chunk_too_large", "image import chunk exceeds the limit"), nil
	}
	data, err := base64.StdEncoding.DecodeString(req.Data)
	if err != nil || len(data) == 0 || len(data) > MaxChunkBytes {
		return s.reject(ss, "invalid_chunk", "image import chunk is invalid"), nil
	}
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.state != stateReceiving {
		return ss.replyLocked(), nil
	}
	if req.Offset < 0 || req.Offset > ss.size || int64(len(data)) > ss.size-req.Offset {
		return ss.rejectLocked("chunk_range", "image import chunk is outside the declared size"), nil
	}
	if req.Offset > ss.offset {
		return ss.rejectLocked("chunk_gap", "image import chunk has a gap"), nil
	}
	end := req.Offset + int64(len(data))
	if req.Offset < ss.offset {
		if end > ss.offset || !bytes.Equal(ss.data[req.Offset:end], data) {
			return ss.rejectLocked("chunk_overlap", "image import chunk overlaps with different bytes"), nil
		}
		return ss.replyLocked(), nil
	}
	copy(ss.data[req.Offset:end], data)
	ss.offset = end
	return ss.replyLocked(), nil
}

func (s *Service) commit(owner string, req Request) (Reply, error) {
	if strings.TrimSpace(req.UploadID) == "" {
		return Reply{}, protocolError("invalid_upload", "upload id is required")
	}
	s.mu.Lock()
	if s.closed || s.ctx.Err() != nil {
		s.mu.Unlock()
		return Reply{}, protocolError("closed", "image import service is closed")
	}
	ss := s.sessions[req.UploadID]
	if ss == nil {
		s.mu.Unlock()
		return Reply{}, protocolError("not_found", "image import upload is unavailable")
	}
	ss.mu.Lock()
	if ss.owner != owner || ss.draftID != req.DraftID {
		ss.mu.Unlock()
		s.mu.Unlock()
		return Reply{}, protocolError("not_owner", "image import upload is unavailable")
	}
	now := time.Now()
	if (ss.state == stateReceiving || ss.state == stateProcessing) && !now.Before(ss.deadline) {
		ss.state = stateAborted
		ss.errorCode, ss.errorMessage = normalizeCode("expired"), "image import upload expired"
		ss.data = nil
		ss.terminalAt, ss.expiresAt = now, now.Add(sessionTTL)
		ss.cancel()
		r := ss.replyLocked()
		ss.mu.Unlock()
		s.mu.Unlock()
		s.markNotLive(ss)
		s.trimTerminals()
		return r, nil
	}
	if ss.state != stateReceiving {
		r := ss.replyLocked()
		ss.mu.Unlock()
		s.mu.Unlock()
		return r, nil
	}
	if ss.offset != ss.size {
		r := ss.rejectLocked("incomplete", "image import is missing bytes")
		ss.mu.Unlock()
		s.mu.Unlock()
		return r, nil
	}
	ss.state = stateProcessing
	s.wg.Add(1)
	r := ss.replyLocked()
	ss.mu.Unlock()
	s.mu.Unlock()
	go s.process(ss)
	s.log.Info("image import processing", "module", "imageimport", "upload_id", ss.id, "size", ss.size)
	return r, nil
}

func (s *Service) status(owner string, req Request) (Reply, error) {
	ss, err := s.find(req.UploadID, owner, req.DraftID)
	if err != nil {
		return Reply{}, err
	}
	return s.reply(ss), nil
}

func (s *Service) abort(owner string, req Request) (Reply, error) {
	ss, err := s.find(req.UploadID, owner, req.DraftID)
	if err != nil {
		return Reply{}, err
	}
	release := false
	ss.mu.Lock()
	if ss.state == stateReceiving || ss.state == stateProcessing {
		ss.state = stateAborted
		ss.errorCode, ss.errorMessage = normalizeCode("aborted"), "image import was aborted"
		ss.data = nil
		ss.terminalAt, ss.expiresAt = time.Now(), time.Now().Add(sessionTTL)
		ss.cancel()
		release = true
	}
	r := ss.replyLocked()
	ss.mu.Unlock()
	if release {
		s.markNotLive(ss)
		s.trimTerminals()
		s.finished(ss.id)
	}
	return r, nil
}

func (s *Service) reject(ss *session, code, message string) Reply {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	return ss.rejectLocked(code, message)
}

func (ss *session) rejectLocked(code, message string) Reply {
	r := ss.replyLocked()
	r.ErrorCode, r.Error = normalizeCode(code), message
	return r
}

func encodedChunkLimit() int { return ((MaxChunkBytes + 2) / 3) * 4 }

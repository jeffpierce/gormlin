//go:build windows || darwin || linux

package cef

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objectserve"
)

// externalOpen is the answer to one gormlin-objects request. A response with a
// stream handle is read lazily and may be a 206 range; one without carries its
// whole (small) body inline, which is how refusals travel.
type externalOpen struct {
	status       int
	mime         string
	disposition  string
	contentRange string
	length       int64
	handle       uint64
	body         []byte
	partial      bool
	size         int64
}

func refusal(status int, contentRange string) externalOpen {
	return externalOpen{status: status, mime: "text/plain", contentRange: contentRange,
		body: []byte("resource unavailable"), length: int64(len("resource unavailable"))}
}

// externalObjectOpen validates one https://gormlin-objects/sha256/aa/bb/<digest>
// URL exactly as the old whole-body route did (host, path shape, query limited
// to ?download=1&filename=), opens the object and applies the Range header.
func externalObjectOpen(rawURL, rangeHeader string) externalOpen {
	roots := shellExternalRoots.Load()
	if roots == nil || !utf8.ValidString(rawURL) {
		return refusal(404, "")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host != "gormlin-objects" || u.User != nil ||
		u.Fragment != "" || u.Opaque != "" {
		return refusal(404, "")
	}
	digest, ok := objectserve.DigestFromParts(strings.Split(strings.TrimPrefix(u.Path, "/"), "/"))
	if !ok {
		return refusal(404, "")
	}
	download, filename, validQuery := externalObjectDownload(u)
	if !validQuery {
		return refusal(404, "")
	}
	obj, err := objectserve.Open(roots.objects, digest)
	switch {
	case errors.Is(err, objectserve.ErrTooLarge):
		return refusal(413, "")
	case err != nil:
		return refusal(404, "")
	}
	prefix := obj.Prefix(64 << 10)
	mime := objectserve.SniffMIME(prefix, obj.Size > int64(len(prefix)))
	disposition := ""
	if download {
		if disposition = externalDownloadDisposition(filename, mime); disposition == "" {
			obj.Close()
			return refusal(404, "")
		}
	}
	rng, satisfiable := objectserve.ParseRange(rangeHeader, obj.Size)
	if !satisfiable {
		obj.Close()
		return refusal(416, fmt.Sprintf("bytes */%d", obj.Size))
	}
	out := externalOpen{status: 200, mime: mime, disposition: disposition, length: rng.Length, partial: rng.Partial, size: obj.Size}
	if rng.Partial {
		out.status, out.contentRange = 206, rng.ContentRange(obj.Size)
	}
	if rng.Length == 0 {
		obj.Close()
		out.body = []byte{}
		return out
	}
	handle, ok := streams.add(&extStream{obj: obj, pos: rng.Start, end: rng.Start + rng.Length, opened: time.Now()})
	if !ok {
		obj.Close()
		return refusal(503, "")
	}
	out.handle = handle
	return out
}

type extStream struct {
	mu       sync.Mutex
	obj      *objectserve.Object
	pos, end int64
	opened   time.Time
	touched  time.Time
	closed   bool
	sent     int64
	err      error
}

const (
	maxOpenStreams  = 128
	streamIdleLimit = 10 * time.Minute
)

// streamTable owns every open object stream so a request CEF abandons without
// calling Cancel cannot leak its file forever: the table sweeps idle streams
// whenever it is full.
type streamTable struct {
	mu   sync.Mutex
	next uint64
	m    map[uint64]*extStream
}

var streams = &streamTable{m: map[uint64]*extStream{}}

func (t *streamTable) add(s *extStream) (uint64, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.m) >= maxOpenStreams {
		now := time.Now()
		for h, old := range t.m {
			old.mu.Lock()
			idle := now.Sub(old.touched) > streamIdleLimit && now.Sub(old.opened) > streamIdleLimit
			old.mu.Unlock()
			if idle {
				delete(t.m, h)
				old.finish("swept_idle")
			}
		}
		if len(t.m) >= maxOpenStreams {
			return 0, false
		}
	}
	t.next++
	s.touched = time.Now()
	t.m[t.next] = s
	return t.next, true
}

func (t *streamTable) get(h uint64) *extStream {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.m[h]
}

// close ends one stream; it is safe to call more than once for a handle.
func (t *streamTable) close(h uint64, reason string) {
	t.mu.Lock()
	s := t.m[h]
	delete(t.m, h)
	t.mu.Unlock()
	if s != nil {
		s.finish(reason)
	}
}

func (t *streamTable) open() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.m)
}

// read fills p from the stream's window. It returns 0, io.EOF at the end of the
// window; any other error ends the response early and is logged at close.
func (s *extStream) read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.EOF
	}
	remaining := s.end - s.pos
	if remaining <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := s.obj.File.ReadAt(p, s.pos)
	s.pos += int64(n)
	s.sent += int64(n)
	s.touched = time.Now()
	if n > 0 {
		return n, nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		// The file shrank under the window: the response cannot be completed.
		s.err = io.ErrUnexpectedEOF
		return 0, io.ErrUnexpectedEOF
	}
	s.err = err
	return 0, err
}

func (s *extStream) finish(reason string) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	sent, remaining, cause := s.sent, s.end-s.pos, s.err
	digest := s.obj.Digest
	s.obj.Close()
	s.mu.Unlock()
	h := getActiveHost()
	if h == nil {
		return
	}
	if cause != nil {
		h.log.Warn("cef.shell.external_stream failed", "module", moduleBrowser, "digest", digest,
			"reason", reason, "sent_bytes", sent, "unsent_bytes", remaining, "cause", cause)
		return
	}
	h.log.Debug("cef.shell.external_stream closed", "module", moduleBrowser, "digest", digest,
		"reason", reason, "sent_bytes", sent, "unsent_bytes", remaining)
}

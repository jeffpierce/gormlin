package appserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
)

const (
	maxSharedWrites   = 128
	sharedWriteWindow = 30 * time.Second
)

type sharedWrite struct {
	frame  []byte
	result chan error
}

func (c *Conn) write(v any) error {
	return c.writeContext(context.Background(), v)
}

func (c *Conn) writeContext(ctx context.Context, v any) error {
	if ctx == nil {
		return errors.New("appserver: write context is nil")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("appserver: encoding frame: %w", err)
	}
	b = append(b, '\n')
	if c.opts.SharedParticipants {
		if c.sharedWrites == nil {
			return errors.New("appserver: shared writer unavailable")
		}
		item := sharedWrite{frame: b, result: make(chan error, 1)}
		select {
		case c.sharedWrites <- item:
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			return errors.New("appserver: connection closed")
		default:
			return errors.New("appserver: shared writer capacity unavailable")
		}
		select {
		case err := <-item.result:
			return err
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			if err := c.getReadErr(); err != nil {
				return fmt.Errorf("appserver: connection closed during write: %w", err)
			}
			return errors.New("appserver: connection closed during write")
		}
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.w == nil {
		return errors.New("appserver: connection closed")
	}
	if _, err := c.w.Write(b); err != nil {
		return fmt.Errorf("appserver: writing frame: %w", err)
	}
	return nil
}

func (c *Conn) sharedWriteLoop() {
	for {
		select {
		case <-c.done:
			return
		case item := <-c.sharedWrites:
			err := c.writeSharedFrame(item.frame)
			item.result <- err
			if err != nil {
				c.setReadErr(errors.New("appserver: shared transport write failed"))
				go c.Close()
				return
			}
		}
	}
}

func (c *Conn) writeSharedFrame(frame []byte) error {
	c.wmu.Lock()
	w := c.w
	c.wmu.Unlock()
	if w == nil {
		return errors.New("appserver: connection closed")
	}
	if d, ok := w.(interface{ SetWriteDeadline(time.Time) error }); ok {
		if err := d.SetWriteDeadline(time.Now().Add(sharedWriteWindow)); err == nil {
			defer func() { _ = d.SetWriteDeadline(time.Time{}) }()
			_, err := w.Write(frame)
			if err != nil {
				return fmt.Errorf("appserver: writing frame: %w", err)
			}
			return nil
		}
	}
	writeDone := make(chan error, 1)
	go func() {
		_, err := w.Write(frame)
		writeDone <- err
	}()
	timer := time.NewTimer(sharedWriteWindow)
	defer timer.Stop()
	select {
	case err := <-writeDone:
		if err != nil {
			return fmt.Errorf("appserver: writing frame: %w", err)
		}
		return nil
	case <-timer.C:
		_ = w.Close()
		return errors.New("appserver: shared transport write deadline exceeded")
	}
}

// readLoop is the sole reader. It classifies each JSONL envelope by shape and
// never lets a malformed frame terminate the stream unless framing changed.
func (c *Conn) readLoop(r io.Reader) {
	defer c.finish()
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxLineBytes)
	first := true
	for sc.Scan() {
		line := sc.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		if first {
			first = false
			if strings.HasPrefix(strings.ToLower(string(line)), "content-length:") {
				c.setReadErr(errors.New("appserver: server is using Content-Length framing, not JSON Lines"))
				slog.Error("codex app-server: unexpected framing", "module", "provider.codex", "cause_type", "content_length_framing", "frame_bytes", len(line), "effect", "connection unusable; codex binary incompatible")
				return
			}
		}
		var env envelope
		if err := json.Unmarshal(line, &env); err != nil {
			if c.opts.SharedParticipants {
				c.setReadErr(errors.New("appserver: malformed shared JSON frame"))
				return
			}
			slog.Warn("codex app-server: undecodable frame", "module", "provider.codex", "cause_type", "invalid_json", "frame_bytes", len(line), "effect", "frame skipped")
			continue
		}
		switch {
		case env.isReply():
			c.deliver(env)
		case env.isRequest():
			c.answer(env)
		case env.isNotification():
			if h := c.opts.OnNotification; h != nil {
				h(env.Method, env.Params)
			}
		default:
			if c.opts.SharedParticipants {
				c.setReadErr(errors.New("appserver: malformed shared envelope"))
				return
			}
			slog.Warn("codex app-server: frame matched no envelope shape", "module", "provider.codex", "cause_type", "invalid_envelope", "frame_bytes", len(line), "effect", "frame skipped")
		}
	}
	if err := sc.Err(); err != nil {
		c.setReadErr(err)
		cause := "read_failed"
		if errors.Is(err, bufio.ErrTooLong) {
			cause = "frame_too_large"
		}
		slog.Warn("codex app-server: reader stopped", "module", "provider.codex", "cause_type", cause, "error", err.Error(),
			"frame_limit_bytes", maxLineBytes, "effect", "the connection is closed; every request waiting on it fails")
	}
}

func (c *Conn) transportFailed() bool { return c.getReadErr() != nil }

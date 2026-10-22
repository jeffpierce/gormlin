package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type homeWaitCapture struct {
	store *homeWaitStore
	attrs []slog.Attr
	group string
}

type homeWaitStore struct {
	mu      sync.Mutex
	records []homeWaitReceipt
}

type homeWaitReceipt struct {
	Operation seam.OpaqueID
	Home      seam.OpaqueID
	At        time.Time
	Depth     int
}

const maxHomeWaitReceipts = 256

func newHomeWaitCapture() *homeWaitCapture { return &homeWaitCapture{store: &homeWaitStore{}} }

type homeWaitTee struct {
	text    slog.Handler
	capture *homeWaitCapture
}

func newHomeWaitTee(text slog.Handler, capture *homeWaitCapture) slog.Handler {
	return &homeWaitTee{text: text, capture: capture}
}
func (t *homeWaitTee) Enabled(ctx context.Context, level slog.Level) bool {
	return t.text.Enabled(ctx, level)
}
func (t *homeWaitTee) Handle(ctx context.Context, r slog.Record) error {
	if err := t.text.Handle(ctx, r); err != nil {
		return err
	}
	return t.capture.Handle(ctx, r)
}
func (t *homeWaitTee) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &homeWaitTee{text: t.text.WithAttrs(attrs), capture: t.capture.WithAttrs(attrs).(*homeWaitCapture)}
}
func (t *homeWaitTee) WithGroup(name string) slog.Handler {
	return &homeWaitTee{text: t.text.WithGroup(name), capture: t.capture.WithGroup(name).(*homeWaitCapture)}
}

func (c *homeWaitCapture) Enabled(context.Context, slog.Level) bool { return true }
func (c *homeWaitCapture) WithAttrs(attrs []slog.Attr) slog.Handler {
	n := &homeWaitCapture{store: c.store, attrs: append([]slog.Attr(nil), c.attrs...), group: c.group}
	if c.group == "" {
		n.attrs = append(n.attrs, attrs...)
	}
	return n
}
func (c *homeWaitCapture) WithGroup(name string) slog.Handler {
	if name == "" {
		return c
	}
	n := &homeWaitCapture{store: c.store, attrs: append([]slog.Attr(nil), c.attrs...), group: c.group + "/" + name}
	return n
}
func (c *homeWaitCapture) Handle(_ context.Context, r slog.Record) error {
	values := map[string]string{}
	for _, attr := range c.attrs {
		values[attr.Key] = attr.Value.String()
	}
	if c.group == "" {
		r.Attrs(func(attr slog.Attr) bool {
			if attr.Value.Kind() != slog.KindGroup {
				values[attr.Key] = attr.Value.String()
			}
			return true
		})
	}
	if values["module"] != "provider.codex.managedhome" || values["event"] != "home_wait" || values["result"] != "queued" {
		return nil
	}
	if values["operation_id"] == "" || values["home_id"] == "" {
		return nil
	}
	depth := 0
	_, _ = fmt.Sscan(values["wait_depth"], &depth)
	c.store.mu.Lock()
	defer c.store.mu.Unlock()
	if len(c.store.records) == maxHomeWaitReceipts {
		copy(c.store.records, c.store.records[1:])
		c.store.records = c.store.records[:maxHomeWaitReceipts-1]
	}
	c.store.records = append(c.store.records, homeWaitReceipt{Operation: seam.OpaqueID(values["operation_id"]), Home: seam.OpaqueID(values["home_id"]), At: r.Time, Depth: depth})
	return nil
}

func (c *homeWaitCapture) Wait(ctx context.Context, operation, home seam.OpaqueID) (homeWaitReceipt, error) {
	if c == nil {
		return homeWaitReceipt{}, errors.New("home wait capture unavailable")
	}
	deadline := time.NewTimer(90 * time.Second)
	tick := time.NewTicker(50 * time.Millisecond)
	defer deadline.Stop()
	defer tick.Stop()
	for {
		c.store.mu.Lock()
		for _, receipt := range c.store.records {
			if receipt.Operation == operation && receipt.Home == home {
				c.store.mu.Unlock()
				return receipt, nil
			}
		}
		c.store.mu.Unlock()
		select {
		case <-ctx.Done():
			return homeWaitReceipt{}, ctx.Err()
		case <-deadline.C:
			return homeWaitReceipt{}, errors.New("home wait queued receipt timeout")
		case <-tick.C:
		}
	}
}

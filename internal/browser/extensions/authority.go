// Package extensions implements seam.BrowserExtensionAuthority on Chrome's own
// extension system: Chrome's profile is the one record of what is installed,
// and Gormlin drives it through the hidden chrome://extensions page. Gormlin
// keeps only the managed copies of folders it installed, under
// <data root>/extensions/.
package extensions

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxSubscribers  = 16
	changeDebounce  = 200 * time.Millisecond
	changeListLimit = 20 * time.Second
)

// Control is the chrome://extensions page: the cef host implements it.
type Control interface {
	// ExtensionRun runs an async function expression in the page and returns
	// the JSON of its value, or Chrome's own message when it fails.
	ExtensionRun(ctx context.Context, body string) (string, error)
	// ExtensionUninstall requests Chrome's native confirmation for one extension.
	ExtensionUninstall(ctx context.Context, id string) (cancelled bool, err error)
	// ExtensionChooseFolder makes the next folder chooser the page opens
	// continue with folder; release disarms it.
	ExtensionChooseFolder(ctx context.Context, folder string) (release func(), err error)
	// OnExtensionChange registers fn, called when Chrome reports a change. fn
	// must not block.
	OnExtensionChange(fn func())
}

// Config is everything the authority needs from its composer.
type Config struct {
	Control  Control
	DataRoot string
	// OpenTab opens url in a new Gormlin browser tab.
	OpenTab func(ctx context.Context, url string) error
	Log     *slog.Logger
}

// Authority implements seam.BrowserExtensionAuthority.
type Authority struct {
	control  Control
	managed  string
	openTab  func(ctx context.Context, url string) error
	log      *slog.Logger
	installs sync.Mutex // one folder install at a time: the chooser is single-use

	subMu   sync.Mutex
	subs    map[int]func([]seam.BrowserExtension)
	subNext int
	changed chan struct{}
}

var _ seam.BrowserExtensionAuthority = (*Authority)(nil)

// New builds the authority and starts forwarding Chrome's change reports to
// subscribers until ctx ends.
func New(ctx context.Context, cfg Config) (*Authority, error) {
	if cfg.Control == nil || cfg.OpenTab == nil || cfg.Log == nil {
		return nil, errors.New("extensions: control, tab opener and logger are required")
	}
	if !filepath.IsAbs(cfg.DataRoot) {
		return nil, errors.New("extensions: the data root must be an absolute path")
	}
	a := &Authority{
		control: cfg.Control,
		managed: filepath.Join(filepath.Clean(cfg.DataRoot), "extensions"),
		openTab: cfg.OpenTab,
		log:     cfg.Log,
		subs:    make(map[int]func([]seam.BrowserExtension)),
		changed: make(chan struct{}, 1),
	}
	cfg.Control.OnExtensionChange(func() {
		select {
		case a.changed <- struct{}{}:
		default:
		}
	})
	go a.forwardChanges(ctx)
	return a, nil
}

// SubscribeExtensions calls notify with the full list after every change
// Chrome reports, until cancel is called.
func (a *Authority) SubscribeExtensions(notify func([]seam.BrowserExtension)) func() {
	a.subMu.Lock()
	defer a.subMu.Unlock()
	if len(a.subs) >= maxSubscribers {
		a.log.Warn("extensions subscription refused", "effect", "subscriber_gets_no_updates", "module", string(seam.ModuleBrowser),
			"cause", "too many subscribers", "limit", maxSubscribers)
		return func() {}
	}
	a.subNext++
	id := a.subNext
	a.subs[id] = notify
	return func() {
		a.subMu.Lock()
		delete(a.subs, id)
		a.subMu.Unlock()
	}
}

func (a *Authority) forwardChanges(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.changed:
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(changeDebounce):
		}
		listCtx, cancel := context.WithTimeout(ctx, changeListLimit)
		list, err := a.ListExtensions(listCtx)
		cancel()
		if err != nil {
			a.log.Warn("extensions change could not be listed", "effect", "subscribers_not_notified_of_this_change", "module", string(seam.ModuleBrowser),
				"error", err)
			continue
		}
		a.subMu.Lock()
		notify := make([]func([]seam.BrowserExtension), 0, len(a.subs))
		for _, fn := range a.subs {
			notify = append(notify, fn)
		}
		a.subMu.Unlock()
		a.log.Debug("extensions change forwarded", "module", string(seam.ModuleBrowser),
			"extensions", len(list), "subscribers", len(notify))
		for _, fn := range notify {
			fn(list)
		}
	}
}

//go:build linux

package nativeui

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const portalService = "org.freedesktop.portal.Desktop"
const portalDesktop dbus.ObjectPath = "/org/freedesktop/portal/desktop"

func portalPickNative(ctx context.Context, owner uintptr, ownerPID uint32, title, initial string, directory bool) (path string, cancelled bool, err error) {
	if err = contextCause(ctx); err != nil {
		return "", true, err
	}
	if owner == 0 || uint64(owner) > uint64(^uint32(0)) {
		return "", false, portalFailure("owner", ErrInvalidOwner)
	}
	// A bounded lifetime applies even to callers without their own deadline.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	started := time.Now()
	defer func() {
		slog.Info("native portal picker settled", "module", "shell", "owner", owner, "directory", directory, "cancelled", cancelled, "elapsed_ms", time.Since(started).Milliseconds(), "error", err)
	}()
	if err = validatePortalOwner(ctx, owner, ownerPID); err != nil {
		if ctx.Err() != nil {
			return "", true, contextCause(ctx)
		}
		return "", false, portalFailure("owner", err)
	}
	// A private connection isolates response subscriptions and closes pending portal
	// requests when the client disconnects. Never invoke a command-line fallback.
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return "", false, portalFailure("connect", err)
	}
	defer conn.Close()
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	match := []dbus.MatchOption{dbus.WithMatchSender(portalService), dbus.WithMatchInterface(portalRequestInterface), dbus.WithMatchMember("Response")}
	if err = conn.AddMatchSignalContext(ctx, match...); err != nil {
		return "", false, portalFailure("subscribe", err)
	}
	var random [16]byte
	if _, err = rand.Read(random[:]); err != nil {
		return "", false, portalFailure("token", err)
	}
	token := "gormlin_" + hex.EncodeToString(random[:])
	names := conn.Names()
	if len(names) == 0 {
		return "", false, portalFailure("connect", errors.New("portal bus supplied no client name"))
	}
	sender := strings.ReplaceAll(strings.TrimPrefix(names[0], ":"), ".", "_")
	expected := dbus.ObjectPath(string(portalDesktop) + "/request/" + sender + "/" + token)
	handle := expected
	settled := false
	defer func() {
		if settled {
			return
		}
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if closeErr := conn.Object(portalService, handle).CallWithContext(cleanup, portalRequestInterface+".Close", 0).Err; closeErr != nil {
			slog.Warn("native portal picker close failed", "module", "shell", "request", handle, "error", closeErr)
		}
	}()
	options := map[string]dbus.Variant{
		"handle_token": dbus.MakeVariant(token), "modal": dbus.MakeVariant(true),
		"multiple": dbus.MakeVariant(false), "directory": dbus.MakeVariant(directory),
	}
	if initial != "" {
		options["current_folder"] = dbus.MakeVariant(append([]byte(initial), 0))
	}
	var returned dbus.ObjectPath
	err = conn.Object(portalService, portalDesktop).CallWithContext(ctx, "org.freedesktop.portal.FileChooser.OpenFile", 0, fmt.Sprintf("x11:%x", owner), title, options).Store(&returned)
	if err != nil {
		if ctx.Err() != nil {
			return "", true, contextCause(ctx)
		}
		return "", false, portalFailure("open", err)
	}
	if !returned.IsValid() || !strings.HasPrefix(string(returned), string(portalDesktop)+"/request/") {
		return "", false, portalFailure("open", errors.New("invalid portal request handle"))
	}
	handle = returned // Older portals may return a different path; subscription already covers it.
	path, cancelled, err = waitPortalResponse(ctx, signals, handle)
	settled = ctx.Err() == nil && err == nil
	return
}

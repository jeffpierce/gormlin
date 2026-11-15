package nativeui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/godbus/dbus/v5"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const portalRequestInterface = "org.freedesktop.portal.Request"

// waitPortalResponse also accepts a response emitted before OpenFile returned.
// The private bus connection subscribes before opening; only this request path
// is consumed, and cancellation is checked again before publishing a selection.
func waitPortalResponse(ctx context.Context, signals <-chan *dbus.Signal, path dbus.ObjectPath) (string, bool, error) {
	for {
		select {
		case <-ctx.Done():
			return "", true, contextCause(ctx)
		case signal, ok := <-signals:
			if !ok {
				return "", false, portalFailure("response", errors.New("portal bus disconnected"))
			}
			if signal == nil || signal.Path != path || signal.Name != portalRequestInterface+".Response" {
				continue
			}
			if err := contextCause(ctx); err != nil {
				return "", true, err
			}
			return decodePortalResponse(signal.Body)
		}
	}
}

func decodePortalResponse(body []any) (string, bool, error) {
	if len(body) != 2 {
		return "", false, portalFailure("response", errors.New("invalid portal response shape"))
	}
	status, ok := body[0].(uint32)
	if !ok {
		return "", false, portalFailure("response", errors.New("invalid portal response status"))
	}
	if status == 1 {
		return "", true, nil
	}
	if status != 0 {
		return "", false, portalFailure("response", fmt.Errorf("portal ended interaction: status %d", status))
	}
	results, ok := body[1].(map[string]dbus.Variant)
	if !ok {
		return "", false, portalFailure("response", errors.New("invalid portal result dictionary"))
	}
	uris, ok := results["uris"].Value().([]string)
	if !ok || len(uris) != 1 {
		return "", false, portalFailure("select", ErrInvalidSelection)
	}
	u, err := url.Parse(uris[0])
	if err != nil || u.Scheme != "file" || (u.Host != "" && u.Host != "localhost") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || !strings.HasPrefix(u.Path, "/") || strings.ContainsRune(u.Path, 0) || !boundedPath(u.Path) {
		return "", false, portalFailure("select", ErrInvalidSelection)
	}
	return u.Path, false, nil
}

func portalFailure(op string, err error) error {
	return pickError(op, seam.RefusalDependencyUnavailable, err)
}

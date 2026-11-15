//go:build !windows && !linux && !(darwin && cgo)

package alerts

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const badgeSinkName = "none"

type unsupportedTaskbarBadgeSender struct{}

const unsupportedBadgeReason = "This computer cannot show a count on the taskbar or dock icon, so the count only appears inside Gormlin."

func NewTaskbarBadgeSender(uintptr, <-chan struct{}, func() error, *slog.Logger) TaskbarBadgeSender {
	return unsupportedTaskbarBadgeSender{}
}
func (unsupportedTaskbarBadgeSender) Available() bool { return false }
func (unsupportedTaskbarBadgeSender) Supported() bool { return false }
func (unsupportedTaskbarBadgeSender) Reason() string  { return unsupportedBadgeReason }
func (unsupportedTaskbarBadgeSender) Set(context.Context, seam.AlertBadgeObservation) error {
	return fmt.Errorf("alerts: %s", unsupportedBadgeReason)
}
func (unsupportedTaskbarBadgeSender) Close() {}

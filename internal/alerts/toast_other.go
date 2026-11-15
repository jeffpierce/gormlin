//go:build !windows && !linux && !(darwin && cgo)

package alerts

import (
	"context"
	"fmt"
	"log/slog"
)

type unsupportedToastSender struct{}

const unsupportedToastReason = "This host has no native OS notification sink; in-app and Discord delivery still work."

func NewNativeToastSender(*slog.Logger) ToastSender { return unsupportedToastSender{} }
func (unsupportedToastSender) Available() bool      { return false }
func (unsupportedToastSender) Supported() bool      { return false }
func (unsupportedToastSender) Reason() string       { return unsupportedToastReason }
func (unsupportedToastSender) Send(context.Context, ToastNotice) error {
	return fmt.Errorf("alerts: %s", unsupportedToastReason)
}

package capture

import "context"

// MainDispatch runs a short native-view observation on CEF's AppKit thread.
// It must return only after the callback settles or report whether its effect
// started. The macOS backend uses Host.DoContext; Windows does not need it.
type MainDispatch func(context.Context, func() error) error

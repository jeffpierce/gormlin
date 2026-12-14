//go:build windows

package shell

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Shell) PostToPage(module seam.ModuleName, kind string, payload any) error {
	return s.PostToPageContext(context.Background(), module, kind, payload)
}

// PostToPageContext is PostToPage for a caller that says whether it posts the
// message again if it fails (seam.ContextPageChannel).
func (s *Shell) PostToPageContext(ctx context.Context, module seam.ModuleName, kind string, payload any) error {
	message, err := marshalPageEnvelope(kind, payload)
	if err != nil {
		return err
	}
	return s.postToCEFPage(ctx, module, kind, message)
}

func (s *Shell) OnPageMessage(handler func(kind string, raw json.RawMessage)) {
	if handler == nil {
		s.pageHandler.Store(nil)
		return
	}
	s.pageHandler.Store(&handler)
}

func (s *Shell) deliverPageMessage(raw string) {
	envelope, err := parsePageEnvelope(raw)
	if err != nil {
		slog.Warn("shell.page.message_invalid", seam.LogKeyModule,
			string(seam.ModuleShell), "error", err, "effect", "page_message_rejected")
		return
	}
	if handler := s.pageHandler.Load(); handler != nil {
		(*handler)(envelope.Kind, envelope.Payload)
	}
}

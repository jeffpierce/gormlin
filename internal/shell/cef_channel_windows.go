//go:build windows

package shell

import (
	"encoding/json"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Shell) PostToPage(kind string, payload any) error {
	return s.PostToPageIn("", kind, payload)
}

// PostToPageIn posts under the named debug module for the reply's dispatch lines.
func (s *Shell) PostToPageIn(module seam.ModuleName, kind string, payload any) error {
	message, err := marshalPageEnvelope(kind, payload)
	if err != nil {
		return err
	}
	return s.postToCEFPage(string(module), kind, message)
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
		slog.Error("shell.page.message_invalid", seam.LogKeyModule,
			string(seam.ModuleShell), "error", err)
		return
	}
	if handler := s.pageHandler.Load(); handler != nil {
		(*handler)(envelope.Kind, envelope.Payload)
	}
}

package conversation

import (
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The operator's principal is one fact in settings.json (section
// "principal"), written the first time Gormlin runs on a data root, so the
// person who sent a message is the same person after a restart. Every
// endpoint and every reader of this process shares it.
const principalSection = "principal"

type principalSetting struct {
	ID seam.OpaqueID `json:"id"`
}

// processPrincipal returns the principal, reading or writing it once per
// process. The settings file is read outside live.mu.
func processPrincipal() (seam.OpaqueID, error) {
	live.mu.Lock()
	known := live.principal
	live.mu.Unlock()
	if known != "" {
		return known, nil
	}
	h := hub.boundLedger()
	if h == nil || h.Settings == nil {
		return "", errors.New("conversation: the principal is read from the data root's settings.json, which is not open")
	}
	var saved principalSetting
	found, err := h.Settings.Read(principalSection, &saved)
	if err != nil {
		return "", err
	}
	if !found || saved.ID == "" {
		saved.ID = seam.NewOpaqueID()
		if err := h.Settings.Write(principalSection, saved); err != nil {
			return "", err
		}
		slog.Default().Info("conversation: principal created", "module", string(seam.ModuleConversation), "principal_id", saved.ID)
	}
	live.mu.Lock()
	defer live.mu.Unlock()
	if live.principal == "" {
		live.principal = saved.ID
	}
	return live.principal, nil
}

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// handoffSwap answers every bootstrap with its handoff replaced by memory id
// of the handoff database (-handoff-id), so a first turn can be replayed with
// a real earlier handoff of another size (w2fix review a2 D3 used
// prime_handoff:79, :80 and :22).
type handoffSwap struct {
	inner *palacestore.BootstrapService
	store *palacestore.Store
	id    int64
}

// PrepareBootstrap keeps the profile-pinned route palacecontext uses for a
// standing agent; without it the turn falls back to the personal role alone.
func (h handoffSwap) PrepareBootstrap(ctx context.Context, req seam.PalaceBootstrapRequest, personal string, unknownProfileFallback bool, excluded string) (seam.PalaceBootstrapScope, func(context.Context) (seam.PalaceBootstrapResponse, error), error) {
	scope, read, err := h.inner.PrepareBootstrap(ctx, req, personal, unknownProfileFallback, excluded)
	if err != nil || read == nil {
		return scope, read, err
	}
	return scope, func(ctx context.Context) (seam.PalaceBootstrapResponse, error) {
		resp, err := read(ctx)
		return h.swap(ctx, resp, err)
	}, nil
}

func (h handoffSwap) Bootstrap(ctx context.Context, req seam.PalaceBootstrapRequest) (seam.PalaceBootstrapResponse, error) {
	resp, err := h.inner.Bootstrap(ctx, req)
	return h.swap(ctx, resp, err)
}

func (h handoffSwap) swap(ctx context.Context, resp seam.PalaceBootstrapResponse, err error) (seam.PalaceBootstrapResponse, error) {
	if err != nil || resp.Handoff == nil {
		return resp, err
	}
	memory, err := h.store.Get(ctx, resp.Scope.Handoff, h.id)
	if err != nil {
		return resp, err
	}
	handoff := *resp.Handoff
	handoff.ID, handoff.Subject, handoff.Content = memory.ID, memory.Subject, memory.Content
	handoff.Range.TotalBytes, handoff.Range.ReturnedBytes, handoff.Range.NextOffset = len(memory.Content), len(memory.Content), len(memory.Content)
	resp.Handoff = &handoff
	return resp, nil
}

// bootstrapSummary is what a first turn's model received of the bootstrap:
// the stub ids per arm and every role notice.
func bootstrapSummary(text string) string {
	var envelope struct {
		Bootstrap *struct {
			Roles []struct {
				Role      string `json:"role"`
				Available bool   `json:"available"`
				Notice    string `json:"notice"`
			} `json:"roles"`
			Recent, Sessions, Project, Shared, About []struct{ ID int64 }
		} `json:"bootstrap"`
	}
	if json.Unmarshal([]byte(text), &envelope) != nil || envelope.Bootstrap == nil {
		return "no bootstrap"
	}
	b := envelope.Bootstrap
	var parts []string
	for _, arm := range []struct {
		name string
		rows []struct{ ID int64 }
	}{{"recent", b.Recent}, {"sessions", b.Sessions}, {"project", b.Project}, {"shared", b.Shared}, {"about", b.About}} {
		ids := make([]string, 0, len(arm.rows))
		for _, row := range arm.rows {
			ids = append(ids, fmt.Sprint(row.ID))
		}
		parts = append(parts, arm.name+"["+strings.Join(ids, ",")+"]")
	}
	for _, role := range b.Roles {
		if role.Notice != "" || !role.Available {
			parts = append(parts, fmt.Sprintf("%s(available=%v): %q", role.Role, role.Available, role.Notice))
		}
	}
	return strings.Join(parts, " ")
}

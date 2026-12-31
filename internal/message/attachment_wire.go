package message

import (
	"context"
	"slices"
	"strconv"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// attachmentWire measures string contents without building an escaped body.
// Codex can carry its context packet inside another JSON string.
type attachmentWire struct {
	nested  bool
	binding seam.BindingCoordinate
}

// Match encoding/json's default HTML escaping. A second pass escapes each
// backslash and quote emitted by the first. Delimiters are in block overhead.
func (w attachmentWire) text(s string) int64 {
	var outer int64
	if w.nested {
		outer = 1
	}
	n := int64(len(s))
	for i, r := range s {
		switch r {
		case '"', '\\':
			n += 1 + 2*outer
		case '\b', '\f', '\n', '\r', '\t':
			n += 1 + outer
		case '<', '>', '&':
			n += 5 + outer
		case '\u2028', '\u2029':
			n += 3 + outer // three-byte rune becomes six ASCII bytes
		case utf8.RuneError:
			if _, size := utf8.DecodeRuneInString(s[i:]); size == 1 {
				n += 5 + outer // invalid byte becomes \ufffd
			}
		default:
			if r < 0x20 {
				n += 5 + outer
			}
		}
	}
	return n
}

// A new native thread sends earlier rows as text even though hydrateImages
// removes them from media replay. Carry only their cost across that boundary.
type attachmentSeedBytesKey struct{}

func withAttachmentSeedBudget(ctx context.Context, req seam.DispatchRequest) context.Context {
	if !req.NativeThreadSeedPrepared || len(req.History.Entries) == 0 || !slices.ContainsFunc(req.Command.Input.Blocks, isAttachmentDocument) {
		return ctx
	}
	wire := attachmentWire{nested: true, binding: req.Binding}
	return context.WithValue(ctx, attachmentSeedBytesKey{}, wire.history(req.History))
}

func (w attachmentWire) prompt(ctx context.Context, req seam.DispatchRequest) int64 {
	// Leave headroom for provider framing, default tools and host fields added
	// after hydration. Keep the existing tighter frame's safety margin.
	var n int64
	if w.nested {
		seed, _ := ctx.Value(attachmentSeedBytesKey{}).(int64)
		n = 2_000_000 + seed
	} else {
		n = 256 << 10
		n += w.text(req.AgentDefinition.EffectiveInstructions()) + w.text(provider.HostContextInstructions(req))
		if req.HostTools != nil {
			for _, def := range req.HostTools.Definitions {
				n += 256 + w.text(def.Name) + w.text(def.Description) + w.text(string(def.InputSchema))
			}
		}
	}
	if req.History.Recovery != nil {
		n += w.text(req.History.Recovery.Text)
	}
	n += w.history(req.History)
	if turns := req.CurrentPromptWorkingTurns(); turns != nil {
		return n + w.turns(turns)
	}
	return n + w.content(req.CurrentPromptInput())
}

func (w attachmentWire) history(history seam.Transcript) int64 {
	var n int64
	for _, e := range history.Entries {
		// These host additions are projected after image hydration on replay.
		if e.SentKeyframe != nil {
			n += w.text(*e.SentKeyframe)
		}
		for _, addition := range e.HostPromptAppends {
			if w.nested && addition.GoalPrompt {
				continue // NativeSeedHistory omits previous goal instructions.
			}
			n += 256 + w.text(addition.Text)
		}
		if e.WorkingTurns != nil {
			n += w.turns(e.WorkingTurns)
		} else {
			n += w.content(e.Input)
			if e.Response != nil {
				n += w.content(*e.Response)
			}
		}
	}
	return n
}

func (w attachmentWire) turns(turns *seam.WorkingTurnSequence) int64 {
	var n int64
	for _, turn := range turns.Turns {
		n += w.content(turn.Content)
	}
	return n
}

func (w attachmentWire) content(c seam.Content) int64 {
	var n int64
	for _, b := range c.Blocks {
		// Block and role wrappers. Images are counted separately by the
		// hydrator, including hydrated tool results. Reserve a local note
		// for every file before admitting any payload, newest first.
		if w.nested && b.Type == seam.ContentBlockReasoning {
			continue // Earlier reasoning is not carried by Codex.
		}
		n += 256 + w.text(b.Text)
		if isAttachmentDocument(b) {
			n += 2048 + w.text(strconv.Quote(b.Filename)) + w.text(b.MediaType)
		} else if !mediaBlockType(b.Type) {
			n += w.text(string(b.Data))
		}
		if !w.nested && b.ProviderPart != nil && b.ProviderPart.Matches(w.binding) {
			n += w.text(b.ProviderPart.Signature)
		}
		if call := b.ToolCall; call != nil {
			n += w.text(call.Name) + w.text(string(call.Arguments))
		}
		if result := b.ToolResult; result != nil && !mediaBlockType(b.Type) {
			n += w.content(result.Content) + w.text(string(result.StructuredContent)) + w.text(string(result.Metadata))
		}
	}
	return n
}

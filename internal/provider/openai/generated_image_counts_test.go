package openai

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// imggate review 1: on Chat Completions an earlier generated image sent back
// as a user image part is the replay line's input_image, not a user upload.
func TestChatReplayedGeneratedImageIsNotCountedAsUserAttachment(t *testing.T) {
	image := foreignGeneratedImage("gpt-6.2-sol", seam.GeneratedToolOpenAIImageGeneration, "account")
	raw, replay, req := encodeWithHistoryImage(t, "gpt-4.1", []string{"text", "image"}, image)
	if !strings.Contains(raw, "cG5nIQ==") {
		t.Fatalf("image not sent: %s", raw)
	}
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, nil))
	logChatToolImages(context.Background(), logger, req, replay.toolImages)
	(&Adapter{log: logger}).logImageReplay(context.Background(), req, replay)
	if strings.Contains(log.String(), "chat completions user images sent") || !strings.Contains(log.String(), "replayed_as_input_image=1") {
		t.Fatalf("replayed image logged as a user attachment: %s", log.String())
	}
}

// imggate review 2: an account whose replayed image the provider refused gets
// the note with reason provider_refused_replay, not bytes_missing.
func TestProviderRefusedReplayIsItsOwnReason(t *testing.T) {
	image := foreignGeneratedImage("gpt-6.2-sol", seam.GeneratedToolOpenAIImageGeneration, "account")
	image.Data = provider.WithheldGeneratedImageData(provider.ReplayProviderRefused)
	raw, replay, req := encodeWithHistoryImage(t, "gpt-6-luna", []string{"text", "image"}, image)
	if strings.Contains(raw, "input_image") || !strings.Contains(raw, "It is not re-sent") {
		t.Fatalf("want the note: %s", raw)
	}
	var log bytes.Buffer
	(&Adapter{log: slog.New(slog.NewTextHandler(&log, nil))}).logImageReplay(context.Background(), req, replay)
	if !strings.Contains(log.String(), `reasons="provider_refused_replay=1"`) {
		t.Fatalf("log does not name provider_refused_replay: %s", log.String())
	}
}

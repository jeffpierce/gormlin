package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// DiscordRESTSender applies one immutable durable projection using the session's
// rate-limit buckets. It does not own retries; the durable delivery owner does.
type DiscordRESTSender struct {
	Session      *discordgo.Session
	ReadArtifact func(context.Context, seam.DiscordRenderAttachment) ([]byte, error)
}

const maxDiscordMultipartRequest = 24 << 20

type DiscordRESTResult struct {
	Status           string
	RemoteMessageIDs []string
	Cause            string
	RetryAfter       time.Duration
}

// Send applies all ordered chunks for a delivery. Existing message IDs are
// edited in place; only missing trailing chunks are created. Create requests
// use Discord's nonce/enforce_nonce fields to make a repeated create safe.
func (s DiscordRESTSender) Send(ctx context.Context, delivery seam.DiscordDelivery) DiscordRESTResult {
	ids := append([]string(nil), delivery.RemoteMessageIDs...)
	result := DiscordRESTResult{Status: "delivered", RemoteMessageIDs: ids}
	if err := validateRESTDelivery(s.Session, delivery); err != nil {
		result.Status, result.Cause = "failed", err.Error()
		return result
	}
	if len(ids) > len(delivery.Chunks) {
		result.Status = "failed"
		result.Cause = "projection has fewer chunks than already-created Discord messages"
		return result
	}
	endpoint := discordgo.EndpointChannelMessages(delivery.Destination.DMChannelID)
	attachmentFailure := ""
	for i, chunk := range delivery.Chunks {
		if i < len(ids) {
			if err := s.edit(ctx, delivery.Destination.DMChannelID, ids[i], chunk.Content); err != nil {
				return classifyDiscordRESTError(result, err)
			}
			continue
		}
		content := chunk.Content
		files := make([]*discordgo.File, 0, len(chunk.Attachments))
		for _, attachment := range chunk.Attachments {
			filename := safeDiscordFilename(attachment.Filename)
			var data []byte
			var readErr error
			if s.ReadArtifact == nil || attachment.URI == "" {
				readErr = errors.New("canonical object reader is unavailable")
			} else {
				data, readErr = s.ReadArtifact(ctx, attachment)
			}
			if readErr != nil {
				if attachmentFailure == "" {
					attachmentFailure = "one or more canonical attachments were unavailable: " + filename
				}
				content += "\n[Attachment unavailable: " + filename + "]"
				continue
			}
			files = append(files, &discordgo.File{Name: filename, ContentType: attachment.MediaType, Reader: bytes.NewReader(data)})
		}
		body := map[string]any{"content": content, "nonce": chunk.Nonce, "enforce_nonce": true,
			"allowed_mentions": map[string]any{"parse": []string{}}}
		var response []byte
		var err error
		if len(files) > 0 {
			contentType, multipartBody, encodeErr := discordgo.MultipartBodyWithJSON(body, files)
			if encodeErr != nil {
				result.Status, result.Cause = "failed", "canonical attachment could not be encoded for Discord upload"
				return result
			}
			if len(multipartBody) > maxDiscordMultipartRequest {
				attachmentFailure = "canonical attachment exceeds the host's 24 MiB Discord request budget"
				body["content"] = "[Attachment unavailable: exceeds the host's safe 24 MiB upload budget]"
				response, err = s.Session.RequestWithBucketID(http.MethodPost, endpoint, body, endpoint,
					discordgo.WithContext(ctx), discordgo.WithRetryOnRatelimit(false), discordgo.WithRestRetries(0))
			} else {
				response, err = s.Session.RequestRaw(http.MethodPost, endpoint, contentType, multipartBody, endpoint, 0,
					discordgo.WithContext(ctx), discordgo.WithRetryOnRatelimit(false), discordgo.WithRestRetries(0))
			}
		} else {
			response, err = s.Session.RequestWithBucketID(http.MethodPost, endpoint, body, endpoint,
				discordgo.WithContext(ctx), discordgo.WithRetryOnRatelimit(false), discordgo.WithRestRetries(0))
		}
		if err != nil {
			return classifyDiscordRESTError(result, err)
		}
		var message discordgo.Message
		if err = json.Unmarshal(response, &message); err != nil || message.ID == "" {
			result.Status = "interrupted"
			result.Cause = "Discord create response did not include a usable message ID"
			return result
		}
		ids = append(ids, message.ID)
		result.RemoteMessageIDs = append([]string(nil), ids...)
	}
	if attachmentFailure != "" {
		result.Status, result.Cause = "failed", attachmentFailure
	}
	return result
}

func safeDiscordFilename(value string) string {
	value = filepath.Base(strings.ReplaceAll(value, "\\", "/"))
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, value)
	if value == "" || value == "." || value == "/" {
		return "attachment"
	}
	if len([]rune(value)) > 100 {
		value = string([]rune(value)[:100])
	}
	return value
}

func (s DiscordRESTSender) edit(ctx context.Context, channelID, messageID, content string) error {
	endpoint := discordgo.EndpointChannelMessage(channelID, messageID)
	_, err := s.Session.RequestWithBucketID(http.MethodPatch, endpoint, map[string]any{
		"content":          content,
		"allowed_mentions": map[string]any{"parse": []string{}},
	}, endpoint, discordgo.WithContext(ctx), discordgo.WithRetryOnRatelimit(false), discordgo.WithRestRetries(0))
	return err
}

func validateRESTDelivery(session *discordgo.Session, d seam.DiscordDelivery) error {
	if session == nil {
		return errors.New("Discord REST session is unavailable")
	}
	if !discordSnowflake(d.Destination.DMChannelID) || len(d.Chunks) == 0 {
		return errors.New("Discord delivery has no pinned channel or render chunks")
	}
	for i, chunk := range d.Chunks {
		if chunk.Ordinal != i || chunk.Nonce == "" || len([]rune(chunk.Content)) > 2000 {
			return fmt.Errorf("Discord render chunk %d is invalid", i)
		}
		if i >= len(d.RemoteMessageIDs) && len(chunk.Nonce) > 25 {
			return fmt.Errorf("Discord render chunk %d has an oversized nonce", i)
		}
	}
	for i, id := range d.RemoteMessageIDs {
		if !discordSnowflake(id) {
			return fmt.Errorf("Discord remote message ID %d is invalid", i)
		}
	}
	return nil
}

func discordSnowflake(value string) bool {
	if value == "" || strings.TrimSpace(value) != value {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func classifyDiscordRESTError(result DiscordRESTResult, err error) DiscordRESTResult {
	var rateLimit *discordgo.RateLimitError
	if errors.As(err, &rateLimit) {
		result.Status = "pending"
		if rateLimit.RateLimit != nil {
			result.RetryAfter = rateLimit.RetryAfter
		}
		result.Cause = "Discord rate limit; durable delivery remains pending"
		return result
	}
	var restErr *discordgo.RESTError
	if errors.As(err, &restErr) && restErr.Response != nil {
		code := restErr.Response.StatusCode
		switch {
		case code >= 400 && code < 500:
			result.Status = "failed"
			result.Cause = fmt.Sprintf("Discord rejected the request with HTTP %d", code)
		case code >= 500:
			result.Status = "interrupted"
			result.Cause = fmt.Sprintf("Discord returned HTTP %d; the result of the request was not observed", code)
		default:
			result.Status = "interrupted"
			result.Cause = "Discord REST response was not a success; the request was cut off before Discord's result was observed"
		}
		return result
	}
	result.Status = "interrupted"
	result.Cause = "Discord REST transport ended before a result was observed"
	return result
}

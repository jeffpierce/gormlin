package discord

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func ObjectAttachmentReader(store objects.Store) func(context.Context, seam.DiscordRenderAttachment) ([]byte, error) {
	return func(ctx context.Context, artifact seam.DiscordRenderAttachment) ([]byte, error) {
		const prefix = "gormlin-objects://sha256/"
		if !strings.HasPrefix(artifact.URI, prefix) || len(artifact.URI) != len(prefix)+2+1+2+1+64 {
			return nil, errors.New("artifact reference is not a canonical object-store URI")
		}
		parts := strings.Split(strings.TrimPrefix(artifact.URI, prefix), "/")
		if len(parts) != 3 || len(parts[0]) != 2 || len(parts[1]) != 2 || len(parts[2]) != 64 ||
			!strings.HasPrefix(parts[2], parts[0]+parts[1]) || strings.ToLower(parts[2]) != parts[2] {
			return nil, errors.New("artifact reference is malformed")
		}
		if _, err := hex.DecodeString(parts[2]); err != nil {
			return nil, errors.New("artifact reference digest is malformed")
		}
		if artifact.Size < 0 || artifact.MediaType == "" {
			return nil, errors.New("artifact metadata is incomplete")
		}
		return store.Read(ctx, objects.Ref{Digest: parts[2], MediaType: artifact.MediaType, Size: artifact.Size})
	}
}

func ObjectAttachmentImporter(store objects.Store) func(context.Context, RemoteAttachment) (seam.ContentBlock, error) {
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return func(ctx context.Context, attachment RemoteAttachment) (seam.ContentBlock, error) {
		if attachment.Size < 1 || attachment.Size > objects.MaxSize || !allowedAttachmentURL(attachment.URL) {
			return seam.ContentBlock{}, fmt.Errorf("Discord attachment identity or size is outside the import bounds")
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, attachment.URL, nil)
		if err != nil {
			return seam.ContentBlock{}, fmt.Errorf("Discord attachment request is invalid")
		}
		response, err := client.Do(request)
		if err != nil {
			return seam.ContentBlock{}, fmt.Errorf("Discord attachment request failed (%T)", err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return seam.ContentBlock{}, fmt.Errorf("Discord attachment returned HTTP %d", response.StatusCode)
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, objects.MaxSize+1))
		if err != nil || int64(len(data)) != attachment.Size || int64(len(data)) > objects.MaxSize {
			return seam.ContentBlock{}, fmt.Errorf("Discord attachment bytes did not match the declared size")
		}
		mediaType := http.DetectContentType(data)
		if parsed, _, parseErr := mime.ParseMediaType(mediaType); parseErr == nil {
			mediaType = parsed
		}
		ref, err := store.Put(ctx, data, mediaType)
		if err != nil {
			return seam.ContentBlock{}, fmt.Errorf("Discord attachment could not be stored (%T)", err)
		}
		provenance, _ := json.Marshal(map[string]string{"source": "discord", "attachment_id": attachment.ID})
		return seam.ContentBlock{Type: seam.ContentBlockResource, URI: store.URI(ref), MediaType: ref.MediaType,
			Filename: safeAttachmentFilename(attachment.Filename), Size: ref.Size, Data: provenance}, nil
	}
}

func safeAttachmentFilename(value string) string {
	value = filepath.Base(strings.ReplaceAll(value, "\\", "/"))
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == ':' {
			return -1
		}
		return r
	}, value)
	if clean == "" || clean == "." || clean == "/" {
		return "attachment"
	}
	if len([]rune(clean)) > 255 {
		clean = string([]rune(clean)[:255])
	}
	return clean
}

func allowedAttachmentURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "cdn.discordapp.com" || host == "media.discordapp.net"
}

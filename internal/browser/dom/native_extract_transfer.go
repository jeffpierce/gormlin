package dom

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// pullExtraction reads the walk result the page holds under token, one chunk
// per evaluation, each pinned to the walk's renderer context. It checks every
// chunk's length and the whole payload's FNV-1a hash (over UTF-16 units, as
// the page computed it) before anything is decoded.
func pullExtraction(ctx context.Context, eval NativeEvaluator, pinned seam.BrowserReadContext,
	token string, head extractHeader) (string, int, error) {
	if head.PayloadUnits <= 0 || head.PayloadUnits > extractMaxPayloadUnits {
		return "", 0, &ExtractError{Code: ExtractTransferCorrupt, Stage: "transfer",
			cause: fmt.Errorf("page reported %d payload units (bound %d)", head.PayloadUnits, extractMaxPayloadUnits)}
	}
	var builder strings.Builder
	builder.Grow(head.PayloadUnits)
	hash, offset, chunks := uint32(0x811c9dc5), 0, 0
	for offset < head.PayloadUnits {
		started := time.Now()
		raw, context, err := eval(ctx, &pinned, nativeExtractChunkExpression(token, offset))
		if err != nil {
			return "", chunks, wrapNativeError(err)
		}
		if context != pinned {
			return "", chunks, &NativeReadError{Code: "stale_context", cause: errors.New("chunk came from another renderer context")}
		}
		end, data, err := parseExtractChunk(raw, offset)
		if err != nil {
			return "", chunks, err
		}
		units := 0
		hash, units = fnvUTF16(hash, data)
		if units != end-offset || end > head.PayloadUnits {
			return "", chunks, &ExtractError{Code: ExtractTransferCorrupt, Stage: "transfer",
				cause: fmt.Errorf("chunk at %d carried %d units, page said %d", offset, units, end-offset)}
		}
		builder.WriteString(data)
		chunks++
		slog.DebugContext(ctx, "browser extraction chunk pulled", "module", "browser", "chunk", chunks,
			"offset", offset, "end", end, "payload_units", head.PayloadUnits, "elapsed_ms", time.Since(started).Milliseconds())
		offset = end
	}
	if hash != head.PayloadHash {
		return "", chunks, &ExtractError{Code: ExtractTransferCorrupt, Stage: "transfer",
			cause: fmt.Errorf("payload hash %08x, page said %08x", hash, head.PayloadHash)}
	}
	return builder.String(), chunks, nil
}

func parseExtractChunk(raw string, offset int) (int, string, error) {
	if strings.HasPrefix(raw, "!") {
		reason, _ := clip(raw[1:], 16)
		return 0, "", &ExtractError{Code: ExtractTransferLost, Stage: "transfer",
			cause: fmt.Errorf("page holder %s at offset %d", reason, offset)}
	}
	separator := strings.IndexByte(raw, ';')
	if !strings.HasPrefix(raw, "+") || separator < 2 || separator > 12 {
		return 0, "", &ExtractError{Code: ExtractTransferCorrupt, Stage: "transfer", cause: errors.New("chunk has no position prefix")}
	}
	end, err := strconv.Atoi(raw[1:separator])
	if err != nil || end <= offset {
		return 0, "", &ExtractError{Code: ExtractTransferCorrupt, Stage: "transfer", cause: fmt.Errorf("chunk end %q does not advance past %d", raw[1:separator], offset)}
	}
	return end, raw[separator+1:], nil
}

// fnvUTF16 continues FNV-1a 32 over s's UTF-16 code units and counts them.
func fnvUTF16(hash uint32, s string) (uint32, int) {
	units := 0
	mix := func(unit uint32) {
		hash ^= unit
		hash *= 0x01000193
		units++
	}
	for _, r := range s {
		if r >= 0x10000 {
			high, low := utf16.EncodeRune(r)
			mix(uint32(high))
			mix(uint32(low))
			continue
		}
		mix(uint32(r))
	}
	return hash, units
}

// releaseExtraction drops the page's copy after a failed transfer. It is best
// effort: the page's own 30 s timer removes it anyway.
func releaseExtraction(ctx context.Context, eval NativeEvaluator, pinned seam.BrowserReadContext, token string) {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if _, _, err := eval(releaseCtx, &pinned, nativeExtractReleaseExpression(token)); err != nil {
		slog.DebugContext(ctx, "browser extraction release failed", "module", "browser", "cause", err.Error())
	}
}

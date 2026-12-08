package artifactsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/objectserve"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

// previewVersion changes whenever the shape or content a preview engine
// produces changes, so older cached results can never answer a new request.
const previewVersion = "p1"

const (
	textCapInline = 16 << 10
	textCapFull   = 1 << 20
	// Engines read the whole source into memory; pdfsheet and office both cap
	// their input at 64 MiB, so a larger file is refused before it is read.
	engineInputMax = 64 << 20
)

type payload = seam.ArtifactsPreviewReply

// Preview answers artifacts.preview with a typed payload per family. Derived
// previews are cached by source digest plus request parameters; identical
// concurrent requests share one computation; a miss never blocks another
// request's route or lane.
func (s *Service) Preview(ctx context.Context, req seam.ArtifactsPreviewRequest) seam.ArtifactsPreviewReply {
	started := time.Now()
	reply := emptyReply()
	if req.Mode != seam.ArtifactPreviewInline && req.Mode != seam.ArtifactPreviewFull {
		reply.Failure = failureOf(CodeInvalid, "Preview mode must be inline or full.", fmt.Errorf("mode %q", req.Mode))
		return reply
	}
	// One reply budget covers the waits below (startup, slot, render), so
	// the desktop gets an answer it is still waiting for. The manifest read
	// just below doesn't watch it: it is plain file I/O, normally quick.
	ctx, cancel := s.eng.replyContext(ctx)
	defer cancel()
	doc, err := s.Store.Get(ctx, req.ID, req.Version)
	if err != nil {
		code, msg := CodeNotFound, "This artifact version no longer exists."
		if !validID(req.ID) {
			code, msg = CodeInvalid, "That is not an artifact id."
		}
		s.Log.Debug("artifact preview refused", "module", "artifacts", "id", req.ID, "version", req.Version, "code", code, "cause", err)
		reply.Failure = failureOf(code, msg, err)
		return reply
	}
	rc := s.Store.Receipt(req.ID, doc.Version.Version, doc)
	reply.Receipt = wire(rc)
	var p *payload
	var hit bool
	switch seam.ArtifactFamily(rc.Family) {
	case seam.ArtifactFamilyImage, seam.ArtifactFamilySVG, seam.ArtifactFamilyHTML, seam.ArtifactFamilyMermaid,
		seam.ArtifactFamilyAudio, seam.ArtifactFamilyVideo:
		p, err = s.previewObject(rc)
	case seam.ArtifactFamilyMarkdown, seam.ArtifactFamilyCode, seam.ArtifactFamilyText:
		p, err = s.previewText(rc, req.Mode)
	case seam.ArtifactFamilyPDF:
		p, hit, err = s.previewPDF(ctx, rc, req)
	case seam.ArtifactFamilySpreadsheet:
		p, hit, err = s.previewSheet(ctx, rc, req)
	case seam.ArtifactFamilyDocument:
		p, hit, err = s.previewDocument(ctx, rc, req.Mode)
	case seam.ArtifactFamilyPresentation:
		p, hit, err = s.previewPresentation(ctx, rc, req.Mode)
	case seam.ArtifactFamilyArchive:
		p, hit, err = s.previewArchive(ctx, rc, req.Mode)
	default:
		p = &payload{Kind: seam.ArtifactPreviewFile}
	}
	if err != nil {
		reply.Kind = kindFor(rc.Family)
		reply.Failure = failure(err)
		s.Log.Debug("artifact preview failed", "module", "artifacts", "id", rc.ID, "version", rc.Version, "family", rc.Family,
			"code", reply.Failure.Code, "cause", err, "elapsed_ms", time.Since(started).Milliseconds())
		return reply
	}
	out := *p
	out.Receipt, out.Cached, out.OK = reply.Receipt, hit, true
	normalize(&out)
	s.Log.Debug("artifact preview", "module", "artifacts", "id", rc.ID, "version", rc.Version, "family", rc.Family,
		"kind", string(out.Kind), "cached", hit, "elapsed_ms", time.Since(started).Milliseconds())
	return out
}

func emptyReply() seam.ArtifactsPreviewReply {
	r := seam.ArtifactsPreviewReply{}
	normalize(&r)
	return r
}

// normalize makes every array non-nil so the wire never carries null.
func normalize(p *payload) {
	if p.Pages == nil {
		p.Pages = []string{}
	}
	if p.Sheets == nil {
		p.Sheets = []seam.ArtifactSheet{}
	}
	if p.Columns == nil {
		p.Columns = []string{}
	}
	if p.Rows == nil {
		p.Rows = [][]string{}
	}
	if p.Notes == nil {
		p.Notes = []string{}
	}
	if p.Slides == nil {
		p.Slides = []string{}
	}
	if p.Entries == nil {
		p.Entries = []seam.ArtifactArchiveEntry{}
	}
}

func kindFor(family string) seam.ArtifactPreviewKind {
	switch seam.ArtifactFamily(family) {
	case seam.ArtifactFamilyImage, seam.ArtifactFamilySVG, seam.ArtifactFamilyHTML, seam.ArtifactFamilyMermaid, seam.ArtifactFamilyAudio, seam.ArtifactFamilyVideo:
		return seam.ArtifactPreviewObject
	case seam.ArtifactFamilyMarkdown, seam.ArtifactFamilyCode, seam.ArtifactFamilyText:
		return seam.ArtifactPreviewText
	case seam.ArtifactFamilyPDF:
		return seam.ArtifactPreviewPDF
	case seam.ArtifactFamilySpreadsheet:
		return seam.ArtifactPreviewSpreadsheet
	case seam.ArtifactFamilyDocument:
		return seam.ArtifactPreviewDocument
	case seam.ArtifactFamilyPresentation:
		return seam.ArtifactPreviewPresentation
	case seam.ArtifactFamilyArchive:
		return seam.ArtifactPreviewArchive
	}
	return seam.ArtifactPreviewFile
}

// previewObject points the page at the stored object. The object is opened
// once so a missing file is a typed failure here, not a broken image there.
func (s *Service) previewObject(rc artifact.Receipt) (*payload, error) {
	obj, err := objectserve.Open(s.Objects.Root, rc.Digest)
	if err != nil {
		return nil, objectError(err)
	}
	obj.Close()
	return &payload{Kind: seam.ArtifactPreviewObject, URI: rc.URI, MediaType: rc.MediaType}, nil
}

func objectError(err error) error {
	switch {
	case errors.Is(err, objectserve.ErrNotFound):
		return newPreviewError(CodeObjectGone, "The stored bytes for this artifact are missing.", err)
	case errors.Is(err, objectserve.ErrTooLarge):
		return newPreviewError(CodeTooBig, "This file is too large to open here.", err)
	}
	return newPreviewError(CodeObjectBad, "The stored bytes for this artifact could not be read.", err)
}

// previewText returns the head of a text artifact, capped, with a truncated
// flag. Only the capped head is read; a 128 MiB log never loads whole.
func (s *Service) previewText(rc artifact.Receipt, mode seam.ArtifactPreviewMode) (*payload, error) {
	limit := textCapFull
	if mode == seam.ArtifactPreviewInline {
		limit = textCapInline
	}
	obj, err := objectserve.Open(s.Objects.Root, rc.Digest)
	if err != nil {
		return nil, objectError(err)
	}
	defer obj.Close()
	buf := make([]byte, min(int64(limit), obj.Size))
	n, _ := obj.File.ReadAt(buf, 0)
	buf = buf[:n]
	truncated := obj.Size > int64(n)
	if truncated {
		for cut := 0; cut < utf8.UTFMax && len(buf) > 0 && !utf8.Valid(buf); cut++ {
			buf = buf[:len(buf)-1] // drop a rune split by the cap
		}
	}
	text := strings.ToValidUTF8(string(buf), "\uFFFD")
	return &payload{Kind: seam.ArtifactPreviewText, Text: text, Language: rc.Language, Truncated: truncated}, nil
}

// readSource loads a stored object whole for an engine that needs every byte,
// verifying its digest. Sources over limit are refused before any read.
func (s *Service) readSource(ctx context.Context, rc artifact.Receipt, limit int64) ([]byte, error) {
	if rc.Size > limit {
		return nil, newPreviewError(CodeTooBig, "This file is too large to preview. Open it in its own app or download it.",
			fmt.Errorf("%d bytes exceeds the %d byte preview limit", rc.Size, limit))
	}
	store := s.Objects
	store.Limit = artifact.MaxFile
	data, err := store.Read(ctx, objects.Ref{Digest: rc.Digest, MediaType: "application/octet-stream", Size: rc.Size})
	if err != nil {
		var oe *objects.Error
		if errors.As(err, &oe) && oe.Code == objects.CodeMissing {
			return nil, newPreviewError(CodeObjectGone, "The stored bytes for this artifact are missing.", err)
		}
		return nil, newPreviewError(CodeObjectBad, "The stored bytes for this artifact could not be read.", err)
	}
	return data, nil
}

// cachedPreview runs fn through the engine under a key made of the source
// digest, the file extension that picks the parser, and the request parameters.
func (s *Service) cachedPreview(ctx context.Context, rc artifact.Receipt, engineName, params string, fn func(context.Context) (result, error)) (*payload, bool, error) {
	sum := sha256.Sum256([]byte(strings.Join([]string{previewVersion, rc.Digest, engineName, extOf(rc.Filename), params}, "\x00")))
	res, hit, err := s.eng.do(ctx, hex.EncodeToString(sum[:]), engineName, fn)
	if err != nil {
		return nil, false, asPreviewError(err)
	}
	return res.payload, hit, nil
}

func extOf(name string) string {
	i := strings.LastIndexByte(name, '.')
	if i < 0 {
		return ""
	}
	return strings.ToLower(name[i:])
}

// displayName strips control and format characters from a name taken from
// inside a file (archive entries) before it is shown.
func displayName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b.WriteRune(r)
	}
	out := b.String()
	if len([]rune(out)) > 300 {
		out = string([]rune(out)[:300]) + "…"
	}
	return out
}

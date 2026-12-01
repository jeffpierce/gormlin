package artifactsvc

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/office"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

const (
	// The viewer's CSP only lets an iframe draw data: and blob: images, so a
	// document's pictures travel inside its HTML as data: URIs. They are
	// bounded so one picture-heavy file cannot make a multi-hundred-megabyte
	// reply: each image, and all of them together.
	inlineImageMax      = 4 << 20
	inlineImagesTotal   = 12 << 20
	inlineImagesCompact = 512 << 10
	maxSlides           = 200
	slidesInline        = 3
	htmlReplyMax        = 24 << 20
	// A transparent 1x1 GIF stands where an image was left out.
	blankImage = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"
)

var imageRef = regexp.MustCompile(`src="gormlin-image:(\d+)"`)

// previewDocument turns DOCX/ODT/RTF into sanitized HTML with its images
// inlined as bounded data: URIs, so each sits where the author put it.
func (s *Service) previewDocument(ctx context.Context, rc artifact.Receipt, mode seam.ArtifactPreviewMode) (*payload, bool, error) {
	format, err := officeFormat(rc, map[string]string{".docx": "docx", ".docm": "docx", ".odt": "odt", ".rtf": "rtf"},
		map[string]string{
			"application/vnd.openxmlformats-officedocument.wordprocessingml.document": "docx",
			"application/vnd.oasis.opendocument.text":                                 "odt", "application/rtf": "rtf",
		})
	if err != nil {
		return nil, false, err
	}
	return s.cachedPreview(ctx, rc, "document", "m"+string(mode), func(ctx context.Context) (result, error) {
		data, err := s.readSource(ctx, rc, engineInputMax)
		if err != nil {
			return result{}, err
		}
		doc, err := office.RenderDocument(ctx, format, bytes.NewReader(data))
		if err != nil {
			return result{}, err
		}
		budget := inlineImagesTotal
		if mode == seam.ArtifactPreviewInline {
			budget = inlineImagesCompact
		}
		html, notes := inlineImages(doc, budget)
		if len(html) > htmlReplyMax {
			return result{}, newPreviewError("ERR-PREVIEW-OUTPUT-LIMIT", friendly("ERR-PREVIEW-OUTPUT-LIMIT"),
				fmt.Errorf("document HTML is %d bytes with images inlined (limit %d)", len(html), htmlReplyMax))
		}
		out := &payload{Kind: seam.ArtifactPreviewDocument, HTML: html, Fidelity: string(doc.Fidelity), Notes: append(doc.Notes, notes...)}
		return result{payload: out, size: len(html) + 512}, nil
	})
}

// inlineImages replaces each gormlin-image:N reference with a data: URI. An
// image over the per-image cap, over the remaining budget, or of a type a
// browser will not draw from a data: URI becomes a blank pixel, and a note says
// which one and why. The notes surface with the document's fidelity notes.
func inlineImages(doc office.Document, budget int) (string, []string) {
	var notes []string
	used := 0
	omitted := func(n int, why string) string {
		notes = append(notes, fmt.Sprintf("Image %d was left out of the preview: %s.", n+1, why))
		return `src="` + blankImage + `"`
	}
	html := imageRef.ReplaceAllStringFunc(doc.HTML, func(m string) string {
		n, err := strconv.Atoi(imageRef.FindStringSubmatch(m)[1])
		if err != nil || n < 0 || n >= len(doc.Images) {
			return omitted(max(n, 0), "its data is missing from the file")
		}
		img := doc.Images[n]
		switch img.MediaType {
		case "image/png", "image/jpeg", "image/gif", "image/svg+xml", "image/webp", "image/bmp":
		default:
			return omitted(n, "its format ("+img.MediaType+") cannot be drawn in the viewer")
		}
		if len(img.Bytes) > inlineImageMax {
			return omitted(n, fmt.Sprintf("it is %d KB, over the %d KB limit", len(img.Bytes)>>10, inlineImageMax>>10))
		}
		if used+len(img.Bytes) > budget {
			return omitted(n, "the preview's picture budget is used up; open the file for the rest")
		}
		used += len(img.Bytes)
		return `src="data:` + img.MediaType + `;base64,` + base64.StdEncoding.EncodeToString(img.Bytes) + `"`
	})
	return html, notes
}

// previewPresentation renders each slide to SVG, stores them as content-
// addressed objects and returns their URIs with the slide size and fidelity.
func (s *Service) previewPresentation(ctx context.Context, rc artifact.Receipt, mode seam.ArtifactPreviewMode) (*payload, bool, error) {
	format, err := officeFormat(rc, map[string]string{".pptx": "pptx", ".pptm": "pptx", ".odp": "odp"},
		map[string]string{
			"application/vnd.openxmlformats-officedocument.presentationml.presentation": "pptx",
			"application/vnd.oasis.opendocument.presentation":                           "odp",
		})
	if err != nil {
		return nil, false, err
	}
	p, hit, err := s.cachedPreview(ctx, rc, "presentation", "all", func(ctx context.Context) (result, error) {
		data, err := s.readSource(ctx, rc, engineInputMax)
		if err != nil {
			return result{}, err
		}
		deck, err := office.RenderPresentation(ctx, format, bytes.NewReader(data))
		if err != nil {
			return result{}, err
		}
		out := &payload{Kind: seam.ArtifactPreviewPresentation, Width: deck.Width, Height: deck.Height,
			Fidelity: string(deck.Fidelity), Notes: append([]string(nil), deck.Notes...), Slides: []string{}}
		for i, svg := range deck.Slides {
			if i == maxSlides {
				out.Notes = append(out.Notes, fmt.Sprintf("Only the first %d of %d slides are previewed.", maxSlides, len(deck.Slides)))
				break
			}
			ref, err := s.Store.Objects.Put(ctx, []byte(svg), "image/svg+xml")
			if err != nil {
				return result{}, newPreviewError(CodeStore, "A rendered slide could not be saved.", err)
			}
			out.Slides = append(out.Slides, s.Store.Objects.URI(ref))
		}
		return result{payload: out, size: 512 + len(out.Slides)*128}, nil
	})
	if err != nil || mode != seam.ArtifactPreviewInline || len(p.Slides) <= slidesInline {
		return p, hit, err
	}
	compact := *p // the cached payload is shared and never edited
	compact.Slides = p.Slides[:slidesInline]
	compact.Notes = append(append([]string(nil), p.Notes...), fmt.Sprintf("Showing %d of %d slides.", slidesInline, len(p.Slides)))
	return &compact, hit, nil
}

// officeFormat picks the parser from the recorded filename, then the media
// type. Legacy binary formats (.doc, .ppt) have no parser and say so.
func officeFormat(rc artifact.Receipt, byExt, byMedia map[string]string) (string, error) {
	if f, ok := byExt[extOf(rc.Filename)]; ok {
		return f, nil
	}
	if f, ok := byMedia[rc.MediaType]; ok {
		return f, nil
	}
	return "", newPreviewError(codeUnsupportedP, friendly(codeUnsupportedP),
		fmt.Errorf("no preview parser for %q (%s)", strings.TrimPrefix(extOf(rc.Filename), "."), rc.MediaType))
}

package fileopen

import (
	"encoding/base64"
	"io"
	"os"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/contracts/catalog"
	"github.com/jeffpierce/gormlin/internal/imageimport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MaxReadBytes bounds a document or image the app shows itself: the largest
// attachment Gormlin accepts. A larger file is reported as too large, never
// shown cut short.
const MaxReadBytes = imageimport.MaxFileBytes

// read fills reply with a Markdown document's text or an image's data: URL.
// It returns a decision and a sentence when the file is not shown.
func read(reply *seam.FileOpenReply, path string, size int64, mode seam.FileOpenMode) (string, string, error) {
	mediaType := ""
	if mode == seam.FileOpenDocument && !catalog.IsLocalDocument(path) {
		return "not_document", "Only Markdown documents are shown here: " + reply.Name, nil
	}
	if mode == seam.FileOpenImage {
		if mediaType = catalog.LocalImageMediaType(path); mediaType == "" {
			return "not_image", "That is not an image Gormlin can show: " + reply.Name, nil
		}
	}
	tooLarge := "This document is too large to show here. Open it in your editor."
	if mode == seam.FileOpenImage {
		tooLarge = "This image is too large to show here: " + reply.Name
	}
	if size > MaxReadBytes {
		reply.TooLarge = true
		return "too_large", tooLarge, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return "unreadable", "That file could not be read: " + reply.Name, err
	}
	defer file.Close()
	// The size can change between the check and the read; one byte over the
	// bound is enough to know.
	data, err := io.ReadAll(io.LimitReader(file, MaxReadBytes+1))
	if err != nil {
		return "unreadable", "That file could not be read: " + reply.Name, err
	}
	if len(data) > MaxReadBytes {
		reply.TooLarge = true
		return "too_large", tooLarge, nil
	}
	if mode == seam.FileOpenImage {
		reply.URL = "data:" + mediaType + ";base64," + base64.StdEncoding.EncodeToString(data)
		return "", "", nil
	}
	if !utf8.Valid(data) {
		return "not_text", "That document is not readable text: " + reply.Name, nil
	}
	reply.Text = string(data)
	return "", "", nil
}

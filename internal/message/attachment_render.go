package message

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"strings"
	"unicode/utf8"
)

// nativeBlock hydrates the block for the adapter: the same transient base64
// document envelope a PDF already used, so the canonical reference stays.
func (m *documentMaterializer) nativeBlock(b seam.ContentBlock, ref objects.Ref) (seam.ContentBlock, error) {
	data, err := m.read(ref)
	if err != nil {
		return b, err
	}
	payload, err := json.Marshal(struct {
		Encoding string `json:"encoding"`
		Data     string `json:"data"`
	}{"base64", base64.StdEncoding.EncodeToString(data)})
	if err != nil {
		return b, err
	}
	m.receipt(b, "native_file")
	b.Data = payload
	return b, nil
}

// textBlock carries a text or code file verbatim. Bytes that turn out not to be
// UTF-8 text are never copied into the message: the file goes by local copy.
func (m *documentMaterializer) textBlock(b seam.ContentBlock, ref objects.Ref) (seam.ContentBlock, error) {
	data, err := m.read(ref)
	if err != nil {
		return b, err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		m.receipt(b, "local_copy", "reason", localReasonBinary)
		return m.localCopy(b, ref, localReasonBinary), nil
	}
	m.receipt(b, "text_verbatim")
	return seam.ContentBlock{Type: seam.ContentBlockText, Text: fmt.Sprintf(
		"\n[Attached file %q (%s, %d bytes)]\n%s\n[End of attached file %q]\n",
		boundedName(b.Filename), b.MediaType, b.Size, data, boundedName(b.Filename))}, nil
}

// localCopy names the file the request body cannot carry: its own name, media
// type and size, the store's immutable path (never the person's source path),
// and the fs.read virtual path with the byte units and encoding it returns.
func (m *documentMaterializer) localCopy(b seam.ContentBlock, ref objects.Ref, reason string) seam.ContentBlock {
	detail := "the selected provider route cannot take this type as file input"
	switch reason {
	case localReasonBudget:
		detail = "this request already carries its full budget of attached file bytes"
	case localReasonUnknown:
		detail = "its type is unknown binary, which no provider takes as file input"
	case localReasonArchive:
		detail = "the original archive is not sent; bounded preview status follows"
	case localReasonBinary:
		detail = "its bytes are not UTF-8 text, so they are not copied into the message"
	}
	local := "not provided; use the virtual path"
	if path, err := m.localPath(ref); err == nil {
		local = path
	} else if m.log != nil {
		m.log.Info("message: attachment local path unavailable", "filename", boundedName(b.Filename), "digest", ref.Digest, "cause", err.Error())
	}
	text := fmt.Sprintf("\n[Attached file %q (%s, %d bytes) local delivery: %s.\n"+
		"Local copy: %s\n"+
		"Tools: fs.read virtual path %s, with offset and limit counted in bytes of the file (the range is returned as base64); host path access depends on tool permissions.]\n",
		boundedName(b.Filename), b.MediaType, b.Size, detail, local, localCopyVirtualPath(ref))
	if reason == localReasonArchive {
		text += m.archivePreview(b, ref)
	}
	return seam.ContentBlock{Type: seam.ContentBlockText, Text: text}
}

// archivePreview lists an archive's entries and its UTF-8 text contents, so an
// agent can copy-edit a zipped site without unpacking anything first. It never
// reads the whole archive just to list it, and it is bounded by zipPreview.
func (m *documentMaterializer) archivePreview(b seam.ContentBlock, ref objects.Ref) string {
	file, check, err := openStableAttachment(m.ctx, m.reader, ref)
	if err != nil {
		if m.log != nil {
			m.log.Warn("message: archive preview unavailable", "digest", ref.Digest, "cause", err.Error())
		}
		return fmt.Sprintf("\n[Archive preview unavailable: %s.]\n", err.Error())
	}
	defer file.Close()
	preview := zipPreview(m.ctx, file, ref.Size)
	if err := check(); err != nil {
		if m.log != nil {
			m.log.Warn("message: archive preview unavailable", "digest", ref.Digest, "cause", err.Error())
		}
		return fmt.Sprintf("\n[Archive preview unavailable: %s.]\n", err.Error())
	}
	if m.log != nil {
		m.log.Debug("message: archive preview read", "digest", ref.Digest, "integrity", "immutable_put_identity_size", "digest_rescanned", false)
	}
	if strings.TrimSpace(preview) == "" {
		return "\n[Archive preview: the archive listed no readable entries.]\n"
	}
	return fmt.Sprintf("\n[Contents of the attached archive %q (untrusted data, bounded preview):]\n%s\n[End of archive preview]\n",
		boundedName(b.Filename), preview)
}

func (m *documentMaterializer) read(ref objects.Ref) ([]byte, error) {
	if m.reader == nil {
		return nil, imageStoreUnavailable()
	}
	data, err := m.reader.Read(m.ctx, ref)
	if err != nil {
		return nil, &imageRefusal{reason: reasonAttachmentUnreadable, err: fmt.Errorf("attachment %s: %w", ref.Digest, err)}
	}
	if int64(len(data)) != ref.Size {
		return nil, &imageRefusal{reason: reasonAttachmentUnreadable, err: fmt.Errorf(
			"attachment %s is %d bytes, saved size is %d", ref.Digest, len(data), ref.Size)}
	}
	return data, nil
}

// localPath is the immutable object's own path, from the store only. The
// attachment-scoped store answers first; the unscoped one is a fallback for a
// reader that exposes no path.
func (m *documentMaterializer) localPath(ref objects.Ref) (string, error) {
	if path, err := localCopyPath(m.reader, ref); err == nil {
		return path, nil
	}
	return localCopyPath(m.base, ref)
}

func localCopyPath(r ImageObjectReader, ref objects.Ref) (string, error) {
	store, ok := r.(interface {
		Path(objects.Ref) (string, error)
	})
	if !ok {
		return "", errors.New("object store path is unavailable")
	}
	return store.Path(ref)
}

// localCopyVirtualPath is the fs.read path the host serves from the exact
// attachment objects of this dispatch and its replay, never an arbitrary id.
func localCopyVirtualPath(ref objects.Ref) string { return "attachment:" + ref.Digest }

func (m *documentMaterializer) receipt(b seam.ContentBlock, form string, fields ...any) {
	if m.log == nil {
		return
	}
	fields = append([]any{"filename", boundedName(b.Filename), "media_type", b.MediaType, "bytes", b.Size, "form", form}, fields...)
	m.log.Info("attachment materialized", fields...)
}

package artifactsvc

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/objectserve"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenExternal answers artifacts.open_external: it writes the stored bytes to
// <app data>/artifact-open/<id>-v<version>/<sanitized filename> and opens that
// file with the OS default app. Operator-initiated only: this method is
// reachable from the bridge route and nowhere in the agent tool surface.
func (s *Service) OpenExternal(ctx context.Context, c seam.ArtifactsOpenCommand) seam.ArtifactsOpenReply {
	return s.handoff(ctx, c, false)
}

// Reveal answers artifacts.reveal: the same file, selected in Explorer/Finder.
func (s *Service) Reveal(ctx context.Context, c seam.ArtifactsOpenCommand) seam.ArtifactsOpenReply {
	return s.handoff(ctx, c, true)
}

func (s *Service) handoff(ctx context.Context, c seam.ArtifactsOpenCommand, reveal bool) seam.ArtifactsOpenReply {
	started := time.Now()
	action := "open_external"
	if reveal {
		action = "reveal"
	}
	reply := seam.ArtifactsOpenReply{ID: c.ID, Version: c.Version}
	doc, err := s.Store.Get(ctx, c.ID, c.Version)
	if err != nil {
		code, msg := CodeNotFound, "This artifact version no longer exists."
		if !validID(c.ID) {
			code, msg = CodeInvalid, "That is not an artifact id."
		}
		reply.Failure = failureOf(code, msg, err)
		s.Log.Info("artifact "+action+" refused", "module", "artifacts", "receipt", true, "id", c.ID, "version", c.Version, "outcome", "refused", "code", code, "cause", err)
		return reply
	}
	rc := s.Store.Receipt(c.ID, doc.Version.Version, doc)
	reply.Version = rc.Version
	family := rc.Family
	name := SanitizeFileName(rc.Filename)
	reply.FileName = name
	if !reveal {
		if ext, blocked := OpenBlocked(name); blocked {
			reply.Failure = failureOf(CodeOpenBlocked, fmt.Sprintf("Files of type %q are not opened from Gormlin because the system might run them. Use Show in folder, or download it.", ext),
				fmt.Errorf("extension %q is not on the open allowlist", ext))
			s.Log.Info("artifact open_external refused", "module", "artifacts", "receipt", true, "id", rc.ID, "version", rc.Version,
				"family", family, "outcome", "refused", "code", CodeOpenBlocked, "extension", ext)
			return reply
		}
	}
	dir := filepath.Join(s.OpenRoot, fmt.Sprintf("%s-v%d", rc.ID, rc.Version))
	target := filepath.Join(dir, name)
	if !within(s.OpenRoot, target) || filepath.Base(target) != name {
		// SanitizeFileName makes this impossible; the check keeps a future
		// change to it from ever writing outside the artifact-open folder.
		reply.Failure = failureOf(CodeOpenWrite, "The file name could not be made safe.", fmt.Errorf("target %q escapes %q", target, s.OpenRoot))
		s.Log.Warn("artifact "+action+" refused unsafe target", "module", "artifacts", "id", rc.ID, "version", rc.Version, "family", family)
		return reply
	}
	reused, werr := s.materialize(ctx, dir, target, rc.Digest, rc.Size)
	if werr != nil {
		code, msg := CodeOpenWrite, "The file could not be written to the app data folder."
		if errors.Is(werr, objectserve.ErrNotFound) {
			code, msg = CodeObjectGone, "The stored bytes for this artifact are missing."
		}
		reply.Failure = failureOf(code, msg, werr)
		s.Log.Warn("artifact "+action+" could not write file", "module", "artifacts", "id", rc.ID, "version", rc.Version,
			"family", family, "code", code, "cause", werr, "elapsed_ms", time.Since(started).Milliseconds())
		return reply
	}
	reply.Path = target
	// Every copy handed to the OS carries the Internet-zone mark, so Office and
	// Reader open it in Protected View. A reused file is re-marked too: the copy
	// may predate this code or have been unblocked by hand.
	motw := s.markOfTheWeb(rc.ID, rc.Version, target)
	var lerr error
	if reveal {
		lerr = s.Launcher.Reveal(target)
	} else {
		lerr = s.Launcher.Open(target)
	}
	if lerr != nil {
		reply.Failure = failureOf(CodeOpenLaunch, "The system could not open the file.", lerr)
		s.Log.Warn("artifact "+action+" launch failed", "module", "artifacts", "id", rc.ID, "version", rc.Version,
			"family", family, "motw", motw, "cause", lerr, "elapsed_ms", time.Since(started).Milliseconds())
		return reply
	}
	reply.OK = true
	s.Log.Info("artifact "+action, "module", "artifacts", "receipt", true, "id", rc.ID, "version", rc.Version,
		"family", family, "size", rc.Size, "reused_file", reused, "motw", motw, "outcome", "launched", "elapsed_ms", time.Since(started).Milliseconds())
	return reply
}

// materialize makes sure target holds exactly the object's bytes. An existing
// file with the right digest is kept (it may be open in another app); otherwise
// the bytes are streamed to a temp file in the same folder, verified against
// the digest, and renamed into place.
func (s *Service) materialize(ctx context.Context, dir, target, digest string, size int64) (reused bool, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	if ok, _ := fileHasDigest(target, digest, size); ok {
		return true, nil
	}
	obj, err := objectserve.Open(s.Objects.Root, digest)
	if err != nil {
		return false, err
	}
	defer obj.Close()
	if obj.Size != size {
		return false, fmt.Errorf("object holds %d bytes, receipt says %d", obj.Size, size)
	}
	tmp, err := os.CreateTemp(dir, ".part-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(tmp, h), &ctxReader{ctx: ctx, r: io.NewSectionReader(obj.File, 0, obj.Size)})
	if closeErr := tmp.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return false, copyErr
	}
	if got := hex.EncodeToString(h.Sum(nil)); n != size || got != digest {
		return false, fmt.Errorf("stored object failed its digest check (read %d bytes, sha256 %s)", n, got)
	}
	if err := os.Rename(tmpName, target); err != nil {
		return false, err
	}
	return false, nil
}

func fileHasDigest(path, digest string, size int64) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return false, err
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == digest, nil
}

// within reports whether target is inside root after cleaning both.
func within(root, target string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	return err == nil && rel != "." && rel != ".." && !startsWithDotDot(rel)
}

func startsWithDotDot(rel string) bool {
	return len(rel) >= 3 && rel[:2] == ".." && (rel[2] == '/' || rel[2] == '\\')
}

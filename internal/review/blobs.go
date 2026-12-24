package review

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// size is the file's size whether or not its content was kept.
func (i FileImage) size() int64 { return max(i.Size, int64(len(i.Content))) }

// Bytes is the file's content, from Git when the snapshot does not keep it.
func (i FileImage) Bytes(ctx context.Context, repository string) ([]byte, error) {
	var content bytes.Buffer
	err := i.copyTo(ctx, repository, &content)
	return content.Bytes(), err
}

// copyTo writes the file's content to out without holding a large one in
// memory. On an error out has content that is not the file's.
func (i FileImage) copyTo(ctx context.Context, repository string, out io.Writer) error {
	sum := digest(i.Content)
	var err error
	if i.Content == nil && i.Blob != "" {
		sum, err = gitBlob(ctx, repository, i.Blob, out)
	} else {
		_, err = out.Write(i.Content)
	}
	if err != nil {
		return err
	}
	if sum != i.SHA256 {
		return errors.New("review: captured file digest mismatch")
	}
	return nil
}

// keepInGit leaves the content of the largest changes to Git's own object
// store: every file over MaxFileBytes, and every file once the snapshot holds
// MaxSnapshotBytes. Their rows, diffs and landing are unchanged.
func keepInGit(ctx context.Context, root string, files []FileChange) error {
	total := 0
	var omit []*FileImage
	for i := range files {
		file := &files[i]
		for _, image := range []*FileImage{&file.Before, &file.After, &file.Index} {
			if image.Size > 0 && image.Blob == "" { // a large working file
				blob, err := gitInvocation(ctx, root, 4096, "", nil, "hash-object", "-w", "--no-filters", "--", file.Path)
				if err != nil {
					return err
				}
				image.Blob = strings.TrimSpace(string(blob))
				// Git read the file again: what it stored must be what was captured.
				sum, err := gitBlob(ctx, root, image.Blob, io.Discard)
				if err != nil {
					return err
				}
				if sum != image.SHA256 {
					return fmt.Errorf("review: proposed file changed: %s", file.Path)
				}
				continue
			}
			if total+len(image.Content) > MaxSnapshotBytes {
				omit = append(omit, image)
				continue
			}
			total += len(image.Content)
		}
	}
	blobs, err := storeBlobs(ctx, root, omit)
	if err != nil {
		return err
	}
	for i, image := range omit {
		image.Size, image.Blob, image.Content = int64(len(image.Content)), blobs[i], nil
	}
	return nil
}

// storeBlobs writes each image's content to Git and returns the object names.
func storeBlobs(ctx context.Context, root string, images []*FileImage) ([]string, error) {
	if len(images) == 0 {
		return nil, nil
	}
	dir, err := os.MkdirTemp("", "gormlin-review-blobs-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var names strings.Builder
	for i, image := range images {
		if digest(image.Content) != image.SHA256 {
			return nil, errors.New("review: retained content digest mismatch")
		}
		name := filepath.Join(dir, strconv.Itoa(i))
		if err := os.WriteFile(name, image.Content, 0600); err != nil {
			return nil, err
		}
		names.WriteString(filepath.ToSlash(name) + "\n")
	}
	data, err := gitInvocation(ctx, root, 0, "", []byte(names.String()), "hash-object", "-w", "--no-filters", "--stdin-paths")
	if err != nil {
		return nil, err
	}
	out := strings.Fields(string(data))
	if len(out) != len(images) {
		return nil, errors.New("review: git did not store every file")
	}
	return out, nil
}

// applyIndexImages puts every after image into the private index files.
func applyIndexImages(ctx context.Context, root string, files []FileChange, indexes ...string) error {
	var kept []*FileImage
	for i := range files {
		if after := &files[i].After; after.Exists && after.Blob == "" {
			kept = append(kept, after)
		}
	}
	blobs, err := storeBlobs(ctx, root, kept)
	if err != nil {
		return err
	}
	head, err := gitText(ctx, root, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	// Removals first: a path may become a folder, or a folder a path.
	var removed, added strings.Builder
	next := 0
	for _, file := range files {
		if !file.After.Exists {
			fmt.Fprintf(&removed, "0 %s\t%s\x00", strings.Repeat("0", len(head)), file.Path)
			continue
		}
		blob := file.After.Blob
		if blob == "" {
			blob, next = blobs[next], next+1
		}
		fmt.Fprintf(&added, "%s %s\t%s\x00", file.After.Mode, blob, file.Path)
	}
	for _, index := range indexes {
		if _, err := gitInvocation(ctx, root, 4096, index, []byte(removed.String()+added.String()), "update-index", "-z", "--index-info"); err != nil {
			return err
		}
	}
	return nil
}

package review

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// A change of several hundred files is read with a few git commands for all of
// them, not several per file: starting git is what takes the time.

// gitBatchBytes is how much file content one git command is given or asked for.
const gitBatchBytes = 32 << 20

// gitEntry is one file as a commit or the index records it.
type gitEntry struct{ mode, kind, oid string }

// treeEntries is every file of a commit by path.
func treeEntries(ctx context.Context, root, commit string) (map[string]gitEntry, error) {
	data, err := gitOutput(ctx, root, 0, "ls-tree", "-r", "-z", commit)
	if err != nil {
		return nil, err
	}
	return parseEntries(data, func(fields []string) gitEntry { return gitEntry{fields[0], fields[1], fields[2]} })
}

// indexEntries is every staged file by path. A path with an unresolved merge
// has more than one entry and is kept with kind "conflict".
func indexEntries(ctx context.Context, root string) (map[string]gitEntry, error) {
	data, err := gitOutput(ctx, root, 0, "ls-files", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	return parseEntries(data, func(fields []string) gitEntry {
		if fields[2] != "0" {
			return gitEntry{fields[0], "conflict", fields[1]}
		}
		return gitEntry{fields[0], "blob", fields[1]}
	})
}

func parseEntries(data []byte, entry func(fields []string) gitEntry) (map[string]gitEntry, error) {
	out := map[string]gitEntry{}
	for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\x00"), "\x00") {
		if line == "" {
			continue
		}
		header, path, ok := strings.Cut(line, "\t")
		fields := strings.Fields(header)
		if !ok || len(fields) != 3 {
			return nil, fmt.Errorf("review: unexpected git listing entry %q", line)
		}
		out[path] = entry(fields)
	}
	return out, nil
}

// images reads the files at paths from entries; an absent path is the zero
// image. A file over MaxFileBytes keeps its size and hash, not its content.
func images(ctx context.Context, root string, entries map[string]gitEntry, paths []string) (map[string]FileImage, error) {
	wanted := map[string]FileImage{}
	var oids []string
	for _, path := range paths {
		entry, ok := entries[path]
		if !ok {
			continue
		}
		if entry.kind != "blob" {
			return nil, fmt.Errorf("review: %s is a %s, not one file", path, entry.kind)
		}
		if _, seen := wanted[entry.oid]; !seen {
			wanted[entry.oid] = FileImage{}
			oids = append(oids, entry.oid)
		}
	}
	sizes, err := blobSizes(ctx, root, oids)
	if err != nil {
		return nil, err
	}
	var batch []string
	held := int64(0)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		data, err := gitInvocation(ctx, root, 0, "", []byte(strings.Join(batch, "\n")+"\n"), "cat-file", "--batch")
		if err != nil {
			return err
		}
		for _, oid := range batch {
			_, rest, ok := bytes.Cut(data, []byte("\n"))
			size := int(sizes[oid])
			if !ok || len(rest) < size+1 {
				return errors.New("review: git returned less file content than it announced")
			}
			content := bytes.Clone(rest[:size])
			wanted[oid] = FileImage{SHA256: digest(content), Content: content}
			data = rest[size+1:]
		}
		batch, held = nil, 0
		return nil
	}
	for _, oid := range oids {
		size, ok := sizes[oid]
		if !ok {
			return nil, fmt.Errorf("review: git has no file content %s", oid)
		}
		if size > MaxFileBytes {
			content, err := gitOutput(ctx, root, 0, "cat-file", "blob", oid)
			if err != nil {
				return nil, err
			}
			wanted[oid] = FileImage{SHA256: digest(content), Size: size, Blob: oid}
			continue
		}
		batch, held = append(batch, oid), held+size
		if held >= gitBatchBytes {
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	out := make(map[string]FileImage, len(paths))
	for _, path := range paths {
		if entry, ok := entries[path]; ok {
			image := wanted[entry.oid]
			image.Exists, image.Mode = true, entry.mode
			out[path] = image
		}
	}
	return out, nil
}

// blobSizes is the size of each object git holds; one it does not hold is absent.
func blobSizes(ctx context.Context, root string, oids []string) (map[string]int64, error) {
	out := make(map[string]int64, len(oids))
	if len(oids) == 0 {
		return out, nil
	}
	data, err := gitInvocation(ctx, root, 0, "", []byte(strings.Join(oids, "\n")+"\n"), "cat-file", "--batch-check=%(objectname) %(objectsize)")
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(string(data)) {
		if oid, size, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			if n, err := strconv.ParseInt(size, 10, 64); err == nil {
				out[oid] = n
			}
		}
	}
	return out, nil
}

func committedImages(ctx context.Context, root, commit string, paths []string) (map[string]FileImage, error) {
	entries, err := treeEntries(ctx, root, commit)
	if err != nil {
		return nil, err
	}
	return images(ctx, root, entries, paths)
}

// checkoutImages is the staged and the working file at each path.
func checkoutImages(ctx context.Context, root string, paths []string, config FileSemantics) (staged, working map[string]FileImage, err error) {
	entries, err := indexEntries(ctx, root)
	if err != nil {
		return nil, nil, err
	}
	if staged, err = images(ctx, root, entries, paths); err != nil {
		return nil, nil, err
	}
	working = make(map[string]FileImage, len(paths))
	for _, path := range paths {
		image, err := workingImageContext(ctx, root, path)
		if err != nil {
			return nil, nil, err
		}
		working[path] = withIndexMode(image, staged[path], config)
	}
	return staged, working, nil
}

// size is the file's size whether or not its content was kept.
func (i FileImage) size() int64 { return max(i.Size, int64(len(i.Content))) }

// Bytes is the file's content, from Git when the snapshot does not keep it.
func (i FileImage) Bytes(ctx context.Context, repository string) ([]byte, error) {
	content := i.Content
	if content == nil && i.Blob != "" {
		var err error
		if content, err = gitOutput(ctx, repository, 0, "cat-file", "blob", i.Blob); err != nil {
			return nil, err
		}
	}
	if digest(content) != i.SHA256 {
		return nil, errors.New("review: captured file digest mismatch")
	}
	return content, nil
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

func filePathsOf(files []FileChange) []string {
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = file.Path
	}
	return paths
}

package jobfiles

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
)

// legacyPerIDExts are the files besides the envelope that belong to one job id.
var legacyPerIDExts = append(append([]string(nil), Sidecars...), ArchiveStampExt, restoreStampExt)

// readWorkers reads envelope headers in parallel (reads do not contend the way renames in one folder do).
const readWorkers = 8

// flatFile is one file of one job id in a folder being migrated.
type flatFile struct {
	folder   string // data-root-relative folder it is in now
	name     string // file name
	id, ext  string // ext "" for the envelope
	archived bool   // whether it is on the archive side
	size     int64
}

func flatRel(f flatFile) string { return f.folder + "/" + f.name }

func errTargetExists(to string) error { return fmt.Errorf("%s already exists; both copies kept", to) }

// listFlat names every job file still directly in jobs/ or jobs/archive/ (not in a kind folder).
func listFlat(s *Store) ([]flatFile, error) {
	active, err := listFolderFiles(s, Folder, false)
	if err != nil {
		return nil, err
	}
	archived, err := listFolderFiles(s, ArchiveFolder, true)
	if err != nil {
		return nil, err
	}
	return append(active, archived...), nil
}

// listFolderFiles names the job files (envelopes, sidecars, stamps) directly in folder.
func listFolderFiles(s *Store, folder string, archived bool) ([]flatFile, error) {
	abs, err := s.files.Path(folder)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(abs)
	if IsMissing(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", folder, err)
	}
	var out []flatFile
	for _, entry := range entries {
		if f, ok := flatEntry(folder, entry, archived); ok {
			out = append(out, f)
		}
	}
	return out, nil
}

func flatEntry(folder string, entry os.DirEntry, archived bool) (flatFile, bool) {
	name := entry.Name()
	if strings.HasPrefix(name, ".") {
		return flatFile{}, false // a writer's temp file
	}
	f := flatFile{folder: folder, name: name, archived: archived}
	if id, ok := strings.CutSuffix(name, ".json"); ok && !entry.IsDir() {
		f.id = id
	} else {
		for _, ext := range legacyPerIDExts {
			if id, ok := strings.CutSuffix(name, ext); ok && (ext == CommandActionsExt || !entry.IsDir()) {
				f.id, f.ext = id, ext
				break
			}
		}
	}
	if f.id == "" || !validID.MatchString(f.id) {
		return flatFile{}, false // a kind folder, archive/, or a file that is not a job's
	}
	if info, err := entry.Info(); err == nil && !entry.IsDir() {
		f.size = info.Size()
	}
	return f, true
}

// readFlatKinds reads the kind of every envelope in flat, in parallel: id -> kind, "" for one that cannot be read.
func (s *Store) readFlatKinds(flat []flatFile) map[string]string {
	var envelopes []flatFile
	for _, f := range flat {
		if f.ext == "" {
			envelopes = append(envelopes, f)
		}
	}
	kinds := make([]string, len(envelopes))
	causes := make([]error, len(envelopes))
	next := make(chan int)
	var wg sync.WaitGroup
	for w := 0; w < readWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				kinds[i], causes[i] = s.readFlatKind(envelopes[i])
			}
		}()
	}
	for i := range envelopes {
		next <- i
	}
	close(next)
	wg.Wait()
	kindOf := make(map[string]string, len(envelopes))
	for i, f := range envelopes {
		if causes[i] != nil {
			s.log.Warn("jobs layout migration could not read a job's kind", "module", "jobs", "file", flatRel(f), "cause", causes[i].Error(),
				"effect", "the file is left where it is")
		}
		if prior, seen := kindOf[f.id]; !seen || prior == "" {
			kindOf[f.id] = kinds[i]
		}
	}
	return kindOf
}

// readFolderKinds adds the kinds of the envelopes in one folder (a folder an interrupted pass moved whole).
func (s *Store) readFolderKinds(folder string, kindOf map[string]string) {
	files, err := listFolderFiles(s, folder, homeArchived(folder))
	if err != nil {
		s.log.Warn("jobs layout migration could not list a moved folder", "module", "jobs", "folder", folder, "cause", err.Error())
		return
	}
	for id, kind := range s.readFlatKinds(files) {
		if kindOf[id] == "" {
			kindOf[id] = kind
		}
	}
}

// readFlatKind reads the envelope header of one file (its first 16 KB), and the whole file only when the header
// does not hold the kind.
func (s *Store) readFlatKind(f flatFile) (string, error) {
	abs, err := s.files.Path(flatRel(f))
	if err != nil {
		return "", err
	}
	file, err := openExactEnvelope(abs)
	if err != nil {
		return "", err
	}
	defer file.Close()
	prefix := make([]byte, headerRead)
	n, err := io.ReadFull(file, prefix)
	if err != nil && err != io.EOF && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	header, hErr := readEnvelopeHeader(bytes.NewReader(prefix[:n]))
	if hErr != nil || header.Kind == "" {
		rest, readErr := io.ReadAll(file)
		if readErr != nil {
			return "", readErr
		}
		header, hErr = readEnvelopeHeader(bytes.NewReader(append(prefix[:n], rest...)))
	}
	if hErr != nil {
		return "", hErr
	}
	if header.ID != f.id || header.Kind == "" {
		return "", fmt.Errorf("envelope names job %q kind %q, not this file's job", header.ID, header.Kind)
	}
	if err := checkKind(header.Kind); err != nil {
		return "", err
	}
	return header.Kind, nil
}

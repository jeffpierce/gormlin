// Command importdiscord copies pre-journal Discord records into the inbox
// owner's per-conversation files. Run on the stopped installation once when
// upgrading a profile that used Discord. No application path invokes it.
package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: importdiscord <offline profile's transcripts directory>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "importdiscord:", err)
		os.Exit(1)
	}
}

func run(root string) error {
	root = filepath.Clean(root)
	archived := filepath.Join(root, "archive")
	journal := filepath.Join(root, "discord")
	files, updated, added := 0, 0, 0
	// The active copy wins across an interrupted move. Never descend into
	// the output, temporary expansions or a second copy of a transcript.
	seen := make(map[string]bool)
	visit := func(dir string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !entry.Type().IsRegular() {
				continue
			}
			name := strings.TrimSuffix(entry.Name(), ".gz")
			encoded, ok := strings.CutPrefix(name, "gen-")
			if !ok || !strings.HasSuffix(name, ".jsonl") || seen[name] {
				continue
			}
			id, err := hex.DecodeString(strings.TrimSuffix(encoded, ".jsonl"))
			if err != nil || len(id) == 0 {
				continue
			}
			seen[name] = true
			files++
			path := filepath.Join(dir, entry.Name())
			n, err := convert(path, filepath.Join(journal, name))
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			if n > 0 {
				updated++
				added += n
			}
		}
		return nil
	}
	if err := visit(root); err != nil {
		return err
	}
	dirs, err := os.ReadDir(archived)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := visit(archived); err != nil {
			return err
		}
		for _, dir := range dirs {
			if dir.IsDir() && jobfiles.IsArchiveMonth(dir.Name()) {
				if err := visit(filepath.Join(archived, dir.Name())); err != nil {
					return err
				}
			}
		}
	}
	fmt.Printf("Discord upgrade complete. Transcripts visited %d, journals updated %d, records imported %d.\n", files, updated, added)
	return nil
}

// Old fact lines contain the journal's entry_id, at, fact and value fields.
// Keep those bytes intact. Only the additional transcript fields are ignored
// by the journal reader. The journal may already have newer records.
func convert(path, dst string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	var input io.Reader = file
	if strings.HasSuffix(path, ".gz") {
		gz, err := gzip.NewReader(file)
		if err != nil {
			return 0, err
		}
		defer gz.Close()
		input = gz
	}
	var temp *os.File
	defer func() {
		if temp != nil {
			_ = temp.Close()
			_ = os.Remove(temp.Name())
		}
	}()
	ids := make(map[string]bool)
	err = eachLine(input, func(raw []byte) error {
		// Message bodies and tool results can be large. Ignore them without
		// unmarshalling them or interpreting quoted JSON as a routing record.
		if !bytes.Contains(raw, []byte(`"discord_`)) {
			return nil
		}
		var row struct {
			Kind string `json:"kind"`
			ID   string `json:"entry_id"`
			Fact string `json:"fact"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return err
		}
		if row.Kind != "fact" || !strings.HasPrefix(row.Fact, "discord_") {
			return nil
		}
		if row.ID == "" {
			return fmt.Errorf("Discord fact %q has no entry_id", row.Fact)
		}
		if ids[row.ID] {
			return nil
		}
		if temp == nil {
			if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
				return err
			}
			temp, err = os.CreateTemp(filepath.Dir(dst), ".import-*.tmp")
			if err != nil {
				return err
			}
		}
		ids[row.ID] = true
		_, err := temp.Write(raw)
		return err
	})
	if err != nil || temp == nil {
		return 0, err
	}
	if err := appendCurrent(temp, dst, ids); err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err := temp.Sync(); err != nil {
		return 0, err
	}
	if err := temp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(temp.Name(), dst); err != nil {
		return 0, err
	}
	temp = nil
	return len(ids), nil
}

// Keep newer records in file order. Remove already imported IDs from the
// new count so repeating the conversion leaves the journal untouched.
func appendCurrent(out *os.File, path string, prior map[string]bool) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	return eachLine(file, func(raw []byte) error {
		var row struct {
			ID string `json:"entry_id"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return err
		}
		if row.ID == "" {
			return fmt.Errorf("journal record in %s has no entry_id", path)
		}
		if prior[row.ID] {
			delete(prior, row.ID)
			return nil
		}
		_, err := out.Write(raw)
		return err
	})
}

func eachLine(r io.Reader, visit func([]byte) error) error {
	const maxLine = 64 << 20
	scanner := bufio.NewReaderSize(r, 128<<10)
	var line []byte
	for {
		piece, err := scanner.ReadSlice('\n')
		if len(line)+len(piece) > maxLine {
			return fmt.Errorf("line exceeds %d-byte migration limit", maxLine)
		}
		if err == bufio.ErrBufferFull {
			line = append(line, piece...)
			continue
		}
		if errors.Is(err, io.EOF) {
			if len(line)+len(piece) > 0 {
				return fmt.Errorf("unfinished final line: %w", io.ErrUnexpectedEOF)
			}
			return nil
		}
		if err != nil {
			return err
		}
		if len(line) > 0 {
			piece = append(line, piece...)
			line = nil
		}
		if err := visit(piece); err != nil {
			return err
		}
	}
}

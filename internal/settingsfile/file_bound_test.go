package settingsfile

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// boundTestLimit stands in for filestore.MaxFileBytes so the test reaches the bound with a small settings.json.
const boundTestLimit = 4 << 10

// settings.json (settingsfile.go WriteSections, read by Read and by the next write's readAll). A document of
// exactly the old accepted maximum is refused at write with its on-disk size, and settings stay as they were; or
// it is written and both Read and the next Write still work. One byte under, the file is exactly the bound and reads.
func TestSettingsWriteNeverLeavesAFileItsReaderRefuses(t *testing.T) {
	t.Cleanup(filestore.SetFileBoundForTest(boundTestLimit))
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	f := New(files, nil)
	if err := f.Write("keep", "kept"); err != nil {
		t.Fatal(err)
	}
	// The pad section's string grows the file byte for byte (ASCII, no escaping).
	padTo := func(want int) string {
		doc := func(pad string) []byte {
			raw, _ := json.Marshal(pad)
			data, _ := json.MarshalIndent(sections{"keep": json.RawMessage(`"kept"`), "pad": raw}, "", "  ")
			return data
		}
		pad := strings.Repeat("x", want-len(doc("")))
		if len(doc(pad)) != want {
			t.Fatalf("padded settings are %d bytes, want %d", len(doc(pad)), want)
		}
		return pad
	}

	err = f.Write("pad", padTo(boundTestLimit))
	var bound *filestore.FileBoundError
	if errors.As(err, &bound) {
		if bound.Bytes != boundTestLimit+1 || bound.Bound != boundTestLimit || bound.File != Path {
			t.Fatalf("refusal names %+v", *bound)
		}
	} else if err != nil {
		t.Fatal(err)
	}
	var kept string
	if found, err := f.Read("keep", &kept); err != nil || !found || kept != "kept" {
		t.Fatalf("after a settings write of exactly the old accepted maximum (%d bytes), settings do not read: %v", boundTestLimit, err)
	}

	if err := f.Write("pad", padTo(boundTestLimit-1)); err != nil {
		t.Fatalf("settings whose file is exactly the bound were refused: %v", err)
	}
	var pad string
	if found, err := f.Read("pad", &pad); err != nil || !found || len(pad) == 0 {
		t.Fatalf("settings of exactly the bound do not read back: %v", err)
	}
	if err := f.Write("keep", "next"); err != nil {
		t.Fatalf("the next write after a file of exactly the bound fails: %v", err)
	}
}

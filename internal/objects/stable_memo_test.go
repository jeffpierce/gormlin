package objects

import (
	"context"
	"os"
	"testing"
)

// Page reads reuse the scan, not the stability check. A failed first scan
// must not grant the next reader a cache hit.
func TestStableMemoReusesOnlySuccessfulVerification(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "attachment")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	memo := stableMemo{byPath: make(map[string]*stableScan)}
	scans, hits := 0, 0
	scan := func() error {
		scans++
		if scans == 1 {
			return context.Canceled
		}
		return nil
	}
	check := func() error { hits++; return nil }
	for i := 0; i < 4; i++ {
		err := memo.verify(context.Background(), f.Name(), info, scan, check)
		if i == 0 && err != context.Canceled || i != 0 && err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
	}
	if scans != 2 || hits != 2 {
		t.Fatalf("scans=%d hits=%d, want 2 each", scans, hits)
	}
}

//go:build windows

package subscriptioncomparison

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/usagelog"
	"golang.org/x/sys/windows"
)

func TestLockedChargeIsRefusedThenRetryWritesOneLine(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	usage := usagelog.New(files, nil)
	homeSet := &homes.Homes{Usage: usage}
	store := NewStore(homeSet, stubUsage{}, stubValuer{})
	scope := seam.SubscriptionPeriodScope{AccountID: "acct", VendorID: seam.ProviderVendorOpenAI,
		PeriodStart: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), PeriodEnd: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)}
	path, err := files.Path(usagelog.Path(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	request := seam.SubscriptionChargeRecordRequest{SubscriptionPeriodScope: scope, CommandID: "charge", Amount: "20", Currency: "USD", EvidenceSource: "receipt"}
	if _, err := store.RecordCharge(context.Background(), request); err == nil {
		t.Fatal("locked charge was reported saved")
	} else {
		var refusal *UsageLogRefusalError
		if !errors.As(err, &refusal) || !strings.Contains(refusal.OperatorMessage(), "in use by another program") {
			t.Fatalf("locked charge message=%v", err)
		}
	}
	if len(store.evidence) != 0 {
		t.Fatalf("refused charge entered memory: %d", len(store.evidence))
	}
	_ = windows.CloseHandle(h)
	if _, err := store.RecordCharge(context.Background(), request); err != nil {
		t.Fatalf("retry after unlock: %v", err)
	}
	count := 0
	if err := files.ReadJSONL(usagelog.Path(time.Now()), func([]byte) error { count++; return nil }); err != nil {
		t.Fatal(err)
	}
	if count != 1 || len(store.evidence) != 1 {
		t.Fatalf("file lines=%d evidence=%d, want 1 each", count, len(store.evidence))
	}
}

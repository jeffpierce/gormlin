//go:build windows

package credentialauthority

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"golang.org/x/sys/windows"
)

func TestLegacyWindowsMaterialRecoversToCurrentFormat(t *testing.T) {
	ctx := context.Background()
	db, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "material.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	db.UseHomes(h)
	const source, account, provider, route, value = "source", "account", "openai", "route", "test-key"
	store := NewProtectedMaterialStore(db)
	if err := store.PutAPIKey(ctx, source, account, provider, route, []byte(value)); err != nil {
		t.Fatal(err)
	}
	payload, err := encodeMaterial(source, account, provider, route, []byte(value))
	if err != nil {
		t.Fatal(err)
	}
	defer zeroMaterial(payload)
	in := windows.DataBlob{Size: uint32(len(payload)), Data: &payload[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		t.Fatal(err)
	}
	legacy := append([]byte(nil), unsafe.Slice(out.Data, out.Size)...)
	if _, err := windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data))); err != nil {
		t.Fatal(err)
	}
	defer zeroMaterial(legacy)
	if err := store.materialMutate("test", func(rows []materialRow) ([]materialRow, error) {
		for i := range rows {
			if rows[i].SourceID == source {
				rows[i].Blob = legacy
			}
		}
		return rows, nil
	}); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 2; attempt++ {
		read, err := store.ReadAPIKey(ctx, source, account, provider, route)
		if err != nil {
			t.Fatal(err)
		}
		if string(read) != value {
			t.Fatal("recovered key differs")
		}
		zeroMaterial(read)
	}
	row, _, err := store.materialRead(source)
	if err != nil {
		t.Fatal(err)
	}
	stored := row.Blob
	if !bytes.Equal(stored, payload) {
		t.Fatal("legacy blob was not replaced with the current format")
	}
	zeroMaterial(stored)
}

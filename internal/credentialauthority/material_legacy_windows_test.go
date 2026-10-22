//go:build windows

package credentialauthority

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"
	"unsafe"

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
	schema, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := schema.Exec(ctx, `CREATE TABLE credential_protected_material (
		source_id TEXT PRIMARY KEY, account_id TEXT NOT NULL, provider_id TEXT NOT NULL,
		route_type_id TEXT NOT NULL, protected_blob BLOB NOT NULL, revision INTEGER NOT NULL,
		created_at TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
		schema.Rollback()
		t.Fatal(err)
	}
	if err := schema.Commit(); err != nil {
		t.Fatal(err)
	}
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
	tx, err := db.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE credential_protected_material SET protected_blob=? WHERE source_id=?`, legacy, source); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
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
	readTx, err := db.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var stored []byte
	err = readTx.QueryRow(ctx, `SELECT protected_blob FROM credential_protected_material WHERE source_id=?`, source).Scan(&stored)
	readTx.Close()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, payload) {
		t.Fatal("legacy blob was not replaced with the current format")
	}
	zeroMaterial(stored)
}

package palace

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func denyDetachedFixtureNetwork(t *testing.T) {
	t.Helper()
	deny := &detachedMemoryDenyHTTP{}
	oldTransport, oldClient := http.DefaultTransport, http.DefaultClient
	http.DefaultTransport, http.DefaultClient = deny, &http.Client{Transport: deny}
	t.Cleanup(func() {
		http.DefaultTransport, http.DefaultClient = oldTransport, oldClient
		if attempts := deny.attempts.Load(); attempts != 0 {
			t.Errorf("fixture attempted %d denied default HTTP requests", attempts)
		}
	})
}

type detachedNamedSlice []string
type detachedOpaque struct{ hidden []string }

func TestDetachMetadataPreservesTypesNilAndCycles(t *testing.T) {
	denyDetachedFixtureNetwork(t)
	var nilBytes []byte
	root := map[string]interface{}{"bytes": []byte{1, 2}, "nil": nilBytes,
		"nested": map[string]interface{}{"names": detachedNamedSlice{"one", "two"}},
		"items":  []interface{}{[]int{3, 4}, map[string]int{"n": 5}}}
	root["self"] = root
	slice := make([]interface{}, 1)
	slice[0] = slice
	root["cycle"] = slice

	copy, err := detachMetadata(root)
	if err != nil {
		t.Fatal(err)
	}
	copy["bytes"].([]byte)[0] = 9
	copy["nested"].(map[string]interface{})["names"].(detachedNamedSlice)[0] = "changed"
	copy["items"].([]interface{})[0].([]int)[0] = 9
	copy["items"].([]interface{})[1].(map[string]int)["n"] = 9
	copy["self"].(map[string]interface{})["new"] = true
	if root["bytes"].([]byte)[0] != 1 || root["nested"].(map[string]interface{})["names"].(detachedNamedSlice)[0] != "one" ||
		root["items"].([]interface{})[0].([]int)[0] != 3 || root["items"].([]interface{})[1].(map[string]int)["n"] != 5 {
		t.Fatal("mutating detached nested metadata changed the input")
	}
	if _, changed := root["new"]; changed || copy["new"] != true {
		t.Fatal("map cycle was not detached and preserved")
	}
	clonedSlice := copy["cycle"].([]interface{})
	if reflect.ValueOf(clonedSlice).Pointer() != reflect.ValueOf(clonedSlice[0].([]interface{})).Pointer() ||
		reflect.ValueOf(clonedSlice).Pointer() == reflect.ValueOf(slice).Pointer() {
		t.Fatal("slice cycle was not detached and preserved")
	}
	if value, ok := copy["nil"].([]byte); !ok || value != nil {
		t.Fatalf("typed nil changed: %#v", copy["nil"])
	}
	if copied, err := detachMetadata(nil); err != nil || copied != nil {
		t.Fatalf("nil metadata changed: %#v, %v", copied, err)
	}
}

func TestDetachMetadataRefusesUnsupportedWithoutPartialCopy(t *testing.T) {
	denyDetachedFixtureNetwork(t)
	key := 7
	for _, value := range []interface{}{
		make(chan int), func() {}, detachedOpaque{hidden: []string{"private"}}, map[*int]string{&key: "pointer key"},
	} {
		input := map[string]interface{}{"supported": []byte{1, 2}, "unsupported": value}
		copy, err := detachMetadata(input)
		if copy != nil || !errors.Is(err, errMetadataDetachUnsupported) {
			t.Fatalf("unsupported %T returned partial copy %#v, error %v", value, copy, err)
		}
		if !bytes.Equal(input["supported"].([]byte), []byte{1, 2}) {
			t.Fatal("refusal changed input")
		}
	}
}

func TestDetachedCrosslinkRowsAndQuarantineDoNotMutateStore(t *testing.T) {
	denyDetachedFixtureNetwork(t)
	ctx, dir := context.Background(), t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.crosslinks.edges = []*CrossDBEdge{{ID: 1, SourceDB: "main", SourceID: 1, TargetDB: "other", TargetID: 2,
		RelationType: "unknown-legacy", Class: EdgeClassUnclassified, AuthoredBy: &seam.WriterStamp{Principal: "original"},
		Metadata: map[string]interface{}{"bytes": []byte{1, 2}, "names": []string{"original"}}}}
	store.crosslinks.nextID = 2
	saveErr := store.saveCatalogLocked()
	store.mu.Unlock()
	if saveErr != nil {
		t.Fatal(saveErr)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	path := filepath.Join(dir, "_gormlin-meta.gob")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rows, revision, err := store.CrosslinkRows(ctx)
	if err != nil || len(rows) != 1 || rows[0].AuthoredBy == nil {
		t.Fatalf("CrosslinkRows = %+v, %v", rows, err)
	}
	rows[0].AuthoredBy.Principal = "changed"
	rows[0].Metadata["bytes"].([]byte)[0] = 9
	rows[0].Metadata["names"].([]string)[0] = "changed"
	report, err := store.LegacyCrosslinkImport()
	if err != nil || report == nil || len(report.Quarantine) != 1 {
		t.Fatalf("LegacyCrosslinkImport = %+v, %v", report, err)
	}
	report.Quarantine[0].Row.Metadata["bytes"].([]byte)[0] = 8
	report.Quarantine[0].Row.Metadata["new"] = "changed"
	again, nextRevision, err := store.CrosslinkRows(ctx)
	if err != nil || nextRevision != revision || again[0].AuthoredBy.Principal != "original" ||
		!bytes.Equal(again[0].Metadata["bytes"].([]byte), []byte{1, 2}) || again[0].Metadata["names"].([]string)[0] != "original" {
		t.Fatalf("stored crosslink changed: %+v, revision %d, error %v", again, nextRevision, err)
	}
	againReport, err := store.LegacyCrosslinkImport()
	if err != nil || !bytes.Equal(againReport.Quarantine[0].Row.Metadata["bytes"].([]byte), []byte{1, 2}) {
		t.Fatalf("stored quarantine changed: %+v, %v", againReport, err)
	}
	if _, exists := againReport.Quarantine[0].Row.Metadata["new"]; exists {
		t.Fatal("quarantine map was shared")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("catalog changed without a mutation: %v", err)
	}
}

func TestUnsupportedMetadataRefusesAtCopyBoundaries(t *testing.T) {
	denyDetachedFixtureNetwork(t)
	ctx, dir := context.Background(), t.TempDir()
	store, err := Open(ctx, dir, "main", slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	path := filepath.Join(dir, "_gormlin-meta.gob")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string]interface{}{"channel": make(chan int)}
	store.mu.Lock()
	store.crosslinks.edges = []*CrossDBEdge{{ID: 1, SourceDB: "main", SourceID: 1, TargetDB: "other", TargetID: 2,
		RelationType: RelationRelatesTo, Class: EdgeClassSemantic, Metadata: bad}}
	store.crosslinks.imported = &CrosslinkImportReport{Quarantine: []AmbiguousLegacyRow{{Row: LegacyGraphRow{Metadata: bad}}}}
	store.mu.Unlock()
	if rows, _, err := store.CrosslinkRows(ctx); err == nil || rows != nil {
		t.Fatalf("unsupported row returned a successful/partial copy: %+v, %v", rows, err)
	}
	if report, err := store.LegacyCrosslinkImport(); err == nil || report != nil {
		t.Fatalf("unsupported report returned a successful/partial copy: %+v, %v", report, err)
	}
	if _, ambiguity, err := ClassifyLegacyRowClass(LegacyGraphRow{RelationType: "unknown-legacy", Metadata: bad}); err == nil || ambiguity != nil {
		t.Fatalf("unsupported classifier result returned a partial report: %+v, %v", ambiguity, err)
	}
	_, err = store.MutateCrosslink(ctx, seam.PalaceCrosslinkMutation{CommandID: "unsupported-copy", Action: "unlink",
		SourceDB: "main", SourceID: 1, TargetDB: "other", TargetID: 2, RelationType: RelationRelatesTo, Class: int(EdgeClassSemantic)})
	if err == nil {
		t.Fatal("mutation with unsupported stored metadata did not refuse")
	}
	store.mu.RLock()
	rowCount, revision := len(store.crosslinks.edges), store.crosslinks.revision
	store.mu.RUnlock()
	after, readErr := os.ReadFile(path)
	if readErr != nil || rowCount != 1 || revision != 0 || !bytes.Equal(before, after) {
		t.Fatalf("refusal changed stored state: rows=%d revision=%d readErr=%v", rowCount, revision, readErr)
	}
}

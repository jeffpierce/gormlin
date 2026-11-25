package bridge

import (
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A caller still sending a field the host removed (expected_revision) is named,
// nested stale keys carry their path, and known keys in any case are not.
func TestUnknownConfigApplyFieldsNamed(t *testing.T) {
	payload := []byte(`{"command_id":"c","expected_revision":7,"Patch":{"general":{"person_name":"Jeff","bogus":1},"debug_modules":["bridge"]}}`)
	got := unknownJSONFields(payload, reflect.TypeOf(seam.ConfigApplyCommand{}))
	want := []string{"Patch.general.bogus", "expected_revision"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("unknown fields = %v, want %v", got, want)
	}
	if got := unknownJSONFields([]byte(`{"command_id":"c","patch":{"general":{"person_name":"Jeff"}}}`), reflect.TypeOf(seam.ConfigApplyCommand{})); len(got) != 0 {
		t.Fatalf("current wire reported unknown fields %v", got)
	}
}

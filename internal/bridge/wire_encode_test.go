package bridge

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOutboundWireEncodesNilSlicesAsArrays(t *testing.T) {
	view := seam.AlertsView{Revision: 3, AsOf: "now", Completeness: "complete"}
	if raw, _ := json.Marshal(view); !strings.Contains(string(raw), `"events":null`) {
		t.Fatalf("precondition: plain encoding should show null, got %s", raw)
	}
	_, payload := OutboundWire(KindReply, seam.SchemaAlertsRead, "c1", view)
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"preferences":[]`, `"channels":[]`, `"events":[]`, `"ceilings":[]`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("missing %s in %s", want, raw)
		}
	}
	if strings.Contains(string(raw), "null") {
		t.Errorf("reply still carries null: %s", raw)
	}
	if view.Events != nil {
		t.Error("caller's value was mutated")
	}
}

func TestNormalizeWireNestedAndSelfEncoding(t *testing.T) {
	type inner struct {
		Tags  []string          `json:"tags"`
		Extra map[string]string `json:"extra"`
		Skip  []string          `json:"skip,omitempty"`
		At    time.Time         `json:"at"`
		Raw   json.RawMessage   `json:"raw"`
	}
	type outer struct {
		Items []inner  `json:"items"`
		Ptr   *inner   `json:"ptr"`
		Nil   *inner   `json:"nil"`
		Any   any      `json:"any"`
		Plain []string `json:"plain"`
	}
	in := outer{Items: []inner{{At: time.Unix(0, 0).UTC()}}, Ptr: &inner{}, Any: []int(nil)}
	raw, err := json.Marshal(NormalizeWire(in))
	if err != nil {
		t.Fatal(err)
	}
	got := string(raw)
	for _, want := range []string{`"tags":[]`, `"extra":{}`, `"plain":[]`, `"nil":null`, `"any":[]`, `"at":"1970-01-01T00:00:00Z"`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	if strings.Contains(got, `"skip"`) {
		t.Errorf("omitempty field reappeared: %s", got)
	}
}

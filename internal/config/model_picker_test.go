package config

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func pickerConfig() Config {
	c := Defaults()
	c.Providers = &ProviderState{Desired: providerconfig.Desired{Accounts: []providerconfig.Account{{ID: "acct-1"}}}}
	return c
}

func pickerApply(t *testing.T, c Config, prefs seam.ModelPickerPrefs) (Config, error) {
	t.Helper()
	if err := validateModelPickerPatch(c, prefs); err != nil {
		return Config{}, err
	}
	c.ModelPicker = cloneModelPicker(&prefs)
	return c, nil
}

// Pins and recents are accepted only for known accounts, are bounded, and
// survive the durable JSON round trip; a removed account's entries vanish from
// the view instead of breaking the configuration.
func TestModelPickerPatchValidatesBoundsAndRoundTrips(t *testing.T) {
	ref := func(a, m string) seam.ModelPickerRef { return seam.ModelPickerRef{AccountID: a, ModelID: m} }
	got, err := pickerApply(t, pickerConfig(), seam.ModelPickerPrefs{Pinned: []seam.ModelPickerRef{ref("acct-1", "meta/llama")}, Recent: []seam.ModelPickerRef{ref("acct-1", "openrouter/auto")}})
	if err != nil {
		t.Fatalf("valid picker patch refused: %v", err)
	}
	raw, err := json.Marshal(got)
	if err != nil || !strings.Contains(string(raw), `"model_picker"`) {
		t.Fatalf("picker prefs did not reach the durable shape: %v %s", err, raw)
	}
	var back Config
	if err := json.Unmarshal(raw, &back); err != nil || len(back.ModelPicker.Pinned) != 1 {
		t.Fatalf("round trip lost the pins: %v %+v", err, back.ModelPicker)
	}

	if _, err := pickerApply(t, pickerConfig(), seam.ModelPickerPrefs{Pinned: []seam.ModelPickerRef{ref("acct-gone", "x")}}); err == nil {
		t.Fatal("a pin on an unknown account was accepted")
	}
	if _, err := pickerApply(t, pickerConfig(), seam.ModelPickerPrefs{Pinned: []seam.ModelPickerRef{ref("acct-1", "x"), ref("acct-1", "x")}}); err == nil {
		t.Fatal("a duplicate pin was accepted")
	}
	if _, err := pickerApply(t, pickerConfig(), seam.ModelPickerPrefs{Pinned: []seam.ModelPickerRef{ref("acct-1", "")}}); err == nil {
		t.Fatal("an empty model id was accepted")
	}
	var recents []seam.ModelPickerRef
	for i := 0; i <= seam.MaxRecentModels; i++ {
		recents = append(recents, ref("acct-1", string(rune('a'+i))))
	}
	if _, err := pickerApply(t, pickerConfig(), seam.ModelPickerPrefs{Recent: recents}); err == nil {
		t.Fatal("more than 20 recents were accepted")
	}

	gone := got
	gone.Providers = &ProviderState{}
	if view := modelPickerView(gone); len(view.Pinned) != 0 || len(view.Recent) != 0 {
		t.Fatalf("entries for a removed account were still shown: %+v", view)
	}
}

// With no provider graph at all, no account is known and the patch is refused
// through the real apply path.
func TestModelPickerPatchThroughApplyRefusesUnknownAccount(t *testing.T) {
	prefs := seam.ModelPickerPrefs{Pinned: []seam.ModelPickerRef{{AccountID: "acct-1", ModelID: "m"}}}
	if _, err := applyPatch(Defaults(), seam.ConfigApplyCommand{Source: "gui", Patch: seam.ConfigPatch{ModelPicker: &prefs}}); err == nil {
		t.Fatal("apply accepted a pin for an account that does not exist")
	}
}

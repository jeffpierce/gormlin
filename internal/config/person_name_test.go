package config

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The rule takes a name in any script and refuses what is not a name, and its
// refusal never repeats the value (refusals are logged).
func TestPersonNameRuleTakesAnyScriptAndRefusesTheRest(t *testing.T) {
	for _, name := range []string{"", "Sam", "Zoë", "Zoë", "李雷", "Mary-Jane O'Neil", "D’Arcy", "Саша", "سارة", "अनु", "さくら", "Ngũgĩ",
		strings.Repeat("a", PersonNameMaxChars), strings.Repeat("李", PersonNameMaxChars)} {
		if err := validatePersonName(name); err != nil {
			t.Errorf("validatePersonName(%q) = %v, want accepted", name, err)
		}
	}
	for _, name := range []string{"Sam2", "Sam!", "<b>Sam</b>", "Sam\u0007", "Sam\nLee", "Sam\tLee", " Sam", "Sam ", "'-", "-",
		strings.Repeat("a", PersonNameMaxChars+1), "Sam​", "Sam 🙂"} {
		err := validatePersonName(name)
		if err == nil {
			t.Errorf("validatePersonName(%q) accepted, want refused", name)
			continue
		}
		var field *FieldError
		if fe, ok := err.(*FieldError); ok {
			field = fe
		}
		if field == nil || field.Field != "PersonName" || strings.Contains(err.Error(), name) {
			t.Errorf("validatePersonName(%q) error = %v, want a PersonName field error without the value", name, err)
		}
	}
}

// A General patch stores the trimmed name, an empty string clears it, and an
// invalid name leaves no new snapshot.
func TestPersonNamePatchSetsTrimsAndClears(t *testing.T) {
	apply := func(base Config, name string) (Config, error) {
		return applyPatch(base, seam.ConfigApplyCommand{Source: "test", Patch: seam.ConfigPatch{General: &seam.GeneralPatch{PersonName: &name}}})
	}
	set, err := apply(Defaults(), "  Zoë  ")
	if err != nil || set.PersonName != "Zoë" || generalSettings(set).PersonName != "Zoë" {
		t.Fatalf("set = %q (view %q), %v; want Zoë", set.PersonName, generalSettings(set).PersonName, err)
	}
	cleared, err := apply(set, "   ")
	if err != nil || cleared.PersonName != "" {
		t.Fatalf("cleared = %q, %v; want empty", cleared.PersonName, err)
	}
	if _, err := apply(set, "Zoë 2"); err == nil || strings.Contains(err.Error(), "Zoë") {
		t.Fatalf("invalid patch error = %v, want refused without the value", err)
	}
}

// A profile saved before the field existed reads with no name and stays valid:
// nothing about an existing profile changes until the person fills it in.
func TestSavedProfileWithoutPersonNameReadsUnset(t *testing.T) {
	raw, err := json.Marshal(Defaults())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte("PersonName")) {
		t.Fatalf("an unset name is written to the snapshot: %s", raw)
	}
	var saved Config
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatal(err)
	}
	validated, err := validateSnapshot(saved)
	if err != nil || validated.PersonName != "" {
		t.Fatalf("legacy snapshot = %q, %v; want unset and valid", validated.PersonName, err)
	}
}

// gormlin.json's personName key is the watched-file door into the same value,
// and the boot receipt reports only that a name is set and its length.
func TestPersonNameFileKeyAppliesAndReceiptOmitsTheName(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "gormlin.json"), []byte(`{"personName":" 李雷 "}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	cfg, sources, err := SeedWithOptions(Flags{DataRoot: root}, InitialSeedOptions{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PersonName != "李雷" {
		t.Fatalf("seeded name = %q, want 李雷", cfg.PersonName)
	}
	found := false
	for _, source := range sources {
		if source.Field == "PersonName" {
			found = source.From == "file" && source.Value == "set=true chars=2"
		}
	}
	if !found {
		t.Fatalf("PersonName receipt missing or wrong: %+v", sources)
	}
	if out := logs.String(); strings.Contains(out, "李雷") || strings.Contains(out, `李`) {
		t.Fatalf("the name reached the log: %s", out)
	}
}

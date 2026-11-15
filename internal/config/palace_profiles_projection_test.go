package config

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPalaceProfileBindingReplacementKeepsOnlyCurrentOwner(t *testing.T) {
	base := []seam.PalaceProfile{{Name: "stored-copy"}}
	first := []seam.PalaceProfile{{Name: "native-one"}}
	second := []seam.PalaceProfile{{Name: "native-two"}}
	authority := NewAuthority(Config{PalaceProfiles: base}, nil)
	bind := func(value []seam.PalaceProfile) (func(), error) {
		return authority.BindPalaceProfiles(func(context.Context) ([]seam.PalaceProfile, uint64, error) {
			return seam.ClonePalaceProfiles(value), 1, nil
		}, func(context.Context, []seam.PalaceProfile) error { return nil })
	}
	releaseFirst, err := bind(first)
	if err != nil {
		t.Fatal(err)
	}
	releaseSecond, err := bind(second)
	if err != nil {
		t.Fatal(err)
	}
	releaseFirst()
	if got := authority.Current().Config.PalaceProfiles; len(got) != 1 || got[0].Name != "native-two" {
		t.Fatalf("old owner release replaced the current projection: %+v", got)
	}
	releaseSecond()
	unbound := authority.Current()
	if len(unbound.Config.PalaceProfiles) != 0 || unbound.PalaceProfileStatus.NativeState != "unavailable" {
		t.Fatalf("released owner still claims effective profiles: %+v", unbound.PalaceProfileStatus)
	}
	if got := unbound.PalaceProfileStatus.Desired; len(got) != 1 || got[0].Name != "stored-copy" {
		t.Fatalf("owner release lost the saved desired list: %+v", got)
	}
}

func TestNativeOwnerRebindDoesNotTreatNativeProjectionAsConfigEdit(t *testing.T) {
	base := []seam.PalaceProfile{{Name: "raw-stored"}}
	first := []seam.PalaceProfile{{Name: "native-one"}}
	second := []seam.PalaceProfile{{Name: "native-two"}}
	authority := NewAuthority(Config{PalaceProfiles: base}, nil)
	var secondWrites int
	reader := func(value []seam.PalaceProfile) PalaceProfilesProjection {
		return func(context.Context) ([]seam.PalaceProfile, uint64, error) {
			return seam.ClonePalaceProfiles(value), 1, nil
		}
	}
	releaseFirst, err := authority.BindPalaceProfiles(reader(first), func(context.Context, []seam.PalaceProfile) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	_ = authority.Current() // Project owner one's registry over the raw config cache.
	releaseFirst()
	releaseSecond, err := authority.BindPalaceProfiles(reader(second), func(context.Context, []seam.PalaceProfile) error {
		secondWrites++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSecond()

	// An unrelated config revision carries the unchanged raw value. It must not
	// copy that old stored projection over owner two's newer native registry.
	if err := authority.applyPalaceProfilesConsumer(Snapshot{Revision: 2, Config: Config{PalaceProfiles: base}}); err != nil {
		t.Fatal(err)
	}
	if secondWrites != 0 {
		t.Fatalf("unrelated config revision wrote the raw value into owner two %d times", secondWrites)
	}
	if got := authority.Current().Config.PalaceProfiles; len(got) != 1 || got[0].Name != "native-two" {
		t.Fatalf("Current did not project the active native owner: %+v", got)
	}
}

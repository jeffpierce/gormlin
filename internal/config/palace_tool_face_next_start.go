package config

// palace_tool_face_next_start.go — ruling 70: "Enabling a face by live edit on a
// boot that came up with no face is next-boot. `startToolFace`
// (cmd/gormlin/toolface.go:161-175) stands: a boot that composed no FamilyDeps
// has no services to serve. The Admin panel and the config authority's reply
// must SHOW that state ('takes effect at next start') rather than silently accept
// the edit."
//
// W-native; no quarry provenance. The quarry had no configuration authority for
// its MCP face at all, so there is no reply to lift.
//
// Named split of internal/config/palace_tool_face.go at the receipt boundary: that
// file owns the stored value, this owns what the receipt SAYS about one edit. The
// list form (notePalaceToolFacesNextStart) asks the same question per face, so an
// edit that enables any face this boot did not compose gets the note once.
//
// WHY THE AUTHORITY HAS TO BE TOLD. Whether this process composed a face runtime
// is a composition fact, known only to cmd/gormlin/toolface.go's startToolFace:
// the authority cannot see FamilyDeps, a Palace store, or a listener. So the
// composition root REPORTS it once at bring-up through
// SetPalaceToolFaceRuntimePresent, and until it does the authority reports
// nothing extra — an unreported state is never guessed at as absent, which would
// put "takes effect at next start" on a receipt from a boot that is serving the
// face right now.

import "github.com/jeffpierce/gormlin/internal/seam"

// PalaceToolFaceNextStartNote is the exact sentence ruling 70 requires, declared
// once. cmd/gormlin/toolface.go renders the same constant on the bring-up
// receipt, so the config reply and the face receipt cannot drift into two
// spellings of one state.
const PalaceToolFaceNextStartNote = "The Palace tool face takes effect at next start: this boot composed no face services."

// SetPalaceToolFaceRuntimePresent records whether THIS process composed a tool
// face runtime. cmd/gormlin/toolface.go calls it once at bring-up with the fact
// it observed — true when a listener was composed (bound or not; a failed bind
// still has services behind it and is rebindable live), false when the boot's
// selection was disabled and no FamilyDeps were built.
//
// A three-state value is deliberate: the zero state is "no composition root has
// reported yet", which is what every test, every headless path with no face
// wiring and the durable-only paths are, and in that state no note is added. An
// unreported state is not the same claim as "no face".
func (a *Authority) SetPalaceToolFaceRuntimePresent(present bool) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.palaceToolFaceRuntime = &present
}

// palaceToolFaceRuntimeReported returns the reported composition fact and whether
// anything was reported at all.
func (a *Authority) palaceToolFaceRuntimeReported() (bool, bool) {
	if a == nil {
		return false, false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if a.palaceToolFaceRuntime == nil {
		return false, false
	}
	return *a.palaceToolFaceRuntime, true
}

// palaceToolFaceEnableIsNextStart is the one condition: this edit turns a
// DISABLED face ON, and the composition root reported that this boot has no face
// runtime. A disable, an address change, a families change and an edit on a boot
// that IS serving are all ordinary live applies and get no note.
func (a *Authority) palaceToolFaceEnableIsNextStart(before, after seam.FaceConfig) bool {
	if before.Enabled || !after.Enabled {
		return false
	}
	present, reported := a.palaceToolFaceRuntimeReported()
	return reported && !present
}

// ApplyNoteForPalaceToolFaceEnable is what an ENABLING edit's reply would say about
// its own effect on this boot: the ruled sentence, or empty when enabling takes
// effect live (a face is composed) or when no composition root has reported.
//
// It exists because ruling 70 names TWO surfaces — "The Admin panel and the config
// authority's reply" — and the panel needs the answer BEFORE the operator makes the
// edit, not on the receipt afterwards. One function answers both, so the panel
// cannot render a different claim from the receipt that follows it.
func (a *Authority) ApplyNoteForPalaceToolFaceEnable() string {
	if a == nil {
		return ""
	}
	enabled := DefaultPalaceToolFace()
	enabled.Enabled = true
	if a.palaceToolFaceEnableIsNextStart(DefaultPalaceToolFace(), enabled) {
		return PalaceToolFaceNextStartNote
	}
	return ""
}

// notePalaceToolFaceNextStart appends the ruled sentence to an APPLIED receipt's
// message for ONE face's transition. It never changes the outcome, the revision or
// the error code: the edit really was applied and really is durable, and this is
// the part of its effect that is deferred.
func (a *Authority) notePalaceToolFaceNextStart(receipt *seam.ConfigApplyReceipt, before, after seam.FaceConfig) {
	if receipt == nil || receipt.Outcome != "applied" {
		return
	}
	if !a.palaceToolFaceEnableIsNextStart(before, after) {
		return
	}
	appendPalaceToolFaceNote(receipt)
}

// notePalaceToolFacesNextStart is ruling 70 for the whole list. It appends the
// sentence ONCE to an applied receipt when the edit enables at least one face that
// was absent or disabled before it, matched by ID. Faces the edit only keeps,
// disables, relabels or re-addresses get no note.
func (a *Authority) notePalaceToolFacesNextStart(receipt *seam.ConfigApplyReceipt, before, after []seam.FaceConfig) {
	if receipt == nil || receipt.Outcome != "applied" {
		return
	}
	for _, face := range after {
		prior, _ := findPalaceToolFace(before, face.ID)
		if a.palaceToolFaceEnableIsNextStart(prior, face) {
			appendPalaceToolFaceNote(receipt)
			return
		}
	}
}

// appendPalaceToolFaceNote adds the ruled sentence to a receipt's message.
func appendPalaceToolFaceNote(receipt *seam.ConfigApplyReceipt) {
	if receipt.Message == "" {
		receipt.Message = PalaceToolFaceNextStartNote
		return
	}
	receipt.Message += " " + PalaceToolFaceNextStartNote
}

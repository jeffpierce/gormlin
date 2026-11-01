package main

// toolface_flags.go — the Palace tool face's LAUNCH-FLAG boundary: --tool-face,
// --tool-face-families, --tool-face-label and --tool-face-hook, their validation,
// and the resolution of a startup selection from those flags plus the stored
// `palace.tool_face` value.
//
// W-native; no quarry provenance. Named split of cmd/gormlin/toolface.go at the
// flag boundary, for CLAUDE.md's 300-line bound; toolface.go keeps the
// composition and the bring-up, and toolface_config.go the live edit. Same header
// rules and same authority as toolface.go, which states the precedence.

import (
	"flag"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolface"
)

func registerToolFaceFlags(fs *flag.FlagSet, flags *cliFlags) {
	fs.StringVar(&flags.toolFace, "tool-face", "",
		"enable the Palace tool face on one host:port (e.g. 127.0.0.1:0 for an ephemeral port); the bound address is reported at bring-up")
	fs.StringVar(&flags.toolFaceFamilies, "tool-face-families", "",
		"comma-separated tool families the face exposes (valid: "+strings.Join(toolface.KnownFamilies(), ", ")+"); a family not named here is neither listed nor callable")
	fs.StringVar(&flags.toolFaceLabel, "tool-face-label", "",
		"operator-supplied label identifying this face on every dispatch and in every refusal (default: the configured listen address)")
	fs.BoolVar(&flags.toolFaceHook, "tool-face-hook", false,
		"serve the UserPromptSubmit hook endpoint on the face (POST /hook); enabling the hook exposes no tool family")
	fs.StringVar(&flags.toolFaceRole, "tool-face-role", "",
		"standing agent whose role the face serves (e.g. agent:prime:main); the face lists and runs only that role's tools. Required with --tool-face")
	fs.BoolVar(&flags.toolFaceRemote, "tool-face-allow-remote", false,
		"allow --tool-face to bind a non-loopback address; without it only a loopback IP literal such as 127.0.0.1 is accepted")
}

// validateToolFaceFlags rejects an unusable selection at the command line, the
// same discipline --debug uses: an unregistered family name is REJECTED with
// the valid set, and a malformed listen address is refused before anything binds.
func validateToolFaceFlags(flags cliFlags) error {
	if flags.toolFace == "" {
		if flags.toolFaceFamilies != "" || flags.toolFaceLabel != "" || flags.toolFaceHook || flags.toolFaceRole != "" || flags.toolFaceRemote {
			return fmt.Errorf("--tool-face-families, --tool-face-label, --tool-face-hook, --tool-face-role and --tool-face-allow-remote require --tool-face=<host:port>")
		}
		return nil
	}
	// R59 (prime, 2026-09-22): --dump-transcript is rejected WITH --tool-face
	// rather than accepted and ignored. The dump path prints one transcript and
	// exits and opens no Palace store (headless.go's dumpTranscript branch), so
	// a face asked for alongside it never binds and never serves — "an accepted
	// flag that does nothing is an unobserved state." Refused here, before
	// anything binds, and the cause names both flags so the operator does not
	// have to guess which one was ignored.
	if flags.dumpTranscript {
		return fmt.Errorf("--tool-face cannot be combined with --dump-transcript: the transcript dump exits without opening a Palace store, so the face would never bind")
	}
	if flags.toolFaceRole == "" {
		return fmt.Errorf("--tool-face needs --tool-face-role=<standing agent id>: the face serves one role's tools and has no default role")
	}
	if err := seam.ValidateFaceBind(seam.FaceConfig{Label: flags.toolFaceLabel, Listen: flags.toolFace, AllowRemote: flags.toolFaceRemote}); err != nil {
		return err
	}
	known := make(map[string]bool, len(toolface.KnownFamilies()))
	for _, name := range toolface.KnownFamilies() {
		known[name] = true
	}
	for _, name := range parseFaceFamilies(flags.toolFaceFamilies) {
		if !known[name] {
			return fmt.Errorf("unknown --tool-face-families value %q (valid: %s)", name, strings.Join(toolface.KnownFamilies(), ", "))
		}
	}
	if strings.ContainsAny(flags.toolFaceLabel, "\r\n\x00") || len(flags.toolFaceLabel) > 128 {
		return fmt.Errorf("--tool-face-label must be one short literal label")
	}
	return nil
}

func parseFaceFamilies(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		if name := strings.TrimSpace(part); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// launchFlagFaceID is the id of the one face --tool-face describes: the label
// when that is a valid token, else "launch-flag". The id names the face in every
// receipt and in the writer stamp's principal ("face:<id>"), so it must be a
// token, never free text.
func launchFlagFaceID(label string) string {
	const fallback = "launch-flag"
	if label == "" || len(label) > 64 {
		return fallback
	}
	for i, c := range label {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case (c == '.' || c == '_' || c == '-') && i > 0:
		default:
			return fallback
		}
	}
	return label
}

// toolFaceSelection resolves the face list this boot comes up with, and names
// where it came from. stored is the configuration authority's palace_tool_faces
// list for this revision.
//
// An explicit --tool-face wins outright, because an operator who typed an address
// on the command line must get that address; the stored list is read only when no
// flag was given. An absent flag AND a stored list with no enabled face is no
// face at all, which is the default and not a failure. A flag face has no access
// table, so it gets the default (read on every database): there is no unscoped
// face, and writing through a flag face means saving it in palace_tool_faces.
//
// The flag path deliberately does NOT merge with the stored list: a flag that
// took the stored families or the stored hook flag would bind a face the operator
// did not describe, and the receipt's one `source` field could not say so.
func toolFaceSelection(flags cliFlags, stored []seam.FaceConfig) ([]seam.FaceConfig, string) {
	if flags.toolFace != "" {
		return []seam.FaceConfig{{
			ID:          launchFlagFaceID(flags.toolFaceLabel),
			Enabled:     true,
			Label:       flags.toolFaceLabel,
			Listen:      flags.toolFace,
			Families:    parseFaceFamilies(flags.toolFaceFamilies),
			HookEnabled: flags.toolFaceHook,
			Role:        flags.toolFaceRole,
			AllowRemote: flags.toolFaceRemote,
		}}, "launch-flag"
	}
	enabled := false
	for _, face := range stored {
		enabled = enabled || face.Enabled
	}
	if !enabled {
		return nil, ""
	}
	// Copied: the snapshot belongs to the configuration authority and the faces
	// hold this value for their whole lifetime. Disabled entries ride along so
	// Admin still shows them and an enabling edit finds the face already known.
	return config.ClonePalaceToolFaces(stored), "configuration"
}

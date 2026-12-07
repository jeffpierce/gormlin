//go:build darwin

package cef

import "testing"

// The helper's sandbox exemption reads argv the way Chromium's
// base::CommandLine does on POSIX (base/command_line.cc): entries trimmed of
// ASCII whitespace, a bare "--" ends switches, "--" and "-" are both switch
// prefixes, and a repeated key keeps its last value. Each row is an argv that
// a first-match, "--"-only reader would have read differently (Dot's review of
// #45 at 46b566cbe).
func TestChromiumSwitchMatchesChromiumReading(t *testing.T) {
	const helper = "/Applications/Gormlin.app/Contents/Frameworks/Gormlin Helper.app/Contents/MacOS/Gormlin Helper"
	for _, tc := range []struct {
		label string
		argv  []string
		name  string
		value string
		count int
	}{
		{"plain", []string{helper, "--type=renderer"}, "type", "renderer", 1},
		{"last value wins", []string{helper, "--type=utility", "--type=renderer"}, "type", "renderer", 2},
		{"single-dash prefix", []string{helper, "-type=utility"}, "type", "utility", 1},
		{"stops at --", []string{helper, "--type=utility", "--", "--type=renderer"}, "type", "utility", 1},
		{"after -- is not a switch", []string{helper, "--", "--service-sandbox-type=none"}, "service-sandbox-type", "", 0},
		{"trimmed", []string{helper, "  --service-sandbox-type=none \t"}, "service-sandbox-type", "none", 1},
		{"valueless", []string{helper, "--seatbelt-client"}, "seatbelt-client", "", 1},
		{"prefix of a longer key", []string{helper, "--types=renderer", "--type-x=1"}, "type", "", 0},
		{"argv[0] is never a switch", []string{"--type=renderer"}, "type", "", 0},
		{"bare dash", []string{helper, "-", "--"}, "type", "", 0},
	} {
		value, count := chromiumSwitch(tc.argv, tc.name)
		if value != tc.value || count != tc.count {
			t.Errorf("%s: chromiumSwitch(%q, %q) = %q, %d; want %q, %d", tc.label, tc.argv, tc.name, value, count, tc.value, tc.count)
		}
	}
}

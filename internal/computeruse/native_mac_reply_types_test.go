package computeruse

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The macOS helper answers in JSON that Go decodes into Response. A boxed C
// comparison such as @(a<=0 || b<=0) is an NSNumber int, written as 0 or 1,
// and Go refuses a number for a bool field: on 2026-11-10 every inspect on
// macOS failed with native_response_invalid because "offscreen" was written
// that way, and raw NSData under "screenshot_png" is not JSON at all. This
// reads the helper's source, so it runs on every platform.
func TestMacReplyFieldsAreJSONBooleansAndText(t *testing.T) {
	boxedLogic := regexp.MustCompile(`(@"[a-z_]+" *:|\[@"[a-z_]+"\] *=) *@\([^)]*(<=|>=|==|!=|&&|\|\||<|>|!)[^)]*\)`)
	rawData := regexp.MustCompile(`@"screenshot_png" *: *receiver\.png *[,}]`)
	files, err := filepath.Glob("native_mac_*_darwin.m")
	if err != nil || len(files) == 0 {
		t.Fatalf("no macOS helper sources found: %v", err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range strings.Split(string(raw), "\n") {
			if m := boxedLogic.FindString(line); m != "" {
				t.Errorf("%s:%d writes a comparison as a number, not a JSON boolean: %s", file, n+1, m)
			}
			if rawData.MatchString(line) {
				t.Errorf("%s:%d puts raw image data in a JSON reply; encode it as base64 text", file, n+1)
			}
		}
	}
}

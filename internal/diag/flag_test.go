package diag

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestParseDebugFlag(t *testing.T) {
	registry := []string{"bridge", "browser", "metrics"}
	tests := []struct {
		name        string
		value       string
		want        []string
		wantErr     string
		wantErrText []string
	}{
		{
			name:  "valid list",
			value: "browser,bridge",
			want:  []string{"browser", "bridge"},
		},
		{
			name:  "all",
			value: "all",
			want:  []string{"all"},
		},
		{
			name:        "bare",
			value:       "",
			wantErr:     "usage",
			wantErrText: []string{"usage", "--debug"},
		},
		{
			name:        "unknown",
			value:       "browser,unknown",
			wantErr:     "unknown",
			wantErrText: []string{"bridge", "browser", "metrics"},
		},
		{
			name:        "duplicate",
			value:       "bridge, bridge",
			wantErr:     "usage",
			wantErrText: []string{"may not repeat"},
		},
		{
			name:  "whitespace",
			value: "  browser \t,\n bridge  ",
			want:  []string{"browser", "bridge"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := ParseDebugFlag(test.value, registry)
			if test.wantErr == "" {
				if err != nil {
					t.Fatalf("ParseDebugFlag(%q) error = %v", test.value, err)
				}
				if !reflect.DeepEqual(got, test.want) {
					t.Fatalf("ParseDebugFlag(%q) = %#v, want %#v", test.value, got, test.want)
				}
				t.Logf("value=%q result=%#v", test.value, got)
				return
			}

			if err == nil {
				t.Fatalf("ParseDebugFlag(%q) error = nil, want %s", test.value, test.wantErr)
			}
			if !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("ParseDebugFlag(%q) error = %q, want %q", test.value, err, test.wantErr)
			}
			for _, wantText := range test.wantErrText {
				if !strings.Contains(err.Error(), wantText) {
					t.Fatalf("ParseDebugFlag(%q) error = %q, missing %q", test.value, err, wantText)
				}
			}
			if test.name == "bare" {
				var usageErr *UsageError
				if !errors.As(err, &usageErr) {
					t.Fatalf("ParseDebugFlag(%q) error type = %T, want *UsageError", test.value, err)
				}
			}
			if test.name == "unknown" {
				var unknownErr *UnknownModuleError
				if !errors.As(err, &unknownErr) {
					t.Fatalf("ParseDebugFlag(%q) error type = %T, want *UnknownModuleError", test.value, err)
				}
				if unknownErr.Name != "unknown" {
					t.Fatalf("UnknownModuleError.Name = %q, want unknown", unknownErr.Name)
				}
			}
			t.Logf("value=%q error=%T: %v", test.value, err, err)
		})
	}
}

func TestRenderDebugList(t *testing.T) {
	registry := []string{"metrics", "bridge", "browser"}
	want := "bridge\nbrowser\nmetrics\nall: enable all registered debug modules"
	got := RenderDebugList(registry)
	if got != want {
		t.Fatalf("RenderDebugList() = %q, want %q", got, want)
	}
	t.Logf("--debug-list output:\n%s", got)
}

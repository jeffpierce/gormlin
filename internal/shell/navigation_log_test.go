package shell

import "testing"

func TestRedactNavigationURL(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "query and fragment", in: "https://gormlin.app/index.html?autorun=1&autorun_text=secret%20prompt#section", want: "https://gormlin.app/index.html"},
		{name: "userinfo", in: "https://user:secret@gormlin.app/index.html?token=secret", want: "https://gormlin.app/index.html"},
		{name: "opaque", in: "data:text/plain,secret-prompt", want: "data:<opaque-navigation-redacted>"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RedactNavigationURL(tt.in); got != tt.want {
				t.Fatalf("RedactNavigationURL(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

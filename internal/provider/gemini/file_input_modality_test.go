package gemini

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFileInputTextOnlyAndUnknownModalities(t *testing.T) {
	adapter := &Adapter{}
	textOnly := capabilitiesFor(modelWire{InputModalities: []string{"TEXT"}})
	inferred := capabilitiesFor(modelWire{Name: "models/gemini-2.5-flash"})
	tests := []struct {
		name  string
		caps  *seam.ModelCapabilities
		media string
		want  bool
	}{
		{"text only video", textOnly, "video/mp4", false},
		{"text only audio", textOnly, "audio/wav", false},
		{"text only pdf", textOnly, "application/pdf", true},
		{"unknown video", nil, "video/mp4", true},
		{"inferred multimodal video", inferred, "video/mp4", true},
		{"audio reported", capabilitiesFor(modelWire{InputModalities: []string{"TEXT", "AUDIO"}}), "audio/wav", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := seam.DispatchRequest{RouteModel: &seam.RouteModelCoordinate{Capabilities: tc.caps}}
			b := seam.ContentBlock{Type: seam.ContentBlockDocument, MediaType: tc.media, Size: 100}
			if got := adapter.SupportsFileInputFor(req, b); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

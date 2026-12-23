package browser

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type animatedWheel struct {
	DOM
	frame  int
	moving bool
}

func (d *animatedWheel) ReadViewport(context.Context, *seam.BrowserReadContext) (dom.ViewportRead, error) {
	y := float64(d.frame * 27)
	if !d.moving && d.frame >= 2 {
		y = 478
	}
	d.frame++
	return dom.ViewportRead{ViewportGeometry: dom.ViewportGeometry{Width: 800, Height: 600, MaxScrollY: 2000, ScrollY: y}, TargetScroller: &dom.TargetScrollerRead{Kind: "document", ScrollY: y}, Context: seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c"}}, nil
}

func TestScrollReportsSettledPositionOrStillMoving(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		moving     bool
	}{{"settled", "page moved 0 to 478", false}, {"deadline", "still moving", true}} {
		t.Run(tc.name, func(t *testing.T) {
			d := &animatedWheel{moving: tc.moving}
			f := &Family{DOM: d, Host: scrollHost{}}
			got, err := f.scroll(context.Background(), map[string]any{"direction": "down", "amount": float64(700)})
			if err != nil || got.IsError || !strings.Contains(got.Content, tc.want) || strings.Contains(got.Content, "page moved 0 to 27") {
				t.Fatalf("read %d frames, want %s, err=%v: %.200s", d.frame, tc.want, err, got.Content[max(0, strings.Index(got.Content, "Scroll")):])
			}
		})
	}
}

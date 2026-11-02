//go:build linux

package computeruse

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/jezek/xgb/xproto"
)

const (
	indicatorWidth  = 640
	indicatorHeight = 36
	stopButtonWidth = 90
	colorBackground = 0x1f2430
	colorForeground = 0xf2f4f8
	colorStop       = 0xb3261e
)

// nativeIndicator is the always-on-top strip announcing computer use on X11,
// with a Stop button. Escape is watched separately (linux_indicator_events.go).
// It lives in the host process on its own display connection, so it never
// depends on the target application or on a helper process.
type nativeIndicator struct {
	mu       sync.Mutex
	x        *x11
	win      xproto.Window
	gc       xproto.Gcontext
	stop     func(string)
	state    State
	done     chan struct{}
	visible  bool
	escapeOK bool
}

var (
	indicatorOnce     sync.Once
	indicatorInstance *nativeIndicator
)

// NewIndicator returns the process-wide indicator: one desktop has one session.
func NewIndicator() Indicator {
	indicatorOnce.Do(func() { indicatorInstance = &nativeIndicator{} })
	return indicatorInstance
}

func (i *nativeIndicator) Show(state State, stop func(string)) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.visible {
		return errors.New("computer-use indicator is already visible")
	}
	x, f := openX11()
	if f != nil {
		return f
	}
	if err := i.create(x); err != nil {
		x.close()
		return err
	}
	i.x, i.stop, i.state, i.visible = x, stop, state, true
	i.done = make(chan struct{})
	go i.events(x, i.win, i.done)
	i.draw()
	linuxTrace("indicator shown window=%d escape_watch=%v", i.win, i.escapeOK)
	return i.x.sync().orNil()
}

func (f *linuxFail) orNil() error {
	if f == nil {
		return nil
	}
	return f
}

func (i *nativeIndicator) create(x *x11) error {
	screen := xproto.Setup(x.c).DefaultScreen(x.c)
	win, err := xproto.NewWindowId(x.c)
	if err != nil {
		return fmt.Errorf("indicator window id: %w", err)
	}
	px := (int(screen.WidthInPixels) - indicatorWidth) / 2
	if px < 0 {
		px = 0
	}
	err = xproto.CreateWindowChecked(x.c, screen.RootDepth, win, x.root, int16(px), 8, indicatorWidth, indicatorHeight, 0,
		xproto.WindowClassInputOutput, screen.RootVisual,
		xproto.CwBackPixel|xproto.CwOverrideRedirect|xproto.CwEventMask, []uint32{colorBackground, 1,
			xproto.EventMaskExposure | xproto.EventMaskButtonPress}).Check()
	if err != nil {
		return fmt.Errorf("create indicator window: %w", err)
	}
	font, err := xproto.NewFontId(x.c)
	if err != nil {
		return fmt.Errorf("indicator font id: %w", err)
	}
	if err = xproto.OpenFontChecked(x.c, font, uint16(len("fixed")), "fixed").Check(); err != nil {
		return fmt.Errorf("open indicator font: %w", err)
	}
	gc, err := xproto.NewGcontextId(x.c)
	if err != nil {
		return fmt.Errorf("indicator gc id: %w", err)
	}
	if err = xproto.CreateGCChecked(x.c, gc, xproto.Drawable(win), xproto.GcForeground|xproto.GcBackground|xproto.GcFont,
		[]uint32{colorForeground, colorBackground, uint32(font)}).Check(); err != nil {
		return fmt.Errorf("create indicator gc: %w", err)
	}
	if err = xproto.MapWindowChecked(x.c, win).Check(); err != nil {
		return fmt.Errorf("map indicator window: %w", err)
	}
	i.win, i.gc = win, gc
	if f := grabEscape(x); f != nil {
		return f
	}
	i.escapeOK = true
	return nil
}

// ascii keeps the core "fixed" font from being fed bytes it cannot draw.
func ascii(s string, limit int) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= limit {
			break
		}
		if r < 0x20 || r > 0x7e {
			r = '?'
		}
		b.WriteRune(r)
	}
	return b.String()
}

func (i *nativeIndicator) draw() {
	x := i.x
	text := ascii(fmt.Sprintf("Gormlin computer use: %s %s %s", i.state.Mode, i.state.Action, i.state.Target), (indicatorWidth-stopButtonWidth-16)/6)
	hint := "Esc or Stop to revoke"
	_ = xproto.ClearAreaChecked(x.c, false, i.win, 0, 0, 0, 0).Check()
	xproto.ChangeGC(x.c, i.gc, xproto.GcForeground, []uint32{colorForeground})
	xproto.ImageText8(x.c, byte(len(text)), xproto.Drawable(i.win), i.gc, 8, 15, text)
	xproto.ImageText8(x.c, byte(len(hint)), xproto.Drawable(i.win), i.gc, 8, 30, hint)
	xproto.ChangeGC(x.c, i.gc, xproto.GcForeground, []uint32{colorStop})
	xproto.PolyFillRectangle(x.c, xproto.Drawable(i.win), i.gc, []xproto.Rectangle{{X: indicatorWidth - stopButtonWidth, Y: 0, Width: stopButtonWidth, Height: indicatorHeight}})
	xproto.ChangeGC(x.c, i.gc, xproto.GcForeground, []uint32{colorForeground})
	xproto.ImageText8(x.c, 4, xproto.Drawable(i.win), i.gc, indicatorWidth-stopButtonWidth+30, 23, "STOP")
}

func (i *nativeIndicator) Update(state State) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if !i.visible {
		return errors.New("computer-use indicator is not visible")
	}
	i.state = state
	xproto.ConfigureWindow(i.x.c, i.win, xproto.ConfigWindowStackMode, []uint32{xproto.StackModeAbove})
	i.draw()
	return i.x.sync().orNil()
}

func (i *nativeIndicator) Hide() error {
	i.mu.Lock()
	if !i.visible {
		i.mu.Unlock()
		return nil
	}
	i.visible = false
	x, done := i.x, i.done
	if i.escapeOK {
		releaseEscape(x)
	}
	_ = xproto.DestroyWindowChecked(x.c, i.win).Check()
	x.close()
	i.mu.Unlock()
	<-done
	linuxTrace("indicator hidden")
	return nil
}

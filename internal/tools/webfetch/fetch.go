package webfetch

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/neterr"
)

// maxLoads bounds how many main-frame loads (a redirect or script navigation
// after the first) each restart the settle wait.
const maxLoads = 5

// failure is a refusal that names its cause; code is the stable ERR- code.
type failure struct {
	code    string
	message string
}

func (f *failure) Error() string { return f.code + ": " + f.message }

// outcome is what a completed fetch observed besides the page itself.
type outcome struct {
	page          Page
	httpStatus    int
	loads         int
	popupsRefused int
	loadMS        int64
	settleMS      int64
	readMS        int64
}

// run loads the page in an already-open session: it waits for load
// completion, then a settle during which later events still count, then
// reads the rendered text. ctx carries the total deadline.
func run(ctx context.Context, s Session) (outcome, *failure) {
	var out outcome
	events := s.Events()
	began := time.Now()
	for out.loads == 0 {
		select {
		case ev := <-events:
			if f := out.apply(ev); f != nil {
				return out, f
			}
		case <-ctx.Done():
			return out, timeoutFailure(ctx, "loading the page")
		}
	}
	out.loadMS = time.Since(began).Milliseconds()
	settleBegan := time.Now()
	settle := time.NewTimer(settleAfterLoad)
	defer settle.Stop()
	for settled := false; !settled; {
		select {
		case ev := <-events:
			before := out.loads
			if f := out.apply(ev); f != nil {
				return out, f
			}
			if out.loads > before && out.loads <= maxLoads {
				if !settle.Stop() {
					select {
					case <-settle.C:
					default:
					}
				}
				settle.Reset(settleAfterLoad)
			}
		case <-settle.C:
			settled = true
		case <-ctx.Done():
			return out, timeoutFailure(ctx, "settling after load")
		}
	}
	out.settleMS = time.Since(settleBegan).Milliseconds()
	readBegan := time.Now()
	page, err := s.Read(ctx)
	out.readMS = time.Since(readBegan).Milliseconds()
	if err != nil {
		if ctx.Err() != nil {
			return out, timeoutFailure(ctx, "reading the rendered page")
		}
		return out, &failure{"ERR-WEB-FETCH-READ", "the loaded page could not be read: " + err.Error()}
	}
	out.page = page
	return out, nil
}

func (o *outcome) apply(ev Event) *failure {
	switch ev.Kind {
	case EventLoadEnd:
		o.loads++
		o.httpStatus = ev.Aux
	case EventLoadError:
		return &failure{"ERR-WEB-FETCH-LOAD", "the page failed to load: " + neterr.Text(ev.Aux)}
	case EventDownload:
		return &failure{"ERR-WEB-FETCH-DOWNLOAD", "the URL is a download; downloads are refused"}
	case EventPopup:
		o.popupsRefused++
	case EventRenderGone:
		return &failure{"ERR-WEB-FETCH-RENDERER", fmt.Sprintf("the page renderer process died (termination status %d)", ev.Aux)}
	}
	return nil
}

func timeoutFailure(ctx context.Context, stage string) *failure {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return &failure{"ERR-WEB-FETCH-TIMEOUT", fmt.Sprintf("timed out after %d s while %s", int(totalTimeout/time.Second), stage)}
	}
	return &failure{"ERR-WEB-FETCH-CANCELLED", "the call was cancelled while " + stage}
}

package webfetch

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

const emptyPageSettle = 100 * time.Millisecond

func readRenderedPage(ctx context.Context, s Session, bound, interval time.Duration) (Page, int64, int64, *failure) {
	started := time.Now()
	deadline := started.Add(bound)
	var readMS int64
	read := func() (Page, *failure) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return Page{}, renderTimeout(bound)
		}
		readCtx, cancel := context.WithTimeout(ctx, remaining)
		began := time.Now()
		page, err := s.Read(readCtx)
		cancel()
		readMS += time.Since(began).Milliseconds()
		if err == nil {
			return page, nil
		}
		if ctx.Err() != nil {
			return Page{}, timeoutFailure(ctx, "reading the rendered page")
		}
		if page.DocumentReadyState == "complete" {
			return page, nil
		}
		if errors.Is(readCtx.Err(), context.DeadlineExceeded) {
			return Page{}, renderTimeout(bound)
		}
		return Page{}, &failure{"ERR-WEB-FETCH-READ", "the loaded page could not be read: " + err.Error()}
	}
	page, failed := read()
	if failed != nil {
		return Page{}, readMS, time.Since(started).Milliseconds(), failed
	}
	if renderComplete(page) {
		return page, readMS, time.Since(started).Milliseconds(), nil
	}
	emptyCompleteSince := time.Time{}
	if completeWithoutText(page) {
		emptyCompleteSince = time.Now()
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		if page.DocumentReadyState == "complete" {
			return page, readMS, time.Since(started).Milliseconds(), nil
		}
		return Page{}, readMS, time.Since(started).Milliseconds(), renderTimeout(bound)
	}
	timer := time.NewTimer(remaining)
	ticker := time.NewTicker(interval)
	defer timer.Stop()
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return Page{}, readMS, time.Since(started).Milliseconds(), timeoutFailure(ctx, "waiting for rendered page text")
		case <-timer.C:
			if page.DocumentReadyState == "complete" {
				return page, readMS, time.Since(started).Milliseconds(), nil
			}
			return Page{}, readMS, time.Since(started).Milliseconds(), renderTimeout(bound)
		case <-ticker.C:
			page, failed = read()
			if failed != nil {
				return Page{}, readMS, time.Since(started).Milliseconds(), failed
			}
			if page.DocumentReadyState == "complete" && time.Until(deadline) <= 0 {
				return page, readMS, time.Since(started).Milliseconds(), nil
			}
			if renderComplete(page) {
				return page, readMS, time.Since(started).Milliseconds(), nil
			}
			if completeWithoutText(page) {
				if emptyCompleteSince.IsZero() {
					emptyCompleteSince = time.Now()
				}
				if time.Since(emptyCompleteSince) >= emptyPageSettle {
					return page, readMS, time.Since(started).Milliseconds(), nil
				}
			} else {
				emptyCompleteSince = time.Time{}
			}
		}
	}
}

func renderTimeout(bound time.Duration) *failure {
	return &failure{"ERR-WEB-FETCH-RENDER-TIMEOUT",
		fmt.Sprintf("the page did not reach document_ready_state=complete and render text within %s; retry the fetch", bound)}
}

func renderComplete(page Page) bool {
	return page.DocumentReadyState == "complete" && (strings.TrimSpace(page.Text) != "" || mediaType(page.ContentType) == pdfMIME)
}

func completeWithoutText(page Page) bool {
	return page.DocumentReadyState == "complete" && strings.TrimSpace(page.Text) == "" && mediaType(page.ContentType) != pdfMIME
}

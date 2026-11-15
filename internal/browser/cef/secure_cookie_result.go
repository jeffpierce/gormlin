//go:build windows || darwin || linux

package cef

import "errors"

func (r *cookieRequest) recordSet(index int, success bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if index < 0 || index >= len(r.results) || r.results[index] != 0 {
		return
	}
	r.results[index] = -1
	if success {
		r.results[index] = 1
	}
	r.pending--
	if r.pending == 0 && !r.settled {
		r.complete = true
		for _, result := range r.results {
			if result != 1 {
				r.complete = false
			}
		}
		r.resultReady, r.settled = true, r.effectSettled
		if !r.complete {
			r.err = errors.New("cef: secure cookie import was incomplete")
		}
		r.maybeTransferredLocked()
	}
	r.notifyLocked()
}
func (r *cookieRequest) recordCookie(count, total int, c SecureCookie) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.settled || len(r.cookies) >= SecureCookieCap {
		r.invalid = true
		return
	}
	if count != len(r.cookies) || total <= count || (count > 0 && r.total != total) {
		r.invalid = true
		return
	}
	r.total = total
	r.cookies = append(r.cookies, c)
}
func (r *cookieRequest) visitFinished(count, total int, capped, incomplete bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.settled {
		return
	}
	r.total, r.capped = total, capped
	r.complete = !capped && !incomplete && !r.invalid && count == len(r.cookies) && count == total
	r.resultReady, r.settled = true, r.effectSettled
	if !r.complete {
		r.err = errors.New("cef: secure cookie export was incomplete or capped")
	}
	r.maybeTransferredLocked()
	r.notifyLocked()
}

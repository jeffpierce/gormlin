//go:build windows || darwin || linux

package cef

const browserStopQueueCapacity = 16

func (h *Host) takeBrowserStop() *doRequest {
	select {
	case req := <-h.browserStopCh:
		return req
	default:
		return nil
	}
}

// If both channels woke the select, the ordinary receive may have won. Run
// any pending browser stop on the native thread before starting that work.
func (h *Host) executeBeforeOrdinary(req *doRequest) {
	if stop := h.takeBrowserStop(); stop != nil {
		h.executeRequest(stop)
	}
	h.executeRequest(req)
}

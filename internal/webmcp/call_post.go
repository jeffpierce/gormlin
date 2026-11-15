package webmcp

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// postBody never retries. Every unsettled native receipt stays owned by this
// exact call, including interaction/document posts and best-effort Cancel.
func (s *Service) postBody(ctx context.Context, c *call, target seam.BrowserReadContext, body any) (seam.WebMCPDelivery, seam.WebMCPPostReceipt, *seam.WebMCPError) {
	raw, err := marshalPlain(body)
	if err != nil {
		return seam.WebMCPDeliveryNotStarted, nil, postFailure(seam.WebMCPPostInvalidRequest)
	}
	if units(string(raw)) > seam.WebMCPMaxHostBodyUnits {
		return seam.WebMCPDeliveryNotStarted, nil, postFailure(seam.WebMCPPostBodyTooLarge)
	}
	err = s.cfg.Pages.Post(ctx, c.handle, target, c.id, string(raw))
	if err == nil {
		return seam.WebMCPDeliveryDispatched, nil, nil
	}
	var pe *seam.WebMCPPostError
	if !errors.As(err, &pe) {
		// An unqualified port error cannot prove no effect. Never log its text:
		// a broken port might have included a page body in it.
		s.log.Error("webmcp.post.failed", "call_id", c.id, "cause", "untyped_port_error", "delivery", seam.WebMCPDeliveryUncertain)
		return seam.WebMCPDeliveryUncertain, nil, postFailure(seam.WebMCPPostUnavailable)
	}
	delivery := pe.Delivery
	if delivery == "" {
		delivery = seam.WebMCPDeliveryUncertain
	}
	if pe.Receipt != nil {
		c.posts = append(c.posts, pe.Receipt)
	}
	s.log.Info("webmcp.post.failed", "receipt", true, "call_id", c.id, "handle", c.handle,
		"context_id", target.ContextID, "cause", pe.Code, "delivery", delivery)
	return delivery, pe.Receipt, postFailure(pe.Code)
}

func postFailure(code string) *seam.WebMCPError {
	switch code {
	case seam.WebMCPPostRendererGone:
		return fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseRendererGone, "")
	case seam.WebMCPPostClosed:
		return fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseTabClosed, "")
	case seam.WebMCPPostStale:
		return fail(seam.CodeWebMCPContextGone, seam.WebMCPCauseContextReplaced, "")
	}
	return fail(seam.CodeWebMCPUnavailable, seam.WebMCPCausePostFailed+cleanName(code, 32), "")
}

func (s *Service) post(ctx context.Context, c *call, target seam.BrowserReadContext, body any) *seam.WebMCPError {
	_, receipt, werr := s.postBody(c.postCtx, c, target, body)
	if receipt == nil {
		return werr
	}
	o, _ := receipt.Observe()
	if !o.Settled && c.postCtx.Err() == nil {
		wait, cancel := context.WithTimeout(c.postCtx, 5*time.Second)
		o, _ = receipt.Wait(wait)
		cancel()
	}
	if o.Settled && o.Code == "" {
		return nil
	}
	if o.Code != "" {
		return postFailure(o.Code)
	}
	return werr
}

// reconcileExecute reads the same dispatch, never a replay. A queued refusal
// can become definite even after an earlier uncertain observation.
func (s *Service) reconcileExecute(c *call) (<-chan struct{}, *seam.WebMCPError) {
	if c.executePost == nil {
		return nil, nil
	}
	o, changed := c.executePost.Observe()
	c.delivery = o.Delivery
	s.progress(c)
	if !o.Settled {
		return changed, nil
	}
	c.executePost = nil
	if o.Code != "" {
		return nil, postFailure(o.Code)
	}
	return nil, nil
}

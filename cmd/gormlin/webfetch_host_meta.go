package main

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/tools/webfetch"
)

// fetchDocumentMeta reads what the DOM text reader cannot see: the main
// document's MIME type, decoded size and HTTP status (Chromium has the status
// from the response on, long before the load event that also carries it). A PDF
// shows in the viewer with no DOM text, so without this it reads as an empty
// page. Best effort: a failure is logged and the page is returned without the
// fields.
const fetchDocumentMeta = `(function(){try{var n=performance.getEntriesByType("navigation")[0];return JSON.stringify({content_type:String(document.contentType||"").slice(0,128),body_bytes:n?(n.decodedBodySize||0):0,http_status:n?(n.responseStatus|0):0,navigator_language:String((navigator.languages&&navigator.languages[0])||navigator.language||"").slice(0,64)});}catch(_){return JSON.stringify({});}})()`

func (s *cefFetchSession) readDocumentMeta(ctx context.Context, page *webfetch.Page) {
	raw, _, err := s.session.Eval(ctx, nil, fetchDocumentMeta)
	if err != nil {
		s.log.Warn("web_fetch document metadata unavailable", "module", "web_fetch", "effect", "pdf_and_empty_page_detection_degraded_and_http_status_may_be_unknown", "cause", err)
		return
	}
	var meta struct {
		ContentType string `json:"content_type"`
		BodyBytes   int64  `json:"body_bytes"`
		HTTPStatus  int    `json:"http_status"`
		Language    string `json:"navigator_language"`
	}
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		s.log.Warn("web_fetch document metadata undecodable", "module", "web_fetch", "effect", "pdf_and_empty_page_detection_degraded_and_http_status_may_be_unknown", "cause", err)
		return
	}
	page.ContentType, page.BodyBytes, page.HTTPStatus, page.NavigatorLanguage = meta.ContentType, meta.BodyBytes, meta.HTTPStatus, meta.Language
}

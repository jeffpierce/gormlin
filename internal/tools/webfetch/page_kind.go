package webfetch

import (
	"fmt"
	"mime"
	"net/url"
	"strings"
)

// pdfMIME is the media type of the PDF the fetch browser's viewer shows. The
// viewer renders no DOM text, so a PDF reads as an empty page unless named.
const pdfMIME = "application/pdf"

// codePDFNotRead is the typed refusal for a PDF URL: web_fetch reads rendered
// DOM text only, and the fetch browser does not hand the PDF's bytes to the
// tool, so there is nothing to extract text from.
const codePDFNotRead = "ERR-WEB-FETCH-PDF-NOT-EXTRACTED"

// mediaType returns the bare type/subtype of a Content-Type value, or "" when
// it is not a well-formed media type (page-controlled input is never echoed raw).
func mediaType(raw string) string {
	parsed, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil || len(parsed) > 100 {
		return ""
	}
	return parsed
}

// readyState keeps only the document.readyState values the DOM reader emits.
func readyState(raw string) string {
	switch raw {
	case "loading", "interactive", "complete", "unavailable":
		return raw
	}
	return "unreported"
}

// pdfFailure names a PDF the browser showed instead of text, or nil. The MIME
// type decides; a .pdf path on a page that rendered no text is the fallback
// when the browser did not report one.
func pdfFailure(p Page) *failure {
	typ := mediaType(p.ContentType)
	inferred := false
	if typ == "" && p.Text == "" {
		if u, err := url.Parse(p.URL); err == nil && strings.HasSuffix(strings.ToLower(u.Path), ".pdf") {
			inferred = true
		}
	}
	if typ != pdfMIME && !inferred {
		return nil
	}
	size := "size unknown"
	if p.BodyBytes > 0 {
		size = fmt.Sprintf("%d bytes", p.BodyBytes)
	}
	how := "content type " + pdfMIME
	if inferred {
		how = "content type not reported, URL path ends in .pdf and no text rendered"
	}
	return &failure{code: codePDFNotRead, message: fmt.Sprintf("this URL is a PDF (%s, %s); text was not extracted. web_fetch reads rendered page text only and cannot read PDFs", how, size)}
}

// emptyNote describes a page that rendered 0 characters so the agent can tell
// an empty page from a failed read. Only fixed-vocabulary values go outside
// the untrusted frame; the title itself is inside it.
func emptyNote(p Page) string {
	typ := mediaType(p.ContentType)
	if typ == "" {
		typ = "unreported"
	}
	return fmt.Sprintf("the page rendered 0 characters of text and is not a PDF: document_ready_state=%s title_present=%t content_type=%s", readyState(p.DocumentReadyState), strings.TrimSpace(p.Title) != "", typ)
}

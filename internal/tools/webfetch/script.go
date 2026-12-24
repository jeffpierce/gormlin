package webfetch

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

// ExtractScript runs script, one expression, in the page and returns its value
// as JSON text with the address of the document it ran in. location.href comes
// first and outside the value: a page can replace JSON.stringify, not that. A
// page that throws has an empty value; its own text goes no further.
func ExtractScript(ctx context.Context, eval dom.NativeEvaluator, script string) (dom.Extraction, error) {
	raw, document, err := eval(ctx, nil, `(function(){var u=location.href;try{return u+'\n'+JSON.stringify((
`+script+`
));}catch(_){return u;}})()`)
	if err != nil {
		return dom.Extraction{}, err
	}
	address, value, _ := strings.Cut(raw, "\n")
	return dom.Extraction{Context: document, URL: address, Text: value}, nil
}

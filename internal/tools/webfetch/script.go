package webfetch

import (
	"context"
	"errors"
	"strings"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

// errScriptThrew stands for whatever the page threw: the exception's text is
// the page's, so it goes neither to the model nor to the log.
var errScriptThrew = errors.New("the page raised an error while Gormlin read it")

// ExtractScript runs script, one expression, in the page and returns its value
// as JSON text with the address of the document it ran in. location.href comes
// first and outside the value: a page can replace JSON.stringify, not that.
func ExtractScript(ctx context.Context, eval dom.NativeEvaluator, script string) (dom.Extraction, error) {
	raw, document, err := eval(ctx, nil, `(function(){var u=location.href;try{return u+'\n'+JSON.stringify((
`+script+`
));}catch(_){return u+'\n!';}})()`)
	if err != nil {
		return dom.Extraction{}, err
	}
	address, value, found := strings.Cut(raw, "\n")
	if !found || address == "" || !document.Valid() {
		return dom.Extraction{}, errors.New("the page did not say which document it is")
	}
	if value == "!" {
		return dom.Extraction{}, errScriptThrew
	}
	return dom.Extraction{Context: document, URL: address, Text: value}, nil
}

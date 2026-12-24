package main

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func batchProbe(ctx context.Context, read dom.NativeEvaluator, selector string) (string, seam.BrowserReadContext, error) {
	quoted, _ := json.Marshal(selector) // "" asks only which document is shown
	return read(ctx, nil, `(function(s){if(!s)return"ok";try{return document.querySelector(s)===null?"missing":"matched"}catch(e){return"invalid"}})(`+string(quoted)+`)`)
}

func (d cefDOM) BatchProbe(ctx context.Context, selector string) (string, seam.BrowserReadContext, error) {
	return batchProbe(ctx, d.hostAdapter.nativeRead, selector)
}

func (d headlessDOM) BatchProbe(ctx context.Context, selector string) (string, seam.BrowserReadContext, error) {
	return batchProbe(ctx, d.surface.nativeRead, selector)
}

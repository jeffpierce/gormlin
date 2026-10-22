package main

import (
	"net/url"
)

// autorunQuery renders the optional Browser-stage launch selection.
func autorunQuery(d windowDeps) string {
	if d.autorunStage == "" {
		return ""
	}
	query := url.Values{}
	if d.autorunStage != "" {
		query.Set("autorun_stage", d.autorunStage)
	}
	return "?" + query.Encode()
}

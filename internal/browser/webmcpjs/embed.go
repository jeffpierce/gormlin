// Package webmcpjs owns the WebMCP page polyfill. The parts are separate files
// for size, but one script: Script concatenates them into a single function
// expression that C evaluates in each page's main world and calls with the
// native post function. The call returns the deliver function (or undefined
// for an insecure context). internal/seam/webmcp_page.go is the wire.
package webmcpjs

import (
	_ "embed"
	"strings"
)

//go:embed core.js
var core string

//go:embed register.js
var register string

//go:embed forms.js
var forms string

//go:embed formfields.js
var formFields string

//go:embed exec.js
var exec string

//go:embed install.js
var install string

// Script is the polyfill as one JavaScript expression:
// (function(nativePost){...; return deliver;}). Order matters only for the
// top-level statements; install.js is last because it runs the install.
func Script() string {
	var b strings.Builder
	b.WriteString("(function(nativePost){'use strict';\n")
	for _, part := range []string{core, register, forms, formFields, exec, install} {
		b.WriteString(part)
		if !strings.HasSuffix(part, "\n") {
			b.WriteByte('\n')
		}
	}
	b.WriteString("})")
	return b.String()
}

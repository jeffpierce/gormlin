package main

// wireOverrides maps a named Go type to the TypeScript expression it takes on
// the wire when its Go shape (an interface restricted by host validation, for
// example) cannot be derived. Each entry names the Go type that owns the
// restriction; the generator never emits a declaration for it.
var wireOverrides = map[string]string{
	// seam.UIEventValue: a page-sent log field, validated by the UI event route
	// to be a string, number, boolean or null.
	"UIEventValue": "string | number | boolean | null",
}

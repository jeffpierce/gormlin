package dom

// Go treats the *_js.go suffix as GOOS=js-only. The native host therefore
// keeps the authoritative measurement strings in snapshot.go and target.go;
// these constants make the JS-target companion explicit without a second copy.
const (
	SnapshotJSForJS = SnapshotJS
	TextJSForJS     = TextJS
	TargetJSForJS   = TargetJS
)

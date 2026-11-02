//go:build linux

package computeruse

import (
	"fmt"
	"os"
)

// linuxFail is a typed failure raised at the point of cause. Every Linux native
// step returns one instead of a bare error so the model and the operator see the
// cause token, never a generic "failed". effect is true once the failing step
// may already have reached the desktop.
type linuxFail struct {
	cause  string
	msg    string
	effect bool
}

func (f *linuxFail) Error() string { return f.cause + ": " + f.msg }

func fail(cause, format string, args ...any) *linuxFail {
	return &linuxFail{cause: cause, msg: fmt.Sprintf(format, args...)}
}

func failEffect(cause, format string, args ...any) *linuxFail {
	f := fail(cause, format, args...)
	f.effect = true
	return f
}

func (f *linuxFail) response() Response {
	return Response{Cause: f.cause, Message: f.msg, EffectPossible: f.effect}
}

// linuxTrace writes one decision-point line to the helper's stderr. The host
// keeps that stream only for a failing helper or when the computer debug module
// is on (worker_diagnostics.go), so ordinary calls stay quiet.
func linuxTrace(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "computer-linux: "+format+"\n", args...)
}

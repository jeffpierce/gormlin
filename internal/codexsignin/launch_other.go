//go:build !windows && !darwin && !linux

package codexsignin

import "context"

// Launch refuses where the product has no documented visible terminal
// launcher. It never substitutes a hidden process for a window the operator
// must see; the refusal names the command to run by hand instead.
func Launch(context.Context, Plan) error {
	return refuse(CauseLauncherAbsent, nil)
}

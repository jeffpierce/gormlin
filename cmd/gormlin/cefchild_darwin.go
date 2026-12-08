//go:build darwin

package main

import cef "github.com/jeffpierce/gormlin/internal/browser/cef"

// macOS helpers are classified by the very function shim_bootstrap uses (a
// --type= switch, or " Helper" in argv[0]), so Go and C can never disagree
// about whether this process is a helper.
func isCEFChildProcess() bool { return cef.IsHelperProcess() }

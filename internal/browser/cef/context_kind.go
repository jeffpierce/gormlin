//go:build windows || darwin || linux

package cef

/*
#include "shim_context_kind.h"
*/
import "C"

// ContextKindShell is the Gormlin UI's request context (shim_context_kind.h).
// Event.ContextKind carries a kind; a page tab is tested with
// ContextKindIsPage, never a digit.
const ContextKindShell = int(C.SHIM_CONTEXT_SHELL)

// ContextKindIsPage reports an operator tab showing web content (content or
// secure), the shim's own shim_kind_is_page.
func ContextKindIsPage(kind int) bool {
	return C.shim_kind_is_page(C.int(kind)) != 0
}

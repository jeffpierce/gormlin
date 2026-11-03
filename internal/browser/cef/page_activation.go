//go:build windows || darwin || linux

package cef

// EventPageActivated is SHIM_EV_PAGE_ACTIVATED (shim_page_activation.h): the
// operator pressed a mouse button in a content tab's page, or the system
// focused it. Event.PageActivation names which; nothing else is carried.
const EventPageActivated EventKind = 25

// Page activation causes, the spelling the bridge event carries.
const (
	PageActivatedPointerDown = "pointer_down"
	PageActivatedFocus       = "focus"
)

func pageActivationCause(aux int64) string {
	switch aux {
	case 1:
		return PageActivatedPointerDown
	case 2:
		return PageActivatedFocus
	default:
		return rawCode("page_activation", int(aux))
	}
}

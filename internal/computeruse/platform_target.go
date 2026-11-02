package computeruse

import "runtime"

func desktopTarget() string {
	switch runtime.GOOS {
	case "windows":
		return "Windows desktop"
	case "darwin":
		return "macOS desktop"
	case "linux":
		return "Linux X11 desktop"
	default:
		return "Current desktop"
	}
}

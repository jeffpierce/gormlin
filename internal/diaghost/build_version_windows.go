//go:build windows

package diaghost

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func platformVersion() string {
	version := windows.RtlGetVersion()
	if version == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", version.MajorVersion, version.MinorVersion, version.BuildNumber)
}

//go:build windows

package pathid

import "golang.org/x/sys/windows"

func volumeOf(folder string) (uint64, error) {
	file, err := lookAt(folder)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return 0, err
	}
	return uint64(info.VolumeSerialNumber), nil
}

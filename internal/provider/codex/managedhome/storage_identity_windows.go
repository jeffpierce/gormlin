//go:build windows

package managedhome

import "golang.org/x/sys/windows"

func observeHomeDirectory(path string) (directoryIdentity, error) {
	if err := nativeHomeDirectory(path); err != nil {
		return directoryIdentity{}, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return directoryIdentity{}, err
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return directoryIdentity{}, err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return directoryIdentity{}, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return directoryIdentity{}, resourceFailure("home_path_unsafe")
	}
	return directoryIdentity{device: uint64(info.VolumeSerialNumber), file: uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow), valid: true}, nil
}

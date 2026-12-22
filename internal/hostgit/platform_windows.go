package hostgit

import (
	"encoding/binary"
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"golang.org/x/sys/windows"
)

// ownTree keeps git windowless, and ends everything it started with it when
// the command is cancelled or times out.
func ownTree(cmd *procspawn.Cmd) {
	hidden := &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	cmd.SysProcAttr = hidden
	cmd.Cancel = func() error {
		kill := procspawn.Command("taskkill.exe", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F")
		kill.SysProcAttr = hidden
		if err := kill.Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}

// linkDir makes a junction, which needs no privilege. A folder on another
// machine can only be reached by a symbolic link, which may need one.
func linkDir(target, link string) error {
	if strings.HasPrefix(target, `\\`) {
		return os.Symlink(target, link)
	}
	if err := os.Mkdir(link, 0o700); err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(link)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	substitute := `\??\` + target
	paths := []byte{}
	lengths := make([]uint16, 0, 4) // offset and length of each name
	for _, path := range []string{substitute, target} {
		units, err := windows.UTF16FromString(path)
		if err != nil {
			return err
		}
		lengths = append(lengths, uint16(len(paths)), uint16(2*(len(units)-1)))
		for _, unit := range units {
			paths = binary.LittleEndian.AppendUint16(paths, unit)
		}
	}
	data := binary.LittleEndian.AppendUint32(nil, windows.IO_REPARSE_TAG_MOUNT_POINT)
	data = binary.LittleEndian.AppendUint16(data, uint16(8+len(paths)))
	data = binary.LittleEndian.AppendUint16(data, 0)
	for _, length := range lengths {
		data = binary.LittleEndian.AppendUint16(data, length)
	}
	data = append(data, paths...)
	var returned uint32
	return windows.DeviceIoControl(handle, windows.FSCTL_SET_REPARSE_POINT, &data[0], uint32(len(data)), nil, 0, &returned, nil)
}

func openNoWait(path string) (*os.File, error) { return os.Open(path) }

func sameDevice(os.FileInfo, os.FileInfo) bool { return true }

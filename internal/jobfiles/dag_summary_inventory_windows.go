package jobfiles

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// Query file identities from the directory handle. An open handle on an
// individual envelope can interfere with the writer's rename on Windows.
func dagSummaryHotFiles(dir string) (map[string][6]uint64, error) {
	files := make(map[string][6]uint64)
	d, err := os.Open(dir)
	if errors.Is(err, os.ErrNotExist) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	defer d.Close()
	handle := windows.Handle(d.Fd())
	var volume windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &volume); err != nil {
		return nil, err
	}
	buf := make([]byte, 64<<10)
	class := uint32(windows.FileIdBothDirectoryRestartInfo)
	for {
		err := windows.GetFileInformationByHandleEx(handle, class, &buf[0], uint32(len(buf)))
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) ||
			(class == windows.FileIdBothDirectoryRestartInfo && errors.Is(err, windows.ERROR_FILE_NOT_FOUND)) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if err := collectDAGSummaryFiles(buf, uint64(volume.VolumeSerialNumber), files); err != nil {
			return nil, err
		}
		class = windows.FileIdBothDirectoryInfo
	}
}

// FILE_ID_BOTH_DIR_INFO provides creation, write and change times, size,
// attributes and file ID. The filename starts at byte 104 in each record.
func collectDAGSummaryFiles(buf []byte, volume uint64, files map[string][6]uint64) error {
	const nameOffset = 104
	le := binary.LittleEndian
	for len(buf) >= nameOffset {
		next := int(le.Uint32(buf))
		nameBytes := int(le.Uint32(buf[60:]))
		end := len(buf)
		if next > 0 {
			end = next
		}
		if next < 0 || end > len(buf) || nameBytes <= 0 || nameBytes%2 != 0 || nameBytes > end-nameOffset {
			break
		}
		wideName := make([]uint16, nameBytes/2)
		for i := range wideName {
			wideName[i] = le.Uint16(buf[nameOffset+i*2:])
		}
		name := string(utf16.Decode(wideName))
		if isDAGSummaryEnvelopeName(name) {
			id := le.Uint64(buf[96:])
			attrs := le.Uint32(buf[56:])
			if id == 0 || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
				return fmt.Errorf("active envelope %q has no reliable file identity", name)
			}
			files[name] = [6]uint64{volume, id, le.Uint64(buf[8:]), le.Uint64(buf[24:]), le.Uint64(buf[32:]), le.Uint64(buf[40:])}
		}
		if next == 0 {
			return nil
		}
		buf = buf[next:]
	}
	return errors.New("invalid active envelope directory metadata")
}

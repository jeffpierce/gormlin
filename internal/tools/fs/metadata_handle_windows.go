package fs

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

const metadataSourceFlags = 0

// carriedAttributes are the attributes given to the replacement; the others
// describe how the old file is stored.
const carriedAttributes = windows.FILE_ATTRIBUTE_READONLY | windows.FILE_ATTRIBUTE_HIDDEN | windows.FILE_ATTRIBUTE_SYSTEM |
	windows.FILE_ATTRIBUTE_ARCHIVE | windows.FILE_ATTRIBUTE_NOT_CONTENT_INDEXED

// copyMetadata gives the open stage what ReplaceFile keeps of the file it
// replaces: owner, group, DACL, named streams, compression, attributes and
// creation time. ReplaceFile takes only path names, so a replacement made in an
// open folder does the same through the two open files.
func copyMetadata(src, dst *os.File) error {
	var from, to windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(src.Fd()), &from); err != nil {
		return fmt.Errorf("read attributes: %w", err)
	}
	if err := windows.GetFileInformationByHandle(windows.Handle(dst.Fd()), &to); err != nil {
		return fmt.Errorf("read stage attributes: %w", err)
	}
	if from.FileAttributes&windows.FILE_ATTRIBUTE_ENCRYPTED != 0 && to.FileAttributes&windows.FILE_ATTRIBUTE_ENCRYPTED == 0 {
		return errors.New("the file is encrypted (EFS) and its folder is not, so the replacement would not be encrypted; the file is unchanged")
	}
	if err := copyStreams(src, dst); err != nil {
		return err
	}
	if (from.FileAttributes^to.FileAttributes)&windows.FILE_ATTRIBUTE_COMPRESSED != 0 {
		format := uint16(0) // COMPRESSION_FORMAT_NONE
		if from.FileAttributes&windows.FILE_ATTRIBUTE_COMPRESSED != 0 {
			format = 1 // COMPRESSION_FORMAT_DEFAULT
		}
		var returned uint32
		if err := windows.DeviceIoControl(windows.Handle(dst.Fd()), windows.FSCTL_SET_COMPRESSION, (*byte)(unsafe.Pointer(&format)), 2, nil, 0, &returned, nil); err != nil {
			return fmt.Errorf("copy compression: %w", err)
		}
	}
	// FILE_BASIC_INFO: creation, access, write and change time, attributes.
	// Zero leaves a time as it is.
	var basic [5]uint64
	basic[0] = uint64(from.CreationTime.HighDateTime)<<32 | uint64(from.CreationTime.LowDateTime)
	basic[4] = windows.FILE_ATTRIBUTE_NORMAL
	if carried := from.FileAttributes & carriedAttributes; carried != 0 {
		basic[4] = uint64(carried)
	}
	if err := windows.SetFileInformationByHandle(windows.Handle(dst.Fd()), windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic[0])), 40); err != nil {
		return fmt.Errorf("copy attributes: %w", err)
	}
	return copySecurity(src, dst)
}

func copySecurity(src, dst *os.File) error {
	flags := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION | windows.GROUP_SECURITY_INFORMATION | windows.DACL_SECURITY_INFORMATION)
	want, err := windows.GetSecurityInfo(windows.Handle(src.Fd()), windows.SE_FILE_OBJECT, flags)
	if err != nil {
		return fmt.Errorf("read security: %w", err)
	}
	have, err := windows.GetSecurityInfo(windows.Handle(dst.Fd()), windows.SE_FILE_OBJECT, flags)
	if err != nil {
		return fmt.Errorf("read stage security: %w", err)
	}
	if want.String() == have.String() {
		return nil
	}
	access := uint32(windows.WRITE_DAC)
	if sameOwners(want, have) {
		flags = windows.DACL_SECURITY_INFORMATION
	} else {
		access |= windows.WRITE_OWNER
	}
	control, _, err := want.Control()
	if err != nil {
		return err
	}
	if control&windows.SE_DACL_PROTECTED != 0 {
		flags |= windows.PROTECTED_DACL_SECURITY_INFORMATION
	} else {
		flags |= windows.UNPROTECTED_DACL_SECURITY_INFORMATION
	}
	if control&windows.SE_DACL_AUTO_INHERITED != 0 {
		// Asked for again, or the system clears the mark.
		again := windows.SECURITY_DESCRIPTOR_CONTROL(windows.SE_DACL_AUTO_INHERIT_REQ)
		if err := want.SetControl(again, again); err != nil {
			return fmt.Errorf("copy security: %w", err)
		}
	}
	// The stage is open to write its bytes; its security needs other access.
	// An empty name opens the same file again, not whatever has its name.
	handle, err := openAt(dst, "", access, windows.FILE_OPEN)
	if err != nil {
		return fmt.Errorf("open stage security: %w", err)
	}
	defer handle.Close()
	if err := windows.SetKernelObjectSecurity(windows.Handle(handle.Fd()), flags, want); err != nil {
		return fmt.Errorf("copy security: %w", err)
	}
	return nil
}

func sameOwners(a, b *windows.SECURITY_DESCRIPTOR) bool {
	aOwner, _, aErr := a.Owner()
	bOwner, _, bErr := b.Owner()
	aGroup, _, aGroupErr := a.Group()
	bGroup, _, bGroupErr := b.Group()
	return errors.Join(aErr, bErr, aGroupErr, bGroupErr) == nil && aOwner != nil && bOwner != nil && aGroup != nil && bGroup != nil &&
		aOwner.Equals(bOwner) && aGroup.Equals(bGroup)
}

// copyStreams copies every named stream of the open file src to dst.
func copyStreams(src, dst *os.File) error {
	names, err := streamNames(src)
	if err != nil {
		return fmt.Errorf("list named streams: %w", err)
	}
	for _, name := range names {
		if err := copyStream(src, dst, name); err != nil {
			return fmt.Errorf("copy named stream %q: %w", name, err)
		}
	}
	return nil
}

func copyStream(src, dst *os.File, name string) error {
	from, err := openAt(src, name, windows.FILE_GENERIC_READ, windows.FILE_OPEN)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := openAt(dst, name, windows.FILE_GENERIC_WRITE, windows.FILE_OVERWRITE_IF)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	return errors.Join(err, to.Close())
}

// streamNames reads FILE_STREAM_INFO entries: offset of the next one, name
// length in bytes, size and allocation (8 bytes each), name. The file's own
// bytes are the stream "::$DATA", which is not named.
func streamNames(file *os.File) ([]string, error) {
	for size := 4 << 10; ; size *= 4 {
		words := make([]uint64, size/8)
		buffer := unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), size)
		err := windows.GetFileInformationByHandleEx(windows.Handle(file.Fd()), windows.FileStreamInfo, &buffer[0], uint32(size))
		if errors.Is(err, windows.ERROR_MORE_DATA) && size < 16<<20 {
			continue
		}
		if errors.Is(err, windows.ERROR_HANDLE_EOF) || errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) {
			return nil, nil // no streams, or a file system that has none
		}
		if err != nil {
			return nil, err
		}
		names := []string{}
		for {
			length := binary.LittleEndian.Uint32(buffer[4:])
			units := make([]uint16, length/2)
			for i := range units {
				units[i] = binary.LittleEndian.Uint16(buffer[24+2*i:])
			}
			if name := windows.UTF16ToString(units); name != "::$DATA" {
				names = append(names, name)
			}
			next := binary.LittleEndian.Uint32(buffer)
			if next == 0 {
				return names, nil
			}
			buffer = buffer[next:]
		}
	}
}

// openAt opens a stream of the open file, or with no name the file itself.
func openAt(file *os.File, name string, access, disposition uint32) (*os.File, error) {
	object, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attributes := &windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(file.Fd()), ObjectName: object, Attributes: windows.OBJ_CASE_INSENSITIVE}
	attributes.Length = uint32(unsafe.Sizeof(*attributes))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, access|windows.SYNCHRONIZE, attributes, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, disposition,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(handle), file.Name()+name), nil
}

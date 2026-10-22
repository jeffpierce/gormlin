package fs

import "testing"

// Text that Windows tools commonly write must not be refused as binary:
// PowerShell ">" output is UTF-16LE with a BOM, and legacy tools write
// Windows-1252. Real binaries still are.
func TestReadBinaryDetectionKeepsWindowsText(t *testing.T) {
	utf16le := []byte{0xFF, 0xFE, 'h', 0, 'i', 0, '\n', 0}
	decoded, encoding, ok := decodeUTF16Text(utf16le)
	if !ok || encoding != "utf-16le" || string(decoded) != "hi\n" {
		t.Fatalf("utf-16le decode = %q %q %v", decoded, encoding, ok)
	}
	if _, _, binary := detectBinary("out.txt", decoded); binary {
		t.Fatalf("decoded UTF-16 text was called binary")
	}
	latin1 := []byte("caf\xe9,na\xefve\r\nr\xe9sum\xe9\r\n")
	if kind, cause, binary := detectBinary("legacy.csv", latin1); binary {
		t.Fatalf("Windows-1252 text called binary (%s, %s)", kind, cause)
	}
	if _, cause, binary := detectBinary("report.pdf", []byte("%PDF-1.7\n")); !binary || cause != "recognized_magic_number" {
		t.Fatalf("PDF not refused by magic number: %s %v", cause, binary)
	}
	if _, cause, binary := detectBinary("blob.dat", []byte{0x01, 0x02, 0x00, 0x03}); !binary || cause != "nul_byte" {
		t.Fatalf("NUL-bearing data not refused: %s %v", cause, binary)
	}
}

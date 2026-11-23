package conversation

import (
	"bytes"
	"io"
	"os"
)

// transcriptMentions reports whether the file at path may contain needle. It is
// false only when it read the whole file and the needle's bytes are not in it.
// Any other outcome (the file is gone, a read failed, the needle could be
// written escaped in JSON) is true, so the caller's full read decides and
// reports the real error.
//
// The needle is looked for as written. A command id is stored in transcript
// JSON by json.Marshal, which writes plain ASCII ids byte for byte; an id with a
// character it would escape (quote, backslash, <, >, &, a control or non-ASCII
// character) is never skipped.
func transcriptMentions(path, needle string) bool {
	if needle == "" {
		return true
	}
	for i := 0; i < len(needle); i++ {
		c := needle[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return true
		}
	}
	file, err := os.Open(path)
	if err != nil {
		return true
	}
	defer file.Close()
	workReplayOpens.Add(1)
	want := []byte(needle)
	buf := make([]byte, 1<<20)
	kept := 0 // bytes at the front of buf carried over from the previous read
	for {
		n, err := file.Read(buf[kept:])
		window := buf[:kept+n]
		if bytes.Contains(window, want) {
			return true
		}
		if err == io.EOF {
			return false
		}
		if err != nil {
			return true
		}
		kept = min(len(want)-1, len(window))
		copy(buf, window[len(window)-kept:])
	}
}

package conversation

import (
	"bytes"
	"io"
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
	mentions, _ := transcriptMentionsIn(path, needle)
	return mentions
}

// transcriptMentionsIn is transcriptMentions that also says whether it read the transcript's compressed
// archive form (transcript_gzip.go), which it does when there is no plain file: an archived conversation's
// commands are looked up like an active one's, through a gzip reader, so none is skipped for being archived.
func transcriptMentionsIn(path, needle string) (mentions, compressed bool) {
	if needle == "" {
		return true, false
	}
	for i := 0; i < len(needle); i++ {
		c := needle[i]
		if c < 0x20 || c >= 0x7f || c == '"' || c == '\\' || c == '<' || c == '>' || c == '&' {
			return true, false
		}
	}
	file, compressed, err := openTranscriptStream(path)
	if err != nil {
		return true, compressed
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
			return true, compressed
		}
		if err == io.EOF {
			return false, compressed
		}
		if err != nil {
			return true, compressed
		}
		kept = min(len(want)-1, len(window))
		copy(buf, window[len(window)-kept:])
	}
}

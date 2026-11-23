package jobfiles

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
)

// readEnvelopeHeader decodes the envelope fields in front of "body" and stops
// there, so a scan that wants only the kind and state of a job of another kind
// reads the first few KB of its file, not the whole body (a child job is about
// 1 MB; some goal and DAG files are 16 MB). The writer encodes Body
// last; a file that has it earlier is read through it, which only costs more.
// The returned Job has no Body. The rest of the file is not validated.
func readEnvelopeHeader(r io.Reader) (Job, error) {
	dec := json.NewDecoder(bufio.NewReaderSize(r, 32<<10))
	if err := expectDelim(dec, '{'); err != nil {
		return Job{}, err
	}
	fields := make(map[string]json.RawMessage, 9)
	for dec.More() {
		key, err := nextKey(dec)
		if err != nil {
			return Job{}, err
		}
		_, haveID := fields["id"]
		_, haveKind := fields["kind"]
		_, haveState := fields["state"]
		if key == "body" && haveID && haveKind && haveState {
			break
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return Job{}, fmt.Errorf("envelope field %q: %w", key, err)
		}
		if key != "body" {
			fields[key] = value
		}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return Job{}, err
	}
	var job Job
	if err := json.Unmarshal(raw, &job); err != nil {
		return Job{}, err
	}
	return job, nil
}

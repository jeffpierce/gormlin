package conversation

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The first work admission names the operation whose usage belongs to the
// child. Its operation differs from the assignment's creation operation.
// Recovery needs neither later turns nor the current context window.
func (f *TranscriptFiles) goalChildInvocation(ctx context.Context, child seam.ChildAdmission) (seam.OpaqueID, error) {
	id := string(child.Child.ConversationID)
	path, _, err := f.path(id)
	if err != nil {
		return "", err
	}
	file, _, err := openTranscriptScanStream(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	bounded := &io.LimitedReader{R: file, N: windowHeadMaxBytes}
	reader := bufio.NewReader(bounded)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		head, _ := reader.Peek(512)
		kind := lineKind(head)
		if kind == "message" || kind == "result" {
			break
		}
		raw, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			if bounded.N == 0 {
				return "", fmt.Errorf("conversation %s: opening admission exceeds %d bytes", id, windowHeadMaxBytes)
			}
			break
		}
		if err != nil {
			return "", err
		}
		if kind != "admission" {
			continue
		}
		var row struct {
			OperationID seam.OpaqueID       `json:"operation_id"`
			Origin      seam.AcceptedOrigin `json:"origin"`
		}
		if err := json.Unmarshal(raw, &row); err != nil {
			return "", fmt.Errorf("read opening admission of %s: %w", id, err)
		}
		if row.Origin.Work != nil && row.Origin.Work.WorkOriginID == child.WorkOriginID && row.OperationID != "" {
			return row.OperationID, nil
		}
	}
	return "", producerUnavailable("goal_child_invocation_not_retained")
}

func lineKind(line []byte) string {
	head := line[:min(len(line), 512)]
	const key = `"kind":"`
	at := bytes.Index(head, []byte(key))
	if at < 0 {
		return ""
	}
	rest := head[at+len(key):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return string(rest[:end])
}

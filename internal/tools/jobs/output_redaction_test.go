package jobs

import (
	"bytes"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRedactOutputPageProtectsRetainedExecTranscript(t *testing.T) {
	secret := []byte("OPENAI_API_KEY=sk-proj-abcdefghijklmnopqrstuvwxyz")
	secretTail := []byte("1234567890")
	page := seam.JobOutputPage{
		RequestedCursor: 100,
		NextCursor:      100 + int64(len(secret)+len(secretTail)),
		Parts: []seam.JobOutputPart{
			{Start: 100, End: 100 + int64(len(secret)), Source: seam.JobStdout, Data: secret},
			{Start: 100 + int64(len(secret)), End: 100 + int64(len(secret)+len(secretTail)), Source: seam.JobStdout, Data: secretTail},
		},
	}

	projected, count := redactOutputPage(page)
	if count != 1 || projected.RedactedCredentialValues != 1 {
		t.Fatalf("redactions = %d, reply count = %d; want 1", count, projected.RedactedCredentialValues)
	}
	joined := append(append([]byte(nil), partBytes(projected.Parts[0])...), partBytes(projected.Parts[1])...)
	if bytes.Contains(joined, []byte("sk-proj-abcdefghijklmnopqrstuvwxyz1234567890")) {
		t.Fatal("credential-shaped value reached the jobs output projection")
	}
	if !bytes.Contains(append(append([]byte(nil), page.Parts[0].Data...), page.Parts[1].Data...), []byte("sk-proj-abcdefghijklmnopqrstuvwxyz1234567890")) {
		t.Fatal("projection mutated the retained authority page")
	}
	if projected.NextCursor != page.NextCursor || projected.Parts[0].Start != page.Parts[0].Start || projected.Parts[1].End != page.Parts[1].End || len(partBytes(projected.Parts[0])) != len(page.Parts[0].Data) || len(partBytes(projected.Parts[1])) != len(page.Parts[1].Data) {
		t.Fatal("redaction changed source byte cursors")
	}
	if !strings.Contains(projected.RedactionNotice, "Output byte offsets") {
		t.Fatal("redaction notice does not explain source byte offsets")
	}
}

// partBytes is what the model reads of a part: its text, or its base64 bytes.
func partBytes(part outputPart) []byte {
	if part.TextUTF8 != nil {
		return []byte(*part.TextUTF8)
	}
	return part.Data
}

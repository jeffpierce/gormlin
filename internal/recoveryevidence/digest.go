package recoveryevidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Digest canonicalizes the reviewed provider evidence and projected response.
// Ordered item and content arrays remain ordered; JSON object key order is
// normalized before hashing.
func Digest(recovered seam.RecoveredProviderResponse) (string, error) {
	raw, err := json.Marshal(struct {
		Items    []json.RawMessage
		Response *seam.Content
	}{recovered.Items, recovered.Response})
	if err != nil {
		return "", err
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256(canonical)), nil
}

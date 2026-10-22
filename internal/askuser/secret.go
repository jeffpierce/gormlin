package askuser

import (
	"crypto/sha256"
	"encoding/json"
)

// A secret command retry compares a private digest instead of retaining the
// plaintext answer. This digest is local ephemeral state and is never exposed.
func answerDigest(answer Answer) [32]byte {
	encoded, _ := json.Marshal(answer)
	return sha256.Sum256(encoded)
}

func sameRecordAnswer(r *record, answer Answer) bool {
	if r.question.Secret {
		return r.reply.CommandID == answer.CommandID && r.digest == answerDigest(answer)
	}
	return sameAnswer(r.reply, answer)
}

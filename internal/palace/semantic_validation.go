package palace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type semanticEmbedDigestInput struct {
	CommandID, Database, ExpectedUpdatedAt string
	MemoryID                               int64
}

func semanticEmbedDigest(in seam.PalaceEmbedRequest) string {
	raw, _ := json.Marshal(semanticEmbedDigestInput{in.CommandID, in.Database, in.ExpectedUpdatedAt, in.MemoryID})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validSemanticEmbed(in seam.PalaceEmbedRequest) error {
	if in.CommandID == "" || len([]byte(in.CommandID)) > maxMemoryCommandID || !utf8.ValidString(in.CommandID) ||
		in.Database == "" || !validName(in.Database) || len([]byte(in.Database)) > maxInstructionDatabase || !utf8.ValidString(in.Database) ||
		in.MemoryID < 1 || in.ExpectedUpdatedAt == "" || len([]byte(in.ExpectedUpdatedAt)) > maxInstructionRevision || !utf8.ValidString(in.ExpectedUpdatedAt) {
		return errors.New("embed command, database, memory, or version is invalid")
	}
	return nil
}

func validSemanticQuery(in seam.PalaceSemanticQuery) error {
	if in.Database == "" || !validName(in.Database) || len([]byte(in.Database)) > maxInstructionDatabase || !utf8.ValidString(in.Database) ||
		!utf8.ValidString(in.Text) || len([]byte(in.Text)) == 0 || len([]byte(in.Text)) > 4096 {
		return errors.New("semantic query text or database is invalid")
	}
	if strings.TrimSpace(in.Text) == "" {
		return errors.New("semantic query text is blank")
	}
	if in.Archive != "" && in.Archive != "active" && in.Archive != "archived" && in.Archive != "all" {
		return errors.New("semantic archive filter is invalid")
	}
	if in.Limit < 0 || in.Limit > 100 {
		return errors.New("semantic query limit is invalid")
	}
	return nil
}

func semanticError(code seam.Code, phase seam.Phase, retry seam.Retryability, message, cause string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: cause, Message: cause}}
}

func (s *Store) semanticDiagnostic(level, message string, args ...any) {
	if s == nil || s.log == nil {
		return
	}
	args = append([]any{"module", "palace", "receipt", true}, args...)
	if level == "error" {
		s.log.Warn(message, args...)
		return
	}
	s.log.Info(message, args...)
}

package readsnap

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// Cursor wire format, version 1:
//
//	"rs1." + base64url(JSON payload) + "." + base64url(HMAC-SHA256(payload)[:16])
//
// The payload binds the store instance, snapshot id, kind, owner, position,
// direction and page limit. The HMAC key is random per Store, so a cursor cannot
// be edited, and one minted by an earlier process is recognised as foreign.
const (
	cursorPrefix  = "rs"
	cursorVersion = "1"
	macBytes      = 16
)

// Direction of a cursor page: forward pages start at the position, backward
// pages end at it. Backward pages are what prev_cursor and from_end use, so a
// walk back to position 0 tiles the content exactly.
const (
	dirForward  = "f"
	dirBackward = "b"
)

type cursorPayload struct {
	Instance string `json:"i"`
	Snapshot string `json:"s"`
	Kind     string `json:"k"`
	Owner    string `json:"o"`
	Pos      int    `json:"p"`
	Dir      string `json:"d"`
	Limit    int    `json:"n"`
}

func (s *Store) mint(p cursorPayload) string {
	p.Instance = s.instance
	body, _ := json.Marshal(p) // fixed struct of strings and ints: cannot fail
	mac := hmac.New(sha256.New, s.key)
	mac.Write(body)
	enc := base64.RawURLEncoding
	return cursorPrefix + cursorVersion + "." + enc.EncodeToString(body) + "." + enc.EncodeToString(mac.Sum(nil)[:macBytes])
}

// parse checks the cursor's shape, version, store instance and signature, and
// that it was minted for this owner and kind. It does not look up the snapshot.
func (s *Store) parse(cursor, owner, kind string) (cursorPayload, *Error) {
	var p cursorPayload
	parts := strings.Split(cursor, ".")
	if len(parts) != 3 || !strings.HasPrefix(parts[0], cursorPrefix) {
		return p, invalid(InvalidMalformed)
	}
	if parts[0] != cursorPrefix+cursorVersion {
		return p, invalid(InvalidVersion)
	}
	// Strict: a non-canonical encoding (nonzero padding bits in the last
	// character) is malformed, so an edited cursor never decodes to the bytes
	// it was minted with. Lenient decoding let 'w'->'x' at the end of the
	// signature pass (readpage review a2).
	enc := base64.RawURLEncoding.Strict()
	body, err := enc.DecodeString(parts[1])
	if err != nil {
		return p, invalid(InvalidMalformed)
	}
	sig, err := enc.DecodeString(parts[2])
	if err != nil || len(sig) != macBytes {
		return p, invalid(InvalidMalformed)
	}
	if err := json.Unmarshal(body, &p); err != nil || p.Snapshot == "" ||
		(p.Dir != dirForward && p.Dir != dirBackward) {
		return cursorPayload{}, invalid(InvalidMalformed)
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write(body)
	if !hmac.Equal(sig, mac.Sum(nil)[:macBytes]) {
		if p.Instance != s.instance {
			return p, invalid(InvalidForeignStore)
		}
		return p, invalid(InvalidSignature)
	}
	if p.Owner != owner {
		return p, invalid(InvalidWrongOwner)
	}
	if p.Kind != kind {
		return p, invalid(InvalidWrongKind)
	}
	if p.Pos < 0 || p.Limit < 0 {
		return p, invalid(InvalidPosition)
	}
	return p, nil
}

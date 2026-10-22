package seam

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const CodexSubjectNamespace = "openai.chatgpt.account"

// NativeHomeAffinity binds persistent native storage to an exact Gormlin account.
// It contains no vendor subject, token, profile path or credential generation.
type NativeHomeAffinity struct {
	LayoutVersion uint32   `json:"layout_version"`
	HomeID        string   `json:"home_id"`
	AccountID     OpaqueID `json:"account_id"`
	Namespace     string   `json:"namespace"`
	PinID         string   `json:"pin_id,omitempty"`
	PinRevision   int64    `json:"pin_revision,omitempty"`
}

func NewCodexNativeHomeAffinity(account OpaqueID, pinID string, revision int64) (NativeHomeAffinity, error) {
	if !nativeID(string(account)) || !nativeID(pinID) || revision <= 0 {
		return NativeHomeAffinity{}, errors.New("native home affinity invalid")
	}
	h := sha256.New()
	h.Write([]byte("gormlin.codex.native-home.v1\x00"))
	for _, value := range []string{string(account), CodexSubjectNamespace, pinID} {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		h.Write(length[:])
		h.Write([]byte(value))
	}
	var rev [8]byte
	binary.BigEndian.PutUint64(rev[:], uint64(revision))
	h.Write(rev[:])
	return NativeHomeAffinity{LayoutVersion: 1, HomeID: hex.EncodeToString(h.Sum(nil)), AccountID: account, Namespace: CodexSubjectNamespace, PinID: pinID, PinRevision: revision}, nil
}

// NewCodexNativeHomeAffinity retains exact v1 construction for historical
// receipts and home lookup. Current preparation uses NewCodexAccountHomeAffinity.
func (a NativeHomeAffinity) Validate() error {
	var expected NativeHomeAffinity
	var err error
	if a.LayoutVersion == 2 {
		expected, err = NewCodexAccountHomeAffinity(a.AccountID)
	} else {
		expected, err = NewCodexNativeHomeAffinity(a.AccountID, a.PinID, a.PinRevision)
	}
	if err != nil || a != expected {
		return errors.New("native home affinity invalid")
	}
	return nil
}

func nativeID(value string) bool {
	return value != "" && len(value) <= 256 && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

// NativeHomeProvider reports the immutable home owned by a managed adapter.
type NativeHomeProvider interface{ NativeHomeAffinity() NativeHomeAffinity }

// IsZero distinguishes historical/legacy absence from malformed managed identity.
func (a NativeHomeAffinity) IsZero() bool { return a == (NativeHomeAffinity{}) }

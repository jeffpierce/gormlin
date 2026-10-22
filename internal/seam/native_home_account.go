package seam

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
)

// NewCodexAccountHomeAffinity is stable across credential rotation and vendor
// subject changes. The current home owner requires no durable subject pin.
func NewCodexAccountHomeAffinity(account OpaqueID) (NativeHomeAffinity, error) {
	if !nativeID(string(account)) {
		return NativeHomeAffinity{}, errors.New("native home account invalid")
	}
	h := sha256.New()
	h.Write([]byte("gormlin.codex.native-home.v2\x00"))
	for _, value := range []string{string(account), CodexSubjectNamespace} {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(value)))
		h.Write(length[:])
		h.Write([]byte(value))
	}
	return NativeHomeAffinity{LayoutVersion: 2, HomeID: hex.EncodeToString(h.Sum(nil)), AccountID: account, Namespace: CodexSubjectNamespace}, nil
}

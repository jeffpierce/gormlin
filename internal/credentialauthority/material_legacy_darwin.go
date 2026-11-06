//go:build darwin && cgo

package credentialauthority

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdint.h>
#include <string.h>

static OSStatus legacy_material_key_read(uint8_t out[32], int allow_prompt) {
    CFMutableDictionaryRef q = CFDictionaryCreateMutable(kCFAllocatorDefault, 0,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    if (!q) return errSecAllocate;
    CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
    CFDictionarySetValue(q, kSecAttrService, CFSTR("com.spectrumgamecreations.gormlin.provider-material.v1"));
    CFDictionarySetValue(q, kSecAttrAccount, CFSTR("local-protection-key"));
    CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
    CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
    if (!allow_prompt) {
        CFDictionarySetValue(q, kSecUseAuthenticationUI, kSecUseAuthenticationUIFail);
    }
    CFTypeRef result = NULL;
    OSStatus status = SecItemCopyMatching(q, &result);
    CFRelease(q);
    if (status == errSecSuccess) {
        if (!result || CFGetTypeID(result) != CFDataGetTypeID() || CFDataGetLength((CFDataRef)result) != 32) {
            status = errSecDecode;
        } else {
            memcpy(out, CFDataGetBytePtr((CFDataRef)result), 32);
        }
    }
    if (result) CFRelease(result);
    return status;
}
*/
import "C"

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"log/slog"
	"strconv"
	"sync"
	"time"
	"unsafe"
)

var legacyMaterialDenials sync.Map // SHA-256(blob) -> suppress repeated prompts, never suppress reads.

func recoverLegacyProviderMaterial(value []byte) ([]byte, error) {
	prefix := []byte("GORMKC1")
	if len(value) < len(prefix) || string(value[:len(prefix)]) != string(prefix) {
		return nil, &LegacyMaterialError{Cause: "legacy_blob_not_mac"}
	}
	digest := sha256.Sum256(value)
	allowPrompt := C.int(1)
	if _, denied := legacyMaterialDenials.Load(digest); denied {
		allowPrompt = 0
	}
	key := make([]byte, 32)
	started := time.Now()
	status := int(C.legacy_material_key_read((*C.uint8_t)(unsafe.Pointer(&key[0])), allowPrompt))
	// The one in-process Keychain read the credential authority makes; the item
	// is not /usr/bin/security's, so a build other than its creator may be asked.
	slog.Default().Info("credential.keychain", "module", "credential", "receipt", true,
		"store", "macOS Keychain", "op", "read", "service", "com.spectrumgamecreations.gormlin.provider-material.v1",
		"account", "local-protection-key", "ms", time.Since(started).Milliseconds(), "status", status,
		"ui_allowed", allowPrompt == 1)
	if status != int(C.errSecSuccess) {
		zeroMaterial(key)
		cause := "legacy_keychain_status_" + statusString(status)
		if status == int(C.errSecItemNotFound) {
			cause = "legacy_key_missing"
		} else if status == int(C.errSecAuthFailed) || status == int(C.errSecInteractionNotAllowed) || status == -128 {
			cause = "legacy_keychain_denied"
			legacyMaterialDenials.Store(digest, struct{}{})
		}
		return nil, &LegacyMaterialError{Cause: cause}
	}
	legacyMaterialDenials.Delete(digest)
	block, err := aes.NewCipher(key)
	zeroMaterial(key)
	if err != nil {
		return nil, &LegacyMaterialError{Cause: "legacy_keychain_unreadable"}
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, &LegacyMaterialError{Cause: "legacy_keychain_unreadable"}
	}
	minimum := len(prefix) + aead.NonceSize() + aead.Overhead()
	if len(value) < minimum {
		return nil, &LegacyMaterialError{Cause: "legacy_blob_unauthentic"}
	}
	nonce := value[len(prefix) : len(prefix)+aead.NonceSize()]
	plain, err := aead.Open(nil, nonce, value[len(prefix)+aead.NonceSize():], prefix)
	if err != nil {
		return nil, &LegacyMaterialError{Cause: "legacy_blob_unauthentic"}
	}
	return plain, nil
}

func statusString(status int) string {
	return strconv.Itoa(status)
}

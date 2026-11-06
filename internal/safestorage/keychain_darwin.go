//go:build darwin

package safestorage

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#include <Security/Security.h>
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

#pragma clang diagnostic ignored "-Wdeprecated-declarations"

// kSecUseAuthenticationUI does not reach the file-based keychain, so UI is
// refused with the legacy process switch for the one call and then restored.
static Boolean ss_ui_begin(int allow_ui) {
    Boolean prev = true;
    SecKeychainGetUserInteractionAllowed(&prev);
    if (!allow_ui) SecKeychainSetUserInteractionAllowed(false);
    return prev;
}

static CFMutableDictionaryRef ss_query(const char* svc, const char* acct) {
    CFMutableDictionaryRef q = CFDictionaryCreateMutable(NULL, 0,
        &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
    CFStringRef s = CFStringCreateWithCString(NULL, svc, kCFStringEncodingUTF8);
    CFStringRef a = CFStringCreateWithCString(NULL, acct, kCFStringEncodingUTF8);
    CFDictionarySetValue(q, kSecClass, kSecClassGenericPassword);
    CFDictionarySetValue(q, kSecAttrService, s);
    CFDictionarySetValue(q, kSecAttrAccount, a);
    CFRelease(s);
    CFRelease(a);
    return q;
}

// The same query Chromium's KeychainV2::FindGenericPassword makes.
static OSStatus ss_read(const char* svc, const char* acct, int allow_ui,
                        uint8_t** out, size_t* out_len) {
    Boolean prev = ss_ui_begin(allow_ui);
    CFMutableDictionaryRef q = ss_query(svc, acct);
    CFDictionarySetValue(q, kSecReturnData, kCFBooleanTrue);
    CFDictionarySetValue(q, kSecMatchLimit, kSecMatchLimitOne);
    CFTypeRef result = NULL;
    OSStatus st = SecItemCopyMatching(q, &result);
    CFRelease(q);
    SecKeychainSetUserInteractionAllowed(prev);
    *out = NULL;
    *out_len = 0;
    if (st == errSecSuccess) {
        if (result == NULL || CFGetTypeID(result) != CFDataGetTypeID()) {
            st = errSecDecode;
        } else {
            CFIndex n = CFDataGetLength((CFDataRef)result);
            *out = malloc(n > 0 ? (size_t)n : 1);
            memcpy(*out, CFDataGetBytePtr((CFDataRef)result), (size_t)n);
            *out_len = (size_t)n;
        }
    }
    if (result) CFRelease(result);
    return st;
}

// Created by this process, so this build is in the item's ACL and partition.
static OSStatus ss_add(const char* svc, const char* acct, const uint8_t* v, size_t n) {
    Boolean prev = ss_ui_begin(0);
    CFMutableDictionaryRef q = ss_query(svc, acct);
    CFStringRef label = CFStringCreateWithCString(NULL, svc, kCFStringEncodingUTF8);
    CFDataRef data = CFDataCreate(NULL, v, (CFIndex)n);
    CFDictionarySetValue(q, kSecAttrLabel, label);
    CFDictionarySetValue(q, kSecValueData, data);
    OSStatus st = SecItemAdd(q, NULL);
    CFRelease(data);
    CFRelease(label);
    CFRelease(q);
    SecKeychainSetUserInteractionAllowed(prev);
    return st;
}

// Deleting needs no decrypt, so an item an earlier build owns goes without UI
// through the legacy API (SecItemDelete refuses it, errSecInvalidOwnerEdit).
static OSStatus ss_delete(const char* svc, const char* acct, int* deleted) {
    Boolean prev = ss_ui_begin(0);
    OSStatus st = errSecSuccess;
    *deleted = 0;
    for (int i = 0; i < 8 && st == errSecSuccess; i++) {
        SecKeychainItemRef item = NULL;
        st = SecKeychainFindGenericPassword(NULL, (UInt32)strlen(svc), svc,
            (UInt32)strlen(acct), acct, NULL, NULL, &item);
        if (st == errSecSuccess) st = SecKeychainItemDelete(item);
        if (item) CFRelease(item);
        if (st == errSecSuccess) (*deleted)++;
    }
    SecKeychainSetUserInteractionAllowed(prev);
    return st == errSecItemNotFound ? errSecSuccess : st;
}

static int ss_self_cdhash(char out[129]) {
    SecCodeRef self = NULL;
    CFDictionaryRef info = NULL;
    int n = 0;
    out[0] = 0;
    if (SecCodeCopySelf(kSecCSDefaultFlags, &self) != errSecSuccess) return 0;
    if (SecCodeCopySigningInformation((SecStaticCodeRef)self, kSecCSSigningInformation, &info) == errSecSuccess) {
        CFDataRef cd = (CFDataRef)CFDictionaryGetValue(info, kSecCodeInfoUnique);
        if (cd && CFGetTypeID(cd) == CFDataGetTypeID()) {
            const UInt8* b = CFDataGetBytePtr(cd);
            CFIndex len = CFDataGetLength(cd);
            for (CFIndex i = 0; i < len && i < 64; i++) n += snprintf(out + n, 129 - n, "%02x", b[i]);
        }
        CFRelease(info);
    }
    CFRelease(self);
    return n;
}
*/
import "C"

import (
	"log/slog"
	"time"
	"unsafe"
)

const (
	statusOK                = 0
	statusNotFound          = -25300 // errSecItemNotFound
	statusAuthFailed        = -25293 // errSecAuthFailed: the ACL or partition wants the user
	statusInteractionDenied = -25308 // errSecInteractionNotAllowed
	statusUserCanceled      = -128   // errSecUserCanceled
)

// access is one Keychain call's observation, for its receipt.
type access struct {
	op, service, account string
	uiAllowed            bool
	status               int
	deleted              int
	ms                   int64
}

func readItem(service, account string, allowUI bool) ([]byte, access) {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	var out *C.uint8_t
	var n C.size_t
	ui := C.int(0)
	if allowUI {
		ui = 1
	}
	started := time.Now()
	st := int(C.ss_read(cs, ca, ui, &out, &n))
	a := access{op: "read", service: service, account: account, uiAllowed: allowUI,
		status: st, ms: time.Since(started).Milliseconds()}
	if out == nil {
		return nil, a
	}
	value := C.GoBytes(unsafe.Pointer(out), C.int(n))
	C.memset(unsafe.Pointer(out), 0, n)
	C.free(unsafe.Pointer(out))
	return value, a
}

func addItem(service, account string, value []byte) access {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	started := time.Now()
	st := int(C.ss_add(cs, ca, (*C.uint8_t)(unsafe.Pointer(&value[0])), C.size_t(len(value))))
	return access{op: "add", service: service, account: account, status: st,
		ms: time.Since(started).Milliseconds()}
}

func deleteItem(service, account string) access {
	cs, ca := C.CString(service), C.CString(account)
	defer C.free(unsafe.Pointer(cs))
	defer C.free(unsafe.Pointer(ca))
	var deleted C.int
	started := time.Now()
	st := int(C.ss_delete(cs, ca, &deleted))
	return access{op: "delete", service: service, account: account, status: st,
		deleted: int(deleted), ms: time.Since(started).Milliseconds()}
}

// selfCDHash is this build's code directory hash, its Keychain identity.
func selfCDHash() string {
	var buf [129]C.char
	if C.ss_self_cdhash(&buf[0]) == 0 {
		return ""
	}
	return C.GoString(&buf[0])
}

// observe writes the access receipt: item, operation, duration, OSStatus and
// whether the Keychain wanted the user. Never the value.
func observe(log *slog.Logger, a access) access {
	result, ui := "error", "unknown"
	switch a.status {
	case statusOK:
		result, ui = "ok", "false"
	case statusNotFound:
		result, ui = "not_found", "false"
	case statusAuthFailed, statusInteractionDenied:
		result, ui = "needs_user", "true"
	case statusUserCanceled:
		result, ui = "user_denied", "true"
	}
	if a.uiAllowed && a.status == statusOK {
		ui = "unknown" // a prompt may have been answered; ms shows it
	}
	attrs := []any{"module", "browser", "receipt", true, "op", a.op, "service", a.service,
		"account", a.account, "ms", a.ms, "status", a.status, "result", result,
		"ui_allowed", a.uiAllowed, "ui_required", ui}
	if a.op == "delete" {
		attrs = append(attrs, "deleted", a.deleted)
	}
	log.Info("browser.safe_storage.keychain", attrs...)
	return a
}

package credentialsource

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"
)

var signInLocks sync.Map // map[store locator]*sync.Mutex; locators never enter logs.

func lockSignInLocator(locator string) func() {
	value, _ := signInLocks.LoadOrStore(locator, &sync.Mutex{})
	mutex := value.(*sync.Mutex)
	mutex.Lock()
	return mutex.Unlock
}

type pendingSignInWrite struct {
	store     signInStore
	data      []byte
	expected  [32]byte
	logger    *slog.Logger
	sourceID  string
	accountID string
	started   bool
}

var pendingSignInWrites = struct {
	sync.Mutex
	byLocator map[string]*pendingSignInWrite
}{byLocator: make(map[string]*pendingSignInWrite)}

func pendingWrite(locator string) *pendingSignInWrite {
	pendingSignInWrites.Lock()
	defer pendingSignInWrites.Unlock()
	return pendingSignInWrites.byLocator[locator]
}

func setPendingWrite(locator string, pending *pendingSignInWrite) bool {
	pendingSignInWrites.Lock()
	defer pendingSignInWrites.Unlock()
	if old := pendingSignInWrites.byLocator[locator]; old != nil && old != pending {
		clear(old.data)
		clear(old.expected[:])
	}
	pendingSignInWrites.byLocator[locator] = pending
	if pending.started {
		return false
	}
	pending.started = true
	return true
}

func clearPendingWrite(locator string, expected *pendingSignInWrite) {
	if expected == nil {
		return
	}
	pendingSignInWrites.Lock()
	defer pendingSignInWrites.Unlock()
	if pendingSignInWrites.byLocator[locator] == expected {
		clear(expected.data)
		clear(expected.expected[:])
		delete(pendingSignInWrites.byLocator, locator)
	}
}

// currentPendingMerge re-reads the selected store while its locator lock is
// held. It preserves fresh surrounding JSON and refuses to replace a source
// whose credential tuple changed after refresh began.
func currentPendingMerge(ctx context.Context, pending *pendingSignInWrite) ([]byte, bool, error) {
	current, err := pending.store.Read(ctx)
	if err != nil {
		return nil, false, err
	}
	defer clear(current)
	version, valid := signInOAuthVersion(current)
	if !valid || version != pending.expected {
		return append([]byte(nil), current...), false, nil
	}
	merged, err := mergePendingSignInDocument(current, pending.data)
	clear(current)
	if err != nil {
		return nil, true, err
	}
	return merged, true, nil
}

func signInOAuthVersion(data []byte) ([32]byte, bool) {
	var document anthropicSignInDocument
	if json.Unmarshal(data, &document) != nil || document.OAuth == nil ||
		document.OAuth.AccessToken == "" {
		return [32]byte{}, false
	}
	version, err := json.Marshal(struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresAt    int64  `json:"expires_at"`
	}{document.OAuth.AccessToken, document.OAuth.RefreshToken, document.OAuth.ExpiresAt})
	if err != nil {
		return [32]byte{}, false
	}
	return sha256.Sum256(version), true
}

func mergePendingSignInDocument(current, pending []byte) ([]byte, error) {
	var currentDocument map[string]json.RawMessage
	var pendingDocument map[string]json.RawMessage
	if json.Unmarshal(current, &currentDocument) != nil || json.Unmarshal(pending, &pendingDocument) != nil {
		return nil, errors.New("Claude sign-in document is not readable JSON")
	}
	var currentOAuth map[string]json.RawMessage
	var pendingOAuth map[string]json.RawMessage
	if json.Unmarshal(currentDocument["claudeAiOauth"], &currentOAuth) != nil ||
		json.Unmarshal(pendingDocument["claudeAiOauth"], &pendingOAuth) != nil || currentOAuth == nil || pendingOAuth == nil {
		return nil, errors.New("Claude OAuth record is unavailable")
	}
	for _, key := range []string{"accessToken", "refreshToken", "expiresAt"} {
		if value := pendingOAuth[key]; len(value) > 0 {
			currentOAuth[key] = append(json.RawMessage(nil), value...)
		}
	}
	mergedOAuth, err := json.Marshal(currentOAuth)
	if err != nil {
		return nil, err
	}
	currentDocument["claudeAiOauth"] = mergedOAuth
	return json.Marshal(currentDocument)
}

func startWriteRetry(locator string, pending *pendingSignInWrite) {
	go func() {
		wait := time.Second
		attempt := 0
		for {
			time.Sleep(wait)
			if pendingWrite(locator) != pending {
				return
			}
			unlock := lockSignInLocator(locator)
			if pendingWrite(locator) != pending {
				unlock()
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			updated, sameSource, err := currentPendingMerge(ctx, pending)
			if err == nil && !sameSource {
				cancel()
				clearPendingWrite(locator, pending)
				clear(updated)
				unlock()
				return
			}
			if err == nil {
				err = pending.store.WriteBack(ctx, updated)
			}
			clear(updated)
			cancel()
			if err == nil {
				clearPendingWrite(locator, pending)
				unlock()
				if pending.logger != nil {
					pending.logger.Info("claude sign-in write-back recovered", "module", "credential", "store", pending.store.Name(), "source_id", pending.sourceID, "account_id", pending.accountID)
				}
				return
			}
			unlock()
			attempt++
			logPendingWriteFailure(pending.logger, pending.store, err, attempt, pending.sourceID, pending.accountID)
			if wait < 30*time.Second {
				wait *= 2
				if wait > 30*time.Second {
					wait = 30 * time.Second
				}
			}
		}
	}()
}

func resolvePendingForRead(ctx context.Context, store signInStore, observed []byte, logger *slog.Logger, sourceID, accountID string) ([]byte, bool) {
	if store == nil {
		return observed, false
	}
	locator := store.Locator()
	pending := pendingWrite(locator)
	if pending == nil {
		return observed, false
	}
	unlock := lockSignInLocator(locator)
	defer unlock()
	if pendingWrite(locator) != pending {
		return observed, false
	}
	updated, sameSource, err := currentPendingMerge(ctx, pending)
	if err == nil && !sameSource {
		clearPendingWrite(locator, pending)
		return updated, true
	}
	if err == nil {
		err = store.WriteBack(ctx, updated)
		if err == nil {
			clearPendingWrite(locator, pending)
			return updated, true
		}
		// The refreshed pair remains the in-process authority for this request.
		clear(updated)
		return append([]byte(nil), pending.data...), true
	}
	clear(updated)
	logPendingWriteFailure(logger, store, err, 1, sourceID, accountID)
	return observed, false
}

func logPendingWriteFailure(logger *slog.Logger, store signInStore, err error, attempt int, sourceID, accountID string) {
	if logger == nil {
		return
	}
	args := []any{"module", "credential", "store", store.Name(), "cause", readCause(err), "attempt", attempt, "source_id", sourceID, "account_id", accountID}
	if exit, ok := credentialReadSecurityExit(err); ok {
		args = append(args, "security_exit", exit)
	}
	warnTransition(logger, "signin-write:"+sourceID+":"+store.Name(), readCause(err), signInWriteRetryMessage(store),
		append(args, "effect", "the refreshed Claude token is held in memory only and will be lost on restart until it is written back")...)
}

func signInWriteRetryMessage(store signInStore) string {
	if store != nil && store.Name() == "keychain" {
		return "claude sign-in keychain write retry"
	}
	return "claude sign-in file write retry"
}

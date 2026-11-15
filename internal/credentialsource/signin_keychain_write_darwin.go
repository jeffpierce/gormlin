//go:build darwin

package credentialsource

import (
	"bytes"
	"context"
)

type keychainSignInStore struct {
	service string
	account string
	dir     string
}

func newKeychainSignInStore(ctx context.Context, dir, service string) (*keychainSignInStore, error) {
	account, err := currentKeychainAccount()
	if err != nil {
		return nil, err
	}
	store := &keychainSignInStore{service: service, account: account, dir: dir}
	present, err := probeClaudeKeychain(ctx, dir)
	if err != nil {
		return nil, err
	}
	if !present {
		return nil, credentialReadFailure(credentialReadFileMissing)
	}
	return store, nil
}

func (s *keychainSignInStore) Locator() string { return "keychain:" + s.service + ":" + s.account }
func (*keychainSignInStore) Name() string      { return "keychain" }

func (s *keychainSignInStore) Read(ctx context.Context) ([]byte, error) {
	stdout := newBoundedCommandOutput(maxCredentialFileBytes + 1)
	_, exit, err := runClaudeSecurity(ctx, s.account, s.service, true, stdout)
	if err != nil {
		clear(stdout.data)
		if exit == 44 {
			return nil, credentialReadFailure(credentialReadFileMissing)
		}
		return nil, err
	}
	if stdout.overflow || !validateSignInPayload(bytes.TrimSuffix(stdout.data, []byte("\n"))) {
		clear(stdout.data)
		return nil, credentialReadFailure(credentialReadFileTooLarge)
	}
	stdout.data = bytes.TrimSuffix(stdout.data, []byte("\n"))
	logKeychainRecovered(ctx)
	return stdout.data, nil
}

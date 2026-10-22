//go:build darwin

package credentialsource

import (
	"bytes"
	"context"
	"encoding/hex"
	"os/exec"

	"github.com/jeffpierce/gormlin/internal/procspawn"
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
	return stdout.data, nil
}

func (s *keychainSignInStore) WriteBack(ctx context.Context, value []byte) error {
	if ctx == nil || ctx.Err() != nil {
		return credentialReadFailure(credentialReadIncomplete)
	}
	if !validateSignInPayload(value) {
		return credentialReadFailure(credentialReadFileTooLarge)
	}
	commandLine := make([]byte, 0, len(s.account)+len(s.service)+hex.EncodedLen(len(value))+80)
	commandLine = append(commandLine, "add-generic-password -U -a "...)
	commandLine = appendSecurityQuoted(commandLine, s.account)
	commandLine = append(commandLine, " -s "...)
	commandLine = appendSecurityQuoted(commandLine, s.service)
	commandLine = append(commandLine, " -X "...)
	encodedStart := len(commandLine)
	commandLine = append(commandLine, make([]byte, hex.EncodedLen(len(value)))...)
	hex.Encode(commandLine[encodedStart:], value)
	commandLine = append(commandLine, "\nquit\n"...)
	stdout := newBoundedCommandOutput(maxSecurityStderr)
	stderr := newBoundedCommandOutput(maxSecurityStderr)
	command := procspawn.CommandContext(ctx, claudeSecurityPath, "-i")
	command.Stdin = bytes.NewReader(commandLine)
	command.Stdout, command.Stderr = stdout, stderr
	err := command.Run()
	clear(stdout.data)
	clear(stderr.data)
	clear(commandLine)
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return credentialReadFailure(credentialReadIncomplete)
	}
	if exit, ok := err.(*exec.ExitError); ok {
		cause := credentialReadKeychainUnreadable
		if exit.ExitCode() == 36 {
			cause = credentialReadKeychainLocked
		} else if exit.ExitCode() == 51 || exit.ExitCode() == 128 {
			cause = credentialReadKeychainDenied
		}
		return credentialReadFailureWithSecurityExit(cause, exit.ExitCode())
	}
	return credentialReadFailure(credentialReadKeychainUnreadable)
}

func appendSecurityQuoted(buffer []byte, value string) []byte {
	buffer = append(buffer, '\'')
	for _, char := range []byte(value) {
		if char == '\'' {
			buffer = append(buffer, '\'', '\\', '\'', '\'')
		} else {
			buffer = append(buffer, byte(char))
		}
	}
	return append(buffer, '\'')
}

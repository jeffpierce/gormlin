//go:build darwin

package credentialsource

import (
	"bytes"
	"context"
	"os/exec"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"os/user"
)

const (
	claudeSecurityPath   = "/usr/bin/security"
	maxSecurityStderr    = 4 * 1024
	maxSecurityProbeData = 1024 * 1024
)

// readClaudeKeychain reads the default Claude Code Keychain item. found=false
// means the item is absent; all other failures carry a closed read cause.
func readClaudeKeychain(ctx context.Context, configDir string) ([]byte, bool, error) {
	service := claudeKeychainService(configDir)
	if service == "" {
		return nil, false, nil
	}
	account, err := currentKeychainAccount()
	if err != nil {
		return nil, false, credentialReadFailure(credentialReadKeychainUnreadable)
	}
	stdout := newBoundedCommandOutput(maxCredentialFileBytes + 1)
	_, exit, err := runClaudeSecurity(ctx, account, service, true, stdout)
	if err != nil {
		clear(stdout.data)
		if exit == 44 {
			return nil, false, nil
		}
		if cause := readCause(err); cause != credentialReadIncomplete {
			logKeychainFailure(ctx, exit, cause)
		}
		return nil, false, err
	}
	if stdout.overflow || int64(len(stdout.data)) > maxCredentialFileBytes {
		clear(stdout.data)
		logKeychainFailure(ctx, 0, credentialReadFileTooLarge)
		return nil, false, credentialReadFailure(credentialReadFileTooLarge)
	}
	stdout.data = bytes.TrimSuffix(stdout.data, []byte("\n"))
	if len(stdout.data) == 0 {
		logKeychainFailure(ctx, 0, credentialReadFileEmpty)
		return nil, false, credentialReadFailure(credentialReadFileEmpty)
	}
	logKeychainRecovered(ctx)
	return stdout.data, true, nil
}

// probeClaudeKeychain uses find-generic-password without -w. It only observes
// the item attributes and never asks security to print the password.
func probeClaudeKeychain(ctx context.Context, configDir string) (bool, error) {
	service := claudeKeychainService(configDir)
	if service == "" {
		return false, nil
	}
	account, err := currentKeychainAccount()
	if err != nil {
		return false, credentialReadFailure(credentialReadKeychainUnreadable)
	}
	stdout := newBoundedCommandOutput(maxSecurityProbeData)
	_, exit, err := runClaudeSecurity(ctx, account, service, false, stdout)
	clear(stdout.data)
	if err == nil {
		return true, nil
	}
	if exit == 44 {
		return false, nil
	}
	if cause := readCause(err); cause != credentialReadIncomplete {
		logKeychainFailure(ctx, exit, cause)
	}
	return false, err
}

func currentKeychainAccount() (string, error) {
	current, err := user.Current()
	if err != nil || current.Username == "" {
		return "", credentialReadFailure(credentialReadKeychainUnreadable)
	}
	return current.Username, nil
}

func runClaudeSecurity(ctx context.Context, account, service string, readPassword bool, stdout *boundedCommandOutput) ([]byte, int, error) {
	if ctx == nil || ctx.Err() != nil {
		return nil, -1, credentialReadFailure(credentialReadIncomplete)
	}
	args := []string{"find-generic-password", "-a", account, "-s", service}
	if readPassword {
		args = append(args, "-w")
	}
	command := procspawn.CommandContext(ctx, claudeSecurityPath, args...)
	command.Stdout = stdout
	stderr := newBoundedCommandOutput(maxSecurityStderr)
	command.Stderr = stderr
	err := command.Run()
	clear(stderr.data)
	if err == nil {
		return nil, 0, nil
	}
	if ctx.Err() != nil {
		return nil, -1, credentialReadFailure(credentialReadIncomplete)
	}
	if exitErr, ok := err.(*exec.ExitError); ok {
		exit := exitErr.ExitCode()
		cause := credentialReadKeychainUnreadable
		switch exit {
		case 36:
			cause = credentialReadKeychainLocked
		case 51, 128:
			cause = credentialReadKeychainDenied
		}
		return nil, exit, credentialReadFailure(cause)
	}
	return nil, -1, credentialReadFailure(credentialReadKeychainUnreadable)
}

type boundedCommandOutput struct {
	data     []byte
	limit    int64
	overflow bool
}

func newBoundedCommandOutput(limit int64) *boundedCommandOutput {
	return &boundedCommandOutput{limit: limit}
}

func (b *boundedCommandOutput) Write(p []byte) (int, error) {
	if b == nil {
		return len(p), nil
	}
	remaining := b.limit - int64(len(b.data))
	if remaining > 0 {
		if int64(len(p)) > remaining {
			b.data = append(b.data, p[:int(remaining)]...)
			b.overflow = true
		} else {
			b.data = append(b.data, p...)
		}
	} else if len(p) > 0 {
		b.overflow = true
	}
	return len(p), nil
}

func logKeychainFailure(ctx context.Context, exit int, cause string) {
	logger, sourceID := credentialReadLogTarget(ctx)
	args := []any{"module", "credential", "cause", cause, "source_id", sourceID}
	if exit >= 0 {
		args = append(args, "security_exit", exit)
	}
	warnTransition(logger, "keychain-read:"+sourceID, cause, "claude sign-in keychain read failed",
		append(args, "effect", "the Claude sign-in cannot be read from the keychain; requests through this account fail")...)
}

// Only an actual successful password read recovers a read warning. A metadata
// probe can succeed while access to the password is still denied.
func logKeychainRecovered(ctx context.Context) {
	logger, sourceID := credentialReadLogTarget(ctx)
	noteRecovered(logger, "keychain-read:"+sourceID, "claude sign-in keychain read recovered",
		"module", "credential", "source_id", sourceID)
}

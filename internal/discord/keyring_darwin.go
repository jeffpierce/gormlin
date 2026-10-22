//go:build darwin

package discord

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/zalando/go-keyring"
)

// On macOS go-keyring runs /usr/bin/security through os/exec, which forks; a
// forked child can deadlock inside a CEF-loaded process (see package
// procspawn). This is the same approach as go-keyring v0.2.8 (same service and
// account naming, same stored encoding, same not-found mapping) but spawned
// with posix_spawn. Set feeds its command on stdin via "security -i" so the
// secret is never in argv. No secret value is logged or placed in an error.

const (
	securityPath         = "/usr/bin/security"
	encodingPrefix       = "go-keyring-encoded:"
	base64EncodingPrefix = "go-keyring-base64:"
)

var shellUnsafe = regexp.MustCompile(`[^\w@%+=:,./-]`)

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if shellUnsafe.MatchString(s) {
		return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
	}
	return s
}

type keyringAdapter struct{}

// runSecurity runs security with args and optional stdin, returning combined output.
func runSecurity(stdin string, args ...string) (string, error) {
	cmd := procspawn.Command(securityPath, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	err := cmd.Run()
	return out.String(), err
}

func (keyringAdapter) Set(service, user, secret string) error {
	secret = base64EncodingPrefix + base64.StdEncoding.EncodeToString([]byte(secret))
	command := "add-generic-password -U -s " + shellQuote(service) + " -a " + shellQuote(user) + " -w " + shellQuote(secret) + "\n"
	if len(command) > 4096 {
		return keyring.ErrSetDataTooBig
	}
	// The output can echo the command line; it is discarded, never returned.
	if _, err := runSecurity(command, "-i"); err != nil {
		return errors.New("security add-generic-password failed: " + err.Error())
	}
	return nil
}

func (keyringAdapter) Get(service, user string) (string, error) {
	out, err := runSecurity("", "find-generic-password", "-s", service, "-wa", user)
	if err != nil {
		if strings.Contains(out, "could not be found") {
			return "", keyring.ErrNotFound
		}
		return "", err
	}
	trimmed := strings.TrimSpace(out)
	if strings.HasPrefix(trimmed, encodingPrefix) {
		dec, err := hex.DecodeString(trimmed[len(encodingPrefix):])
		return string(dec), err
	}
	if strings.HasPrefix(trimmed, base64EncodingPrefix) {
		dec, err := base64.StdEncoding.DecodeString(trimmed[len(base64EncodingPrefix):])
		return string(dec), err
	}
	return trimmed, nil
}

func (keyringAdapter) Delete(service, user string) error {
	out, err := runSecurity("", "delete-generic-password", "-s", service, "-a", user)
	if strings.Contains(out, "could not be found") {
		return keyring.ErrNotFound
	}
	return err
}

func (keyringAdapter) DeleteAll(service string) error {
	if service == "" {
		return keyring.ErrNotFound
	}
	for {
		out, err := runSecurity("", "delete-generic-password", "-s", service)
		if strings.Contains(out, "could not be found") {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

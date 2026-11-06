//go:build darwin

package secretstore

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

// go-keyring runs /usr/bin/security through os/exec, which forks, and a forked
// child can deadlock inside a CEF-loaded process (package procspawn). This is
// go-keyring v0.2.8's macOS store (same service and account naming, same
// stored encoding, same not-found mapping) spawned with posix_spawn, like the
// Discord token store. Set feeds its command on stdin via "security -i" so the
// secret is never in argv; no secret value is logged or placed in an error.

func init() { keychainOps = securityTool{} }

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

type securityTool struct{}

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

func (securityTool) Set(service, user, secret string) error {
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

func (securityTool) Get(service, user string) (string, error) {
	out, err := runSecurity("", "find-generic-password", "-s", service, "-wa", user)
	if err != nil {
		if strings.Contains(out, "could not be found") {
			return "", keyring.ErrNotFound
		}
		return "", errors.New("security find-generic-password failed: " + err.Error())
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

func (securityTool) Delete(service, user string) error {
	out, err := runSecurity("", "delete-generic-password", "-s", service, "-a", user)
	if strings.Contains(out, "could not be found") {
		return keyring.ErrNotFound
	}
	if err != nil {
		return errors.New("security delete-generic-password failed: " + err.Error())
	}
	return nil
}

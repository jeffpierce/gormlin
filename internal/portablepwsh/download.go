//go:build windows

package portablepwsh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"time"
)

const downloadAttempts = 3

var errStalled = errors.New("the server stopped sending data")

type downloaded struct {
	host    string
	bytes   int64
	elapsed time.Duration
}

// finalError is a failure another attempt will not change.
type finalError struct{ error }

func (e *finalError) Unwrap() error { return e.error }

// httpsClient honors the system's proxy variables and never leaves HTTPS.
func httpsClient() *http.Client {
	return &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return &finalError{errors.New("the download was redirected away from HTTPS")}
		}
		if len(via) >= 5 {
			return &finalError{errors.New("too many redirects")}
		}
		return nil
	}}
}

// download fills file with the pinned archive and checks its hash. A broken
// transfer starts over; a complete file with the wrong hash is refused at once.
func (m *Manager) download(ctx context.Context, file *os.File, say func(string)) (downloaded, error) {
	started, pause := time.Now(), m.retry
	for attempt := 1; ; attempt++ {
		m.log.Info("project PowerShell download started", "module", moduleName, "receipt", true,
			"version", m.release.Version, "arch", m.release.Arch, "source", m.release.URL, "bytes", m.release.Size, "attempt", attempt)
		sum := sha256.New()
		host, err := m.fetch(ctx, file, sum, say)
		if err == nil {
			got := hex.EncodeToString(sum.Sum(nil))
			if got != m.release.SHA256 {
				m.log.Error("project PowerShell download refused", "module", moduleName, "receipt", true,
					"version", m.release.Version, "source_host", host, "bytes", m.release.Size, "hash_check", "mismatch",
					"sha256", got, "want_sha256", m.release.SHA256, "effect", "nothing was extracted")
				return downloaded{}, m.failure(StageVerify, fmt.Errorf("the download's SHA-256 is %s, not the pinned %s", got, m.release.SHA256))
			}
			return downloaded{host: host, bytes: m.release.Size, elapsed: time.Since(started)}, nil
		}
		failed := m.failure(StageDownload, err)
		var final *finalError
		again := attempt < downloadAttempts && !errors.As(err, &final)
		m.log.Warn("project PowerShell download failed", "module", moduleName, "receipt", true,
			"version", m.release.Version, "attempt", attempt, "will_retry", again, "cause", failed.Cause.Error())
		if !again {
			return downloaded{}, failed
		}
		time.Sleep(pause)
		pause *= 2
	}
}

// fetch makes one transfer into the start of file. It returns the host the
// bytes came from, after redirects.
func (m *Manager) fetch(ctx context.Context, file *os.File, sum hash.Hash, say func(string)) (string, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	watchdog := time.AfterFunc(m.stall, func() { cancel(errStalled) })
	defer watchdog.Stop()
	if err := file.Truncate(0); err != nil {
		return "", &finalError{err}
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", &finalError{err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.release.URL, nil)
	if err != nil {
		return "", &finalError{err}
	}
	label := fmt.Sprintf("Downloading PowerShell %s for Project commands (one time)", m.release.Version)
	say(label)
	res, err := m.client.Do(req)
	if err != nil {
		return "", stalledOr(ctx, err)
	}
	defer res.Body.Close()
	host := res.Request.URL.Host
	if res.StatusCode != http.StatusOK {
		err := fmt.Errorf("%s answered %s", host, res.Status)
		if res.StatusCode < 500 && res.StatusCode != http.StatusTooManyRequests && res.StatusCode != http.StatusRequestTimeout {
			return "", &finalError{err}
		}
		return "", err
	}
	if res.ContentLength >= 0 && res.ContentLength != m.release.Size {
		return "", &finalError{fmt.Errorf("%s offers %d bytes, the pinned file has %d", host, res.ContentLength, m.release.Size)}
	}
	buf, done := make([]byte, 256<<10), int64(0)
	for {
		n, readErr := res.Body.Read(buf)
		if n > 0 {
			watchdog.Reset(m.stall)
			if done += int64(n); done > m.release.Size {
				return "", &finalError{fmt.Errorf("%s sent more than the pinned %d bytes", host, m.release.Size)}
			}
			if _, err := file.Write(buf[:n]); err != nil {
				return "", &finalError{err}
			}
			sum.Write(buf[:n])
			say(fmt.Sprintf("%s: %d of %d MB", label, done/1e6, m.release.Size/1e6))
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", fmt.Errorf("after %d of %d bytes: %w", done, m.release.Size, stalledOr(ctx, readErr))
		}
	}
	if done != m.release.Size {
		return "", fmt.Errorf("the transfer ended after %d of %d bytes", done, m.release.Size)
	}
	return host, nil
}

func stalledOr(ctx context.Context, err error) error {
	if errors.Is(context.Cause(ctx), errStalled) {
		return errStalled
	}
	return err
}

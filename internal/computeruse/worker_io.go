package computeruse

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var errWorkerOutputLimit = errors.New("computer helper output exceeded its limit")

type workerOutput struct {
	mu       sync.Mutex
	count    int
	stdout   bytes.Buffer
	stderr   bytes.Buffer
	overflow chan struct{}
	limited  bool
}

func newWorkerOutput() *workerOutput { return &workerOutput{overflow: make(chan struct{}, 1)} }

func (o *workerOutput) accept(source seam.JobOutputSource, data []byte) {
	o.mu.Lock()
	if o.limited {
		o.mu.Unlock()
		return
	}
	if len(data) > maxWorkerOutputBytes-o.count {
		o.limited = true
		o.mu.Unlock()
		select {
		case o.overflow <- struct{}{}:
		default:
		}
		return
	}
	o.count += len(data)
	if source == seam.JobStdout {
		_, _ = o.stdout.Write(data)
	} else if source == seam.JobStderr {
		// Keep the tail so a native fatal stack emitted after progress text is
		// still present in the debug-only diagnostic.
		if len(data) > maxWorkerStderrBytes {
			data = data[len(data)-maxWorkerStderrBytes:]
		}
		combined := make([]byte, 0, o.stderr.Len()+len(data))
		combined = append(combined, o.stderr.Bytes()...)
		combined = append(combined, data...)
		if len(combined) > maxWorkerStderrBytes {
			combined = combined[len(combined)-maxWorkerStderrBytes:]
		}
		o.stderr.Reset()
		_, _ = o.stderr.Write(combined)
	}
	o.mu.Unlock()
}

func (o *workerOutput) overflowed() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.limited
}

func (o *workerOutput) stdoutBytes() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]byte(nil), o.stdout.Bytes()...)
}

func (o *workerOutput) stderrBytes() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]byte(nil), o.stderr.Bytes()...)
}

func writePrivateRequest(dataRoot string, request []byte) (string, error) {
	directory := filepath.Join(dataRoot, "computer-use", "requests")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", errors.New("computer helper request directory unavailable")
	}
	if err := secureWorkerDirectory(directory); err != nil {
		return "", errors.New("computer helper request directory permissions unavailable")
	}
	file, err := os.CreateTemp(directory, "request-*.json")
	if err != nil {
		return "", errors.New("computer helper request file unavailable")
	}
	path := file.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(path)
		}
	}()
	if err := secureWorkerFile(path); err != nil {
		_ = file.Close()
		return "", errors.New("computer helper request file permissions unavailable")
	}
	if _, err := file.Write(request); err != nil {
		_ = file.Close()
		return "", errors.New("computer helper request write failed")
	}
	if err := file.Close(); err != nil {
		return "", errors.New("computer helper request close failed")
	}
	keep = true
	return path, nil
}

// RunWorker is the child-only entry point used by the main executable's
// --computer-use-worker dispatch. It reads one bounded request and writes one
// bounded JSON response to stdout; native diagnostics never share this stream.
func RunWorker(requestPath string, stdout io.Writer) error {
	if requestPath == "" || stdout == nil {
		return errors.New("computer helper request is invalid")
	}
	file, err := os.Open(requestPath)
	if err != nil {
		return errors.New("computer helper request unavailable")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxWorkerRequestBytes {
		return errors.New("computer helper request is invalid")
	}
	body, err := io.ReadAll(io.LimitReader(file, maxWorkerRequestBytes+1))
	if err != nil || len(body) > maxWorkerRequestBytes {
		return errors.New("computer helper request exceeds its size limit")
	}
	var request Request
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return errors.New("computer helper request is malformed")
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("computer helper request must contain one JSON object")
	}
	response := ExecuteNative(request)
	if !responseFits(response) {
		return errWorkerOutputLimit
	}
	writer := &boundedWriter{writer: stdout, remaining: maxWorkerOutputBytes}
	if err := json.NewEncoder(writer).Encode(response); err != nil {
		return errWorkerOutputLimit
	}
	return nil
}

func responseFits(response Response) bool {
	estimate := int64(2048) + int64(len(response.Screenshot))*4/3
	add := func(value string) bool {
		estimate += int64(len(value)) * 6
		return estimate <= maxWorkerOutputBytes
	}
	if !add(response.Cause) || !add(response.Message) || !add(response.ObservationID) || !add(response.Text) {
		return false
	}
	if response.Window != nil && !windowFits(*response.Window, add) {
		return false
	}
	for _, window := range response.Windows {
		estimate += 512
		if estimate > maxWorkerOutputBytes || !windowFits(window, add) {
			return false
		}
	}
	for _, element := range response.Elements {
		estimate += 1024
		if estimate > maxWorkerOutputBytes || !add(element.ID) || !add(element.ParentID) || !add(element.Name) || !add(element.Role) || !add(element.AutomationID) || !add(element.ClassName) || !add(element.Value) {
			return false
		}
		for _, pattern := range element.Patterns {
			if !add(pattern) {
				return false
			}
		}
	}
	return estimate <= maxWorkerOutputBytes
}

func windowFits(window Window, add func(string) bool) bool {
	return add(window.ID) && add(window.Title) && add(window.App)
}

type boundedWriter struct {
	writer    io.Writer
	remaining int
}

func (w *boundedWriter) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		return 0, errWorkerOutputLimit
	}
	n, err := w.writer.Write(data)
	w.remaining -= n
	return n, err
}

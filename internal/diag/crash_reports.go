package diag

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Crash report bounds. Only the exception, the crashed thread's identity, and
// its top frames as image+offset are read; registers, symbols, paths, process
// arguments, and every other field of the report stay on disk.
const (
	MaxCrashReportBytes = 4 << 20
	MaxCrashFrames      = 12
)

// CrashReport is the bounded summary of one macOS .ips crash report.
type CrashReport struct {
	File          string // base name only
	Modified      time.Time
	ExceptionType string
	Signal        string
	CrashedThread int
	ThreadName    string
	ThreadQueue   string
	Frames        []string // "image+0xoffset", innermost first
	Err           error    // set when the file could not be read or parsed
}

// FindCrashReports returns summaries of process-*.ips files in dir modified
// after since, oldest first, at most max of the newest. omitted counts the
// older matches dropped beyond max. The process prefix match is case-insensitive and does
// not match helper processes ("gormlin Helper (Renderer)-…").
func FindCrashReports(dir, process string, since time.Time, max int) ([]CrashReport, int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, err
	}
	prefix := strings.ToLower(process) + "-"
	var matches []CrashReport
	for _, entry := range entries {
		name := entry.Name()
		lower := strings.ToLower(name)
		if entry.IsDir() || !strings.HasPrefix(lower, prefix) || !strings.HasSuffix(lower, ".ips") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || !info.ModTime().After(since) {
			continue
		}
		matches = append(matches, CrashReport{File: name, Modified: info.ModTime()})
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].Modified.Before(matches[j].Modified) })
	omitted := 0
	if max >= 0 && len(matches) > max {
		omitted = len(matches) - max
		matches = matches[omitted:]
	}
	for i := range matches {
		data, err := readBounded(filepath.Join(dir, matches[i].File), MaxCrashReportBytes)
		if err != nil {
			matches[i].Err = err
			continue
		}
		parsed, err := ParseIPS(data, MaxCrashFrames)
		parsed.File, parsed.Modified = matches[i].File, matches[i].Modified
		parsed.Err = err
		matches[i] = parsed
	}
	return matches, omitted, nil
}

func readBounded(path string, max int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("crash report exceeds %d bytes", max)
	}
	return data, nil
}

type ipsBody struct {
	Exception struct {
		Type   string `json:"type"`
		Signal string `json:"signal"`
	} `json:"exception"`
	FaultingThread *int `json:"faultingThread"`
	Threads        []struct {
		Name      string `json:"name"`
		Queue     string `json:"queue"`
		Triggered bool   `json:"triggered"`
		Frames    []struct {
			ImageOffset uint64 `json:"imageOffset"`
			ImageIndex  int    `json:"imageIndex"`
		} `json:"frames"`
	} `json:"threads"`
	UsedImages []struct {
		Name string `json:"name"`
		Path string `json:"path"`
	} `json:"usedImages"`
}

// ParseIPS reads the macOS 12+ crash report shape: one JSON header line, then
// one JSON body. Type mismatches in unrelated fields do not fail the parse.
func ParseIPS(data []byte, maxFrames int) (CrashReport, error) {
	newline := bytes.IndexByte(data, '\n')
	if newline < 0 {
		return CrashReport{}, errors.New("crash report has no header line")
	}
	var body ipsBody
	if err := json.Unmarshal(bytes.TrimSpace(data[newline+1:]), &body); err != nil {
		var typeErr *json.UnmarshalTypeError
		if !errors.As(err, &typeErr) {
			return CrashReport{}, fmt.Errorf("crash report body: %w", err)
		}
	}
	report := CrashReport{ExceptionType: body.Exception.Type, Signal: body.Exception.Signal, CrashedThread: -1}
	crashed := -1
	if body.FaultingThread != nil && *body.FaultingThread >= 0 && *body.FaultingThread < len(body.Threads) {
		crashed = *body.FaultingThread
	} else {
		for i, thread := range body.Threads {
			if thread.Triggered {
				crashed = i
				break
			}
		}
	}
	if crashed < 0 {
		if report.ExceptionType == "" {
			return report, errors.New("crash report names no exception or crashed thread")
		}
		return report, nil
	}
	thread := body.Threads[crashed]
	report.CrashedThread = crashed
	report.ThreadName = bound(thread.Name, 128)
	report.ThreadQueue = bound(thread.Queue, 128)
	for i, frame := range thread.Frames {
		if i >= maxFrames {
			break
		}
		image := "?"
		if frame.ImageIndex >= 0 && frame.ImageIndex < len(body.UsedImages) {
			used := body.UsedImages[frame.ImageIndex]
			switch {
			case used.Name != "":
				image = used.Name
			case used.Path != "":
				image = filepath.Base(used.Path)
			}
		}
		report.Frames = append(report.Frames, fmt.Sprintf("%s+0x%x", bound(image, 96), frame.ImageOffset))
	}
	return report, nil
}

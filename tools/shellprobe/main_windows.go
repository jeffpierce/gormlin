//go:build windows

// shellprobe exercises only the explicitly launched process's Win32 shell.
// It does not inject input, use UI Automation, or infer visual correctness.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

type recorder struct {
	enc    *json.Encoder
	failed bool
}

func (r *recorder) emit(action string, value any) {
	if err := r.enc.Encode(map[string]any{"time": time.Now().Format(time.RFC3339Nano), "action": action, "observation": value}); err != nil {
		fmt.Fprintln(os.Stderr, "write probe receipt:", err)
		r.failed = true
	}
}

func main() { os.Exit(run()) }

func run() int {
	exe := flag.String("exe", "", "absolute path of packaged gormlin.exe to launch")
	data := flag.String("data-root", "", "explicit isolated application data root")
	browser := flag.Bool("browser", false, "open the browser Stage sibling without any sends")
	deadline := flag.Duration("deadline", 35*time.Second, "whole probe deadline (maximum 35s)")
	flag.Parse()
	if !filepath.IsAbs(*exe) || !filepath.IsAbs(*data) || *deadline <= 0 || *deadline > 35*time.Second {
		fmt.Fprintln(os.Stderr, "absolute --exe and --data-root required; --deadline must be >0 and <=35s")
		return 2
	}
	if stat, err := os.Stat(*exe); err != nil || stat.IsDir() {
		fmt.Fprintln(os.Stderr, "executable must exist as a file:", *exe, err)
		return 2
	}
	runDir := filepath.Join(*data, "shellprobe", time.Now().Format("20060102-150405.000000000"))
	if err := os.MkdirAll(runDir, 0700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	output, err := os.Create(filepath.Join(runDir, "probe.jsonl"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer output.Close()
	stdout, err := os.Create(filepath.Join(runDir, "stdout.log"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer stdout.Close()
	stderr, err := os.Create(filepath.Join(runDir, "stderr.log"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	defer stderr.Close()
	r := &recorder{enc: json.NewEncoder(io.MultiWriter(os.Stdout, output))}
	ctx, cancel := context.WithTimeout(context.Background(), *deadline)
	defer cancel()
	args := []string{"--data-root=" + *data, "--debug=shell,browser", "--exit-after-seconds=25", "--dump-goroutines-after-seconds=12"}
	if *browser {
		args = append(args, "--autorun-stage=browser")
	}
	cmd := exec.Command(*exe, args...)
	cmd.Dir = filepath.Dir(*exe)
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// CREATE_NO_WINDOW suppresses a console without STARTF_USESHOWWINDOW/SW_HIDE,
	// which would otherwise alter the application's first GUI ShowWindow call.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	start := time.Now()
	if err := cmd.Start(); err != nil {
		r.emit("launch_failed", err.Error())
		return 1
	}
	pid := uint32(cmd.Process.Pid)
	r.emit("launched", map[string]any{"exe": *exe, "args": args, "pid": pid, "run_dir": runDir, "deadline_ms": deadline.Milliseconds()})
	done := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(done) }()
	// Every termination targets only cmd.Process, never a name or enumeration.
	defer func() {
		select {
		case <-done:
			return
		default:
		}
		err := cmd.Process.Kill()
		r.emit("cleanup_exact_process", map[string]any{"pid": pid, "error": errorText(err)})
		select {
		case <-done:
			r.emit("cleanup_exit", errorText(waitErr))
		case <-time.After(time.Second):
			r.emit("cleanup_wait_timeout", pid)
		}
	}()
	// Independent wall-clock kill handles a stalled enumeration/action as well.
	go func() {
		select {
		case <-done:
		case <-ctx.Done():
			_ = cmd.Process.Kill()
		}
	}()
	hwnd, err := awaitShell(ctx, done, pid, 10*time.Second)
	if err != nil {
		r.emit("shell_lookup_failed", err.Error())
		return 1
	}
	r.emit("shell_discovered", map[string]any{"hwnd": fmt.Sprintf("0x%x", hwnd), "pid": pid})
	if !waitFor(ctx, done, time.Until(start.Add(9*time.Second))) {
		r.emit("early_exit_or_deadline", errorText(ctx.Err()))
		return 1
	}
	// Re-enumerate after boot settles; the early HWND may predate WebView/CEF.
	hwnd, err = findShell(pid)
	if err != nil || hwnd == 0 {
		r.emit("settled_shell_lookup_failed", map[string]any{"error": errorText(err), "hwnd": hwnd})
		return 1
	}
	initial := inspect(hwnd, true)
	r.emit("initial", initial)
	if !geometryReceipt(r, hwnd, "initial", initial) {
		r.failed = true
	}
	if !initial.Exists || !initial.Visible || len(initial.GeometryErrors) != 0 || !initial.NullProbe.Delivered {
		r.failed = true
	}
	children, err := enumerate(hwnd)
	if err != nil {
		r.emit("child_enumeration_error", err.Error())
		r.failed = true
	}
	probed := 0
	for _, child := range children {
		childPID, _, _ := identity(child)
		probe := childPID == pid && probed < 8
		if probe {
			probed++
		}
		// Probe same-process children, including the native CEF host, at most 8.
		// Describe other children without implying their responsiveness was tested.
		childState := inspect(child, probe)
		r.emit("child", childState)
		if len(childState.GeometryErrors) != 0 || (childState.NullProbe != nil && !childState.NullProbe.Delivered) {
			r.failed = true
		}
	}
	r.emit("child_probe_coverage", map[string]any{"enumerated": len(children), "same_pid_probed": probed, "probe_cap": 8})
	for _, a := range []struct {
		name           string
		command        uintptr
		iconic, zoomed bool
	}{
		{"minimize", 0xF020, true, false}, {"restore", 0xF120, false, false},
		{"maximize", 0xF030, false, true}, {"restore", 0xF120, false, false},
	} {
		if !perform(ctx, done, r, hwnd, a.name, a.command, a.iconic, a.zoomed) {
			r.failed = true
		}
		if ctx.Err() != nil {
			r.emit("deadline", ctx.Err().Error())
			return 1
		}
	}
	if !closeAndObserve(ctx, done, r, hwnd) {
		r.failed = true
	}
	select {
	case <-done:
		r.emit("process_exit", map[string]any{"pid": pid, "error": errorText(waitErr), "exit_code": cmd.ProcessState.ExitCode()})
		if waitErr != nil {
			r.failed = true
		}
	default:
		r.emit("process_still_running_after_close", pid)
		r.failed = true
	}
	r.emit("summary", map[string]any{"failed": r.failed, "elapsed_ms": time.Since(start).Milliseconds(), "limitation": "WM_NULL proves bounded message dispatch only, not input/focus/browser/rendering correctness"})
	if r.failed {
		return 1
	}
	return 0
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func waitFor(ctx context.Context, done <-chan struct{}, delay time.Duration) bool {
	if delay <= 0 {
		delay = time.Millisecond
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-done:
		return false
	case <-timer.C:
		return true
	}
}

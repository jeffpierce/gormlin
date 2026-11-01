package appserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"
)

// SafeFailureDetails exposes only bounded error classes and numeric statuses.
// It deliberately excludes paths, remote messages, and stderr contents.
type SafeFailureDetails struct {
	Cause          string
	ProviderStatus string
	CauseChain     []string
}

func ClassifyFailure(err error) SafeFailureDetails {
	details := SafeFailureDetails{Cause: "dependency_failure"}
	if err == nil {
		return details
	}
	seen := map[string]bool{}
	var walk func(error, int)
	walk = func(current error, depth int) {
		if current == nil || depth >= 6 {
			return
		}
		switch value := current.(type) {
		case *CleanupUncertainError:
			details.Cause = "process_cleanup_unconfirmed"
			appendSafeCause(&details, seen, "cleanup:"+value.cause)
		case *processTreeError:
			details.Cause = "process_tree_failure"
			appendSafeCause(&details, seen, "process_tree:"+value.cause)
		case *CapturedAuthError:
			details.Cause = value.Cause
			if value.Code != 0 {
				details.ProviderStatus = "rpc:" + fmt.Sprint(value.Code)
				appendSafeCause(&details, seen, details.ProviderStatus)
			}
		case rpcError:
			details.Cause = "rpc_failure"
			details.ProviderStatus = "rpc:" + fmt.Sprint(value.Code)
			appendSafeCause(&details, seen, details.ProviderStatus)
		case *os.PathError:
			details.Cause = "os_operation_failed"
			appendErrno(&details, seen, value.Err)
		case *exec.ExitError:
			details.Cause = "process_exit"
			details.ProviderStatus = fmt.Sprintf("exit:%d", value.ExitCode())
			appendSafeCause(&details, seen, details.ProviderStatus)
		case syscall.Errno:
			details.Cause = "os_operation_failed"
			details.ProviderStatus = fmt.Sprintf("errno:%d", value)
			appendSafeCause(&details, seen, details.ProviderStatus)
		case *os.SyscallError:
			details.Cause = "os_operation_failed"
			appendErrno(&details, seen, value.Err)
		case *net.OpError:
			details.Cause = "io_failure"
		case error:
			if errors.Is(value, io.EOF) {
				details.Cause = "connection_closed"
			}
		}
		if errors.Is(current, context.DeadlineExceeded) {
			details.Cause = "deadline_exceeded"
			appendSafeCause(&details, seen, "deadline_exceeded")
		} else if errors.Is(current, context.Canceled) {
			details.Cause = "context_canceled"
			appendSafeCause(&details, seen, "context_canceled")
		}
		if joined, ok := current.(interface{ Unwrap() []error }); ok {
			for _, child := range joined.Unwrap() {
				walk(child, depth+1)
			}
			return
		}
		walk(errors.Unwrap(current), depth+1)
	}
	walk(err, 0)
	return details
}

func appendErrno(details *SafeFailureDetails, seen map[string]bool, err error) {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		details.ProviderStatus = fmt.Sprintf("errno:%d", errno)
		appendSafeCause(details, seen, details.ProviderStatus)
	}
}

func appendSafeCause(details *SafeFailureDetails, seen map[string]bool, value string) {
	if value == "" || len(value) > 96 || seen[value] || len(details.CauseChain) >= 4 {
		return
	}
	seen[value] = true
	details.CauseChain = append(details.CauseChain, value)
}

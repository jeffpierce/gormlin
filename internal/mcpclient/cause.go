package mcpclient

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const authRequiredMessage = "Authentication required. Check this MCP server's credentials and access permissions."

func safeCause(err error) string {
	if err == nil {
		return ""
	}
	if originRefused(err) {
		return originRefusedCause
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "timed_out"
	}
	text := err.Error()
	switch {
	case containsAny(text, "auth_required", "authentication required"):
		return "auth_required"
	case containsAny(text, "executable_not_found", "executable file not found", "cannot find the file"):
		return "executable_not_found"
	case containsAny(text, "lookup ", "no such host", "connection refused", "connection reset", "i/o timeout", "TLS handshake timeout"):
		return "remote_unreachable"
	case containsAny(text, "invalid endpoint", "unsupported protocol", "invalid URL"):
		return "invalid_endpoint"
	case containsAny(text, "not correlated"):
		return "response_not_correlated"
	case containsAny(text, "json-rpc", "protocol", "initialize"):
		return "protocol_handshake_failed"
	default:
		return "connection_failed"
	}
}

func callFailureCause(ctx context.Context, err error) string {
	if ctx != nil && ctx.Err() != nil {
		switch {
		case errors.Is(context.Cause(ctx), context.DeadlineExceeded):
			return "timed_out"
		case errors.Is(context.Cause(ctx), context.Canceled):
			return "cancelled"
		}
	}
	return safeCause(err)
}

func safeError(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("MCP operation failed: %s", safeCause(err))
}

func containsAny(s string, values ...string) bool {
	for _, value := range values {
		if strings.Contains(strings.ToLower(s), strings.ToLower(value)) {
			return true
		}
	}
	return false
}

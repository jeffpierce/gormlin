// Package appserver provides the stdio transport for `codex app-server`.
//
// The transport keeps its child-process helpers local so the clean-room app
// server does not depend on the legacy application package.
package appserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"io"
	"sync"
	"sync/atomic"
)

const (
	// MaxFrameBytes is the upper bound used by the JSONL reader. Callers that
	// prepare request payloads should leave room for the JSON-RPC envelope.
	MaxFrameBytes         = 8 << 20
	MaxRequestParamsBytes = MaxFrameBytes - (64 << 10)
	maxLineBytes          = MaxFrameBytes
)

// Options configures one app-server child. Env is passed to the child as-is;
// callers own credential filtering and may leave it nil to inherit the parent.
type Options struct {
	Binary string
	// Command fields preserve a captured interpreter+script launch without changing payload identity.
	CommandBinary string
	CommandPrefix []string
	Dir           string
	Env           []string

	// RequireProcessTree opts into managed containment; false preserves legacy behavior.
	RequireProcessTree bool
	ProcessTreeName    string
	OnProcessStarted   func(ProcessIdentity) error

	ClientName    string
	ClientVersion string
	Capabilities  *Capabilities
	// SharedParticipants enables bounded shared-process transport semantics.
	// The default remains legacy exclusive-owner behavior.
	SharedParticipants bool

	// Callbacks run synchronously on the read loop; hand work off before returning.
	OnNotification  func(method string, params json.RawMessage)
	OnServerRequest func(method string, params json.RawMessage) (any, error)
	// OnDeferredServerRequest takes ownership of a request that requires an
	// operator answer. Returning false leaves the normal bounded refusal path.
	OnDeferredServerRequest func(method string, params json.RawMessage, reply func(any, error)) bool
	// OnToolCall transfers one bounded deferred reply to the callback when it
	// returns true. The callback must enqueue promptly; the reply is single-use.
	OnToolCall func(params json.RawMessage, reply func(any, error)) bool
}

// Conn is one long-lived connection to one app-server process.
type Conn struct {
	opts Options
	cmd  *procspawn.Cmd
	w    io.WriteCloser

	wmu            sync.Mutex
	nextID         atomic.Int64
	pmu            sync.Mutex
	pending        map[int64]chan envelope
	deferredMu     sync.Mutex
	deferredCount  int
	deferredWrite  chan deferredWrite
	rejectionWrite chan deferredWrite
	deferredLimit  int
	maxPending     int
	sharedWrites   chan sharedWrite

	closeOnce   sync.Once
	processOnce sync.Once
	done        chan struct{}
	errMu       sync.RWMutex
	readErr     error
	procCancel  context.CancelFunc
	authGate    atomic.Pointer[CapturedAuthSession]
	processTree processTree
	closeErr    error
	stderrTail  stderrTail
	stderrDone  chan struct{}
	retries     retrySubscriptions

	// Init is the initialize response populated by Dial.
	Init InitializeResult
}

// Dial starts `codex app-server`, completes initialize/initialized, and returns
// a connection ready for thread and turn requests.
func Dial(ctx context.Context, opts Options) (*Conn, error) {
	if opts.Binary == "" {
		return nil, errors.New("appserver: no codex binary path was given")
	}
	var launchErr error
	opts, launchErr = resolveLaunchOptions(opts)
	if launchErr != nil {
		return nil, launchErr
	}
	if opts.ClientName == "" {
		opts.ClientName = "gormlin"
	}
	if !opts.RequireProcessTree && (opts.ProcessTreeName != "" || opts.OnProcessStarted != nil) {
		return nil, errors.New("appserver: managed process options require RequireProcessTree")
	}
	if opts.RequireProcessTree {
		return dialManaged(ctx, opts)
	}
	if err := checkProcessTreeSupport(false); err != nil {
		return nil, err
	}
	procCtx, procCancel := context.WithCancel(context.Background())
	cmd := procspawn.CommandContext(procCtx, opts.CommandBinary, launchArgs(opts)...)
	cmd.Dir = opts.Dir
	cmd.Env = append([]string(nil), opts.Env...)
	prepareChildProcess(cmd)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		procCancel()
		return nil, fmt.Errorf("appserver: stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		procCancel()
		return nil, fmt.Errorf("appserver: stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		procCancel()
		return nil, fmt.Errorf("appserver: stderr pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		procCancel()
		return nil, fmt.Errorf("appserver: could not start %q: %w", opts.Binary, err)
	}
	tree, err := attachProcessTree(cmd, opts.RequireProcessTree)
	if err != nil {
		pid := 0
		if cmd.Process != nil {
			pid = cmd.Process.Pid
		}
		logProcessTreeFailure(pid, "startup", err)
		cleanupErr := cleanupStartedProcess(cmd, procCancel, stdin, stdout, stderr)
		if opts.RequireProcessTree {
			uncertain := newCleanupUncertainError(pid, "startup_cleanup", "startup_tree_cleanup")
			if cleanupErr != nil {
				return nil, errors.Join(err, cleanupErr, uncertain)
			}
			return nil, errors.Join(err, uncertain)
		}
		if cleanupErr != nil {
			return nil, errors.Join(err, cleanupErr)
		}
		return nil, err
	}

	c := newConn(opts, stdin, stdout)
	c.cmd, c.procCancel, c.processTree = cmd, procCancel, tree
	if tree != nil {
		// Managed cleanup owns termination. Keep CommandContext cancellation as
		// a context-release signal without a second taskkill race.
		cmd.Cancel = func() error { return nil }
	}
	c.startStderr(stderr)
	if err := c.handshake(ctx); err != nil {
		if closeErr := c.Close(); closeErr != nil {
			return nil, errors.Join(err, closeErr)
		}
		return nil, err
	}
	return c, nil
}

func (c *Conn) handshake(ctx context.Context) error {
	caps := c.opts.Capabilities
	if caps == nil {
		caps = &Capabilities{}
	}
	p := InitializeParams{
		ClientInfo:   ClientInfo{Name: c.opts.ClientName, Title: "Gormlin", Version: c.opts.ClientVersion},
		Capabilities: caps,
	}
	if err := c.Do(ctx, MethodInitialize, p, &c.Init); err != nil {
		return fmt.Errorf("appserver: initialize failed: %w", err)
	}
	if err := c.Notify(MethodInitialized, struct{}{}); err != nil {
		return fmt.Errorf("appserver: initialized notification failed: %w", err)
	}
	return nil
}

// Do writes exactly one request object and waits for its matching reply.
func (c *Conn) Do(ctx context.Context, method string, params, out any) error {
	id := c.nextID.Add(1)
	ch := make(chan envelope, 1)
	c.pmu.Lock()
	if len(c.pending) >= c.maxPending {
		c.pmu.Unlock()
		return errRequestCapacity
	}
	c.pending[id] = ch
	c.pmu.Unlock()
	defer func() { c.pmu.Lock(); delete(c.pending, id); c.pmu.Unlock() }()
	if err := c.writeContext(ctx, request{ID: id, Method: method, Params: params}); err != nil {
		return err
	}
	// Prefer a reply that was already delivered when cancellation also became
	// ready. This avoids abandoning a successful operation nondeterministically.
	select {
	case env := <-ch:
		return c.decodeReply(method, env, out)
	default:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		if err := c.getReadErr(); err != nil {
			return fmt.Errorf("appserver: connection closed during %s: %w", method, err)
		}
		return fmt.Errorf("appserver: connection closed during %s", method)
	case env := <-ch:
		return c.decodeReply(method, env, out)
	}
}

func (c *Conn) decodeReply(method string, env envelope, out any) error {
	if !env.validReply() {
		return errReplyShape
	}
	if env.Error != nil {
		return *env.Error
	}
	if out == nil || len(env.Result) == 0 {
		return nil
	}
	if err := json.Unmarshal(env.Result, out); err != nil {
		return fmt.Errorf("appserver: decoding %s result: %w", method, err)
	}
	return nil
}

// Notify writes one notification object and does not wait for a reply.
func (c *Conn) Notify(method string, params any) error {
	return c.write(notification{Method: method, Params: params})
}

// Done closes when the read loop has ended.
func (c *Conn) Done() <-chan struct{} { return c.done }

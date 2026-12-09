package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The process owner retains transport resources, never an operation's executor.
type hostMCPResources interface {
	ThreadResource(string, string) (io.Closer, bool, error)
	RetainThreadResource(string, string, io.Closer) error
}

type hostMCPOperation struct {
	control   *seam.HostToolControl
	host      *hostDispatch
	log       *slog.Logger
	resources hostMCPResources
	server    *hostMCPServer
	retained  bool
	// compaction is sent with every thread this operation opens, with or
	// without a host tool endpoint.
	compaction threadCompaction
}

// openThread selects the endpoint only after continuation qualification. A
// fallback import must get a new endpoint, not rebind an uncertain old thread.
func (o *hostMCPOperation) openThread(ctx context.Context, transport Transport, method string, params map[string]any) (json.RawMessage, error) {
	if o == nil {
		return transport.Do(ctx, method, params)
	}
	o.release()
	thread, _ := params["threadId"].(string)
	if method == methodThreadResume && o.resources != nil {
		resource, exists, err := o.resources.ThreadResource(thread, hostMCPServerName)
		if err != nil {
			return nil, err
		}
		if exists {
			server, ok := resource.(*hostMCPServer)
			if !ok {
				return nil, fmt.Errorf("codex: retained host MCP resource has an incompatible type")
			}
			if err := server.bind(thread, o.control, o.host, o.log); err != nil {
				return nil, err
			}
			o.server, o.retained = server, true
			o.log.Info("codex: retained thread MCP endpoint rebound", "server", hostMCPServerName, "thread_id", thread)
		}
	}
	if o.server == nil {
		server, err := startHostMCPServer(o.control, o.host, o.log)
		if err != nil {
			return nil, err
		}
		o.server = server
	}
	config, _ := params["config"].(map[string]any)
	for key, value := range o.server.threadConfig() {
		if config == nil {
			config = make(map[string]any)
		}
		config[key] = value
	}
	if config = o.compaction.apply(config); config != nil {
		params["config"] = config
	}
	raw, err := transport.Do(ctx, method, params)
	if err != nil {
		return raw, err
	}
	var result threadReadResult
	if json.Unmarshal(raw, &result) != nil || result.Thread.ID == "" {
		return raw, nil // prepareSession owns protocol qualification failures.
	}
	if o.log != nil {
		o.compaction.logSent(o.log, method, result.Thread.ID)
	}
	if o.server == nil {
		return raw, nil
	}
	if err := o.server.qualifyThread(result.Thread.ID); err != nil {
		return nil, err
	}
	if !o.retained && o.resources != nil {
		if err := o.resources.RetainThreadResource(result.Thread.ID, hostMCPServerName, o.server); err != nil {
			return nil, err
		}
		o.retained = true
		o.log.Info("codex: thread MCP endpoint retained by process", "server", hostMCPServerName, "thread_id", result.Thread.ID)
	}
	return raw, nil
}

func (o *hostMCPOperation) release() {
	if o == nil || o.server == nil {
		return
	}
	o.server.unbind(o.host)
	if !o.retained {
		_ = o.server.Close()
	}
	o.server, o.retained = nil, false
}

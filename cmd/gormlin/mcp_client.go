package main

import (
	"context"
	"log/slog"
	"reflect"
	"sync"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/mcpclient"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type externalMCPClients struct {
	manager       *mcpclient.Manager
	log           *slog.Logger
	ctx           context.Context
	cancel        context.CancelFunc
	wake          chan struct{}
	done          chan struct{}
	unsubscribe   func()
	mu            sync.Mutex
	latest        *config.Snapshot
	accepted      uint64
	hasAccepted   bool
	applyCancel   context.CancelFunc
	activeServers []seam.MCPServerConfig
	closed        bool
	closeOnce     sync.Once
	closeErr      error
}

func newExternalMCPClients(parent context.Context, authority *config.Authority, log *slog.Logger) *externalMCPClients {
	if log == nil {
		log = slog.Default()
	}
	mcpclient.SetStdioContainer(mcpContainerMode(authority, log))
	ctx, cancel := context.WithCancel(parent)
	owner := &externalMCPClients{manager: mcpclient.NewManager(ctx, log, newSandboxConfiner(authority, authority.Current().Config, log)), log: log,
		ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	owner.unsubscribe = authority.SubscribeConsumer("external-mcp-clients", owner.accept)
	go owner.run()
	initial := authority.Current()
	owner.accept(initial)
	log.Info("external MCP client manager subscribed", "module", "mcp.client", "receipt", true,
		"config_revision", initial.Revision, "saved_servers", len(initial.Config.MCPServers), "runtime_apply", "queued")
	return owner
}

func (c *externalMCPClients) accept(snapshot config.Snapshot) error {
	c.mu.Lock()
	if c.closed || (c.hasAccepted && snapshot.Revision <= c.accepted) {
		c.mu.Unlock()
		return nil
	}
	c.accepted = snapshot.Revision
	c.hasAccepted = true
	copy := snapshot
	c.latest = &copy
	var activeCancel context.CancelFunc
	if c.applyCancel != nil && !reflect.DeepEqual(snapshot.Config.MCPServers, c.activeServers) {
		activeCancel = c.applyCancel
	}
	c.mu.Unlock()
	if activeCancel != nil {
		activeCancel()
	}
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

func (c *externalMCPClients) run() {
	defer close(c.done)
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.wake:
		}
		for {
			c.mu.Lock()
			snapshot := c.latest
			c.latest = nil
			closed := c.closed
			c.mu.Unlock()
			if closed || snapshot == nil {
				break
			}
			applyCtx, cancel := context.WithCancel(c.ctx)
			c.mu.Lock()
			if c.closed {
				c.mu.Unlock()
				cancel()
				return
			}
			if snapshot.Revision < c.accepted {
				c.mu.Unlock()
				cancel()
				continue
			}
			c.applyCancel = cancel
			c.activeServers = append([]seam.MCPServerConfig(nil), snapshot.Config.MCPServers...)
			c.mu.Unlock()
			err := c.manager.ApplyConfig(applyCtx, snapshot.Config.MCPServers, snapshot.Revision)
			cancel()
			c.mu.Lock()
			c.applyCancel = nil
			c.activeServers = nil
			superseded := c.closed || c.accepted > snapshot.Revision
			c.mu.Unlock()
			if err != nil && !superseded {
				c.log.Warn("external MCP configuration applied with unavailable servers", "module", "mcp.client",
					"config_revision", snapshot.Revision, "cause_type", "server_preparation_failed", "cause", err.Error(),
					"effect", "tools_of_unavailable_servers_missing_until_they_connect")
			}
		}
	}
}

func (c *externalMCPClients) Close() error {
	c.closeOnce.Do(func() {
		c.mu.Lock()
		c.closed = true
		c.mu.Unlock()
		if c.unsubscribe != nil {
			c.unsubscribe()
		}
		c.cancel()
		c.closeErr = c.manager.Close()
		<-c.done
	})
	return c.closeErr
}

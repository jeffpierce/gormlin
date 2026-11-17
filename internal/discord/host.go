package discord

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

type Host struct {
	admin            *Admin
	sink             seam.DiscordDeliverySink
	endpoint         seam.SurfaceEndpoint
	ingress          InboxIngress
	importAttachment func(context.Context, RemoteAttachment) (seam.ContentBlock, error)
	readArtifact     func(context.Context, seam.DiscordRenderAttachment) ([]byte, error)
	log              *slog.Logger
	ctx              context.Context
	cancel           context.CancelFunc
	done             chan struct{}
	mu               sync.Mutex
	gateway          *Gateway
	settings         seam.DiscordAdminSettings
	dest             seam.DiscordDestination
	ready            bool
	failedRevision   uint64 // config revision whose connect failed; not retried until settings change
	failedGeneration int64
	lastConfigCause  string
	reconnectWait    time.Duration // the last wait after a lost connection; zero once READY
	retryAt          time.Time
	retryRevision    uint64
	retryGeneration  int64
	// wake is raised when the host has something to look at (host_loop.go);
	// readiness raises the alert delivery when the session or settings move.
	wake      *statewatch.Signal
	readiness statewatch.Hub
}

func NewHost(ctx context.Context, admin *Admin, sink seam.DiscordDeliverySink, endpoint seam.SurfaceEndpoint,
	ingress InboxIngress, importAttachment func(context.Context, RemoteAttachment) (seam.ContentBlock, error), logger *slog.Logger,
	readers ...func(context.Context, seam.DiscordRenderAttachment) ([]byte, error)) (*Host, error) {
	if ctx == nil || admin == nil || sink == nil || ingress == nil {
		return nil, errors.New("Discord host requires admin, delivery, endpoint, and inbox authorities")
	}
	if logger == nil {
		logger = slog.Default()
	}
	if err := sink.RecoverDiscordDeliveries(ctx, endpoint); err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(ctx)
	host := &Host{admin: admin, sink: sink, endpoint: endpoint, ingress: ingress, importAttachment: importAttachment, log: logger,
		ctx: lifetime, cancel: cancel, done: make(chan struct{}), wake: statewatch.NewSignal()}
	if len(readers) > 0 {
		host.readArtifact = readers[0]
	}
	go host.run()
	return host, nil
}

func (h *Host) Close() error {
	h.cancel()
	<-h.done
	return h.stopGateway()
}

// reconcile brings the Gateway to the saved settings. It reports whether the
// settings could not be read, which is retried on a backoff.
func (h *Host) reconcile() (unreadable bool) {
	settings, token, err := h.admin.ReadRuntimeConfig(h.ctx, h.endpoint)
	if err != nil {
		if cause := err.Error(); cause != h.lastConfigCause {
			h.lastConfigCause = cause
			h.log.Warn("discord runtime config unreadable", "module", "discord", "effect", "Discord stays disconnected", "config_revision", settings.Revision, "cause", cause)
			h.observeFailure(settings, err)
		}
		return true
	}
	h.lastConfigCause = ""
	if !settings.Enabled {
		if h.stopGateway() == nil {
			h.log.Debug("discord disabled; gateway stopped if running", "module", "discord", "config_revision", settings.Revision)
		}
		return
	}
	h.mu.Lock()
	unchanged := h.gateway != nil && h.settings.Revision == settings.Revision &&
		h.settings.CredentialGeneration == settings.CredentialGeneration
	failedSame := h.failedRevision == settings.Revision && h.failedGeneration == settings.CredentialGeneration
	h.mu.Unlock()
	if unchanged || failedSame {
		return
	}
	if h.waitingToReconnect(settings) {
		return
	}
	h.log.Debug("discord config read; starting gateway", "module", "discord", "integration_id", settings.IntegrationID,
		"config_revision", settings.Revision, "binding_revision", settings.BindingRevision,
		"credential_generation", settings.CredentialGeneration, "operator_id", settings.OperatorID, "dm_channel_id", settings.DMChannelID)
	_ = h.stopGateway()
	destination := seam.DiscordDestination{IntegrationID: settings.IntegrationID, BotID: settings.BotID,
		OperatorID: settings.OperatorID, DMChannelID: settings.DMChannelID,
		BindingRev: settings.BindingRevision, ConfigRev: int64(settings.Revision)}
	var gateway *Gateway
	gateway, err = NewGateway(GatewayConfig{BotToken: token, Endpoint: h.endpoint, Destination: destination,
		Ingress: h.ingress, IsCurrent: func(ctx context.Context, d seam.DiscordDestination) bool {
			return h.admin.IsCurrentBinding(ctx, h.endpoint, d)
		}, ImportAttachment: h.importAttachment, OnReady: func(d seam.DiscordDestination) { h.observeReady(settings, d) },
		OnError: func(cause error) { h.observeFailure(settings, cause) },
		OnLost:  func(cause error) { h.connectionLost(settings, gateway, cause) }})
	if err != nil {
		h.markFailed(settings)
		h.observeFailure(settings, err)
		return
	}
	h.mu.Lock()
	h.gateway, h.settings, h.dest, h.ready = gateway, settings, destination, false
	h.mu.Unlock()
	if err = gateway.Open(h.ctx); err != nil {
		h.mu.Lock()
		if h.gateway == gateway {
			h.gateway, h.ready = nil, false
		}
		h.mu.Unlock()
		_ = gateway.Close()
		if permanentOpenFailure(err) {
			h.markFailed(settings)
		} else {
			h.scheduleReconnect(settings, err)
		}
		h.observeFailure(settings, err)
	}
	return false
}

// markFailed stops reconnect attempts for this exact configuration. A bad
// token or intent would otherwise re-identify on every look and exhaust
// Discord's daily identify limit; saving the settings again retries.
func (h *Host) markFailed(settings seam.DiscordAdminSettings) {
	h.mu.Lock()
	h.failedRevision, h.failedGeneration = settings.Revision, settings.CredentialGeneration
	h.mu.Unlock()
	h.log.Warn("discord connect failed; will not retry until settings are saved again", "module", "discord",
		"effect", "Discord stays disconnected until the settings are saved again",
		"config_revision", settings.Revision, "credential_generation", settings.CredentialGeneration)
}

func (h *Host) stopGateway() error {
	h.mu.Lock()
	gateway := h.gateway
	h.gateway, h.ready = nil, false
	h.mu.Unlock()
	if gateway == nil {
		return nil
	}
	return gateway.Close()
}

func (h *Host) observeReady(settings seam.DiscordAdminSettings, destination seam.DiscordDestination) {
	h.mu.Lock()
	if h.gateway == nil || h.settings.Revision != settings.Revision {
		h.mu.Unlock()
		return
	}
	h.dest, h.ready, h.reconnectWait = destination, true, 0
	h.mu.Unlock()
	err := h.admin.RecordConnectionObservation(h.ctx, h.endpoint, settings.Revision, destination.BindingRev,
		destination.BotID, "connected", "")
	if err != nil {
		h.log.Warn("discord connection observation failed", "module", "discord", "effect", "the Admin Discord status may show a stale state", "error_type", "observation_stale", "error", err.Error())
	}
	h.log.Info("discord gateway authenticated", "module", "discord", "integration_id", destination.IntegrationID,
		"binding_revision", destination.BindingRev, "config_revision", destination.ConfigRev)
	h.sessionChanged()
}

func (h *Host) observeFailure(settings seam.DiscordAdminSettings, cause error) {
	if settings.Revision == 0 {
		return
	}
	if len(cause.Error()) > 500 {
		cause = errors.New(cause.Error()[:500])
	}
	err := h.admin.RecordConnectionObservation(h.ctx, h.endpoint, settings.Revision, settings.BindingRevision,
		settings.BotID, "failed", cause.Error())
	if err != nil {
		h.log.Info("discord failure observation did not match current settings", "module", "discord", "receipt", true, "error_type", "observation_stale", "effect", "the failure was not recorded against newer settings", "cause", err.Error())
		return
	}
	h.log.Info("discord transport state changed", "module", "discord", "receipt", true, "integration_id", settings.IntegrationID,
		"config_revision", settings.Revision, "binding_revision", settings.BindingRevision, "cause", cause.Error())
}

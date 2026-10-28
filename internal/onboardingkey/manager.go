package onboardingkey

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"net/http"
	"sync"
)

type Manager struct {
	ctx     context.Context
	stop    context.CancelFunc
	owner   seam.OpaqueID
	connect seam.APIKeyConnector
	client  *http.Client
	mu      sync.Mutex
	closed  bool
	gate    chan struct{}
}

func New(parent context.Context, owner seam.OpaqueID, connect seam.APIKeyConnector) *Manager {
	ctx, stop := context.WithCancel(parent)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Manager{ctx: ctx, stop: stop, owner: owner, connect: connect, client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, gate: make(chan struct{}, 1)}
}
func (m *Manager) Owner() seam.OpaqueID { return m.owner }
func (m *Manager) Connect(ctx context.Context, request seam.APIKeyConnectRequest) (seam.APIKeyConnectReply, error) {
	if m == nil || ctx == nil || request.CommandID == "" || request.Action != "connect" || !request.Provider.Valid() || request.Secret == "" {
		return seam.APIKeyConnectReply{}, invalid("request_invalid")
	}
	operation, finish := m.Track(request.CommandID)
	defer finish()
	op, cancel := context.WithCancel(ctx)
	operationStop := context.AfterFunc(operation, cancel)
	defer operationStop()
	if operation.Err() != nil {
		cancel()
	}
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	defer cancel()
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	case <-op.Done():
		return seam.APIKeyConnectReply{}, op.Err()
	}
	m.mu.Lock()
	closed := m.closed
	m.mu.Unlock()
	if closed || m.connect.Connect == nil {
		return seam.APIKeyConnectReply{}, invalid("host_shutting_down")
	}
	secret := []byte(request.Secret)
	request.Secret = ""
	defer zero(secret)
	list := func(readCtx context.Context) (seam.APIKeyInventory, error) {
		models, err := discoverModels(readCtx, m.client, request.Provider, string(secret))
		if readCtx.Err() != nil {
			return seam.APIKeyInventory{}, readCtx.Err()
		}
		if err != nil {
			cause := terminalCause(err)
			return seam.APIKeyInventory{Models: []seam.ProviderModel{}, Cause: cause, AuthRejected: cause == "credential_rejected" || cause == "api_key_invalid"}, nil
		}
		return seam.APIKeyInventory{Models: models, Observed: true}, nil
	}
	return m.connect.Connect(op, request, secret, list)
}
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	m.mu.Unlock()
	if m.connect.Close != nil {
		m.connect.Close()
	}
	m.stop()
	m.client.CloseIdleConnections()
}
func zero(value []byte) {
	for i := range value {
		value[i] = 0
	}
}

func (m *Manager) Track(id seam.OpaqueID) (context.Context, func()) {
	if m.connect.Track != nil {
		return m.connect.Track(id)
	}
	ctx, cancel := context.WithCancel(m.ctx)
	return ctx, cancel
}
func (m *Manager) Cancel(ctx context.Context, id seam.OpaqueID) (seam.ConnectionCancelReply, error) {
	if id == "" || m.connect.Cancel == nil {
		return seam.ConnectionCancelReply{}, invalid("request_invalid")
	}
	out, err := m.connect.Cancel(ctx, id)
	out.SchemaVersion = seam.OnboardingAPIKeySchema
	return out, err
}

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jeffpierce/gormlin/internal/assets"
	"github.com/jeffpierce/gormlin/internal/lanui"
)

type remoteView struct {
	w        *windowStartup
	normal   *windowNormal
	address  string
	mu       sync.Mutex
	server   *http.Server
	sessions map[*lanui.SocketPageChannel]struct{}
	closing  bool
	cancel   context.CancelFunc
	done     chan struct{}
	viewers  sync.WaitGroup
}

func startRemoteView(w *windowStartup, normal *windowNormal, address string) *remoteView {
	ctx, cancel := context.WithCancel(context.Background())
	v := &remoteView{w: w, normal: normal, address: address, sessions: make(map[*lanui.SocketPageChannel]struct{}), cancel: cancel, done: make(chan struct{})}
	go v.run(ctx)
	return v
}

func (v *remoteView) run(ctx context.Context) {
	defer close(v.done)
	handler, err := lanui.AssetHandler(assets.Bundle())
	if err != nil {
		v.w.log.Error("remote assets unavailable", "module", "cli", "cause", err)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/lan/ws", v.socket)
	mux.HandleFunc("/lan/objects/", v.mediaObject)
	mux.HandleFunc("/lan/artifacts/", v.mediaArtifact)
	mux.Handle("/", handler)
	for {
		listener, err := net.Listen("tcp", v.address)
		if err != nil {
			v.w.log.Error("remote listener failed; retrying", "module", "cli", "address", v.address, "cause", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
				continue
			}
		}
		server := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		v.mu.Lock()
		if v.closing {
			v.mu.Unlock()
			_ = listener.Close()
			return
		}
		v.server = server
		v.mu.Unlock()
		v.w.log.Info("remote listener serving", "module", "cli", "receipt", true, "url", "http://"+listener.Addr().String(), "build_version", assets.BuildVersion)
		err = server.Serve(listener)
		if ctx.Err() != nil || errors.Is(err, http.ErrServerClosed) {
			return
		}
		v.w.log.Error("remote listener stopped; retrying", "module", "cli", "address", v.address, "cause", err)
	}
}

func (v *remoteView) socket(w http.ResponseWriter, r *http.Request) {
	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		return origin == "http://"+r.Host || origin == "https://"+r.Host
	}}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		v.w.log.Warn("remote upgrade failed", "module", "bridge", "cause", err)
		return
	}
	ch, err := lanui.NewSocketPageChannel(conn, lanui.PageChannelOptions{}, v.w.log)
	if err != nil {
		v.w.log.Error("remote channel failed", "module", "bridge", "cause", err)
		if closeErr := conn.Close(); closeErr != nil {
			v.w.log.Warn("remote socket close failed", "cause", closeErr)
		}
		return
	}
	v.mu.Lock()
	if v.closing {
		v.mu.Unlock()
		_ = ch.Close()
		return
	}
	v.sessions[ch] = struct{}{}
	v.viewers.Add(1)
	v.mu.Unlock()
	defer func() { v.mu.Lock(); delete(v.sessions, ch); v.mu.Unlock(); v.viewers.Done() }()
	if err := v.serveViewer(r.Context(), ch); err != nil {
		v.w.log.Warn("remote viewer ended", "module", "bridge", "cause", err)
	}
}

func (v *remoteView) Close() error {
	v.cancel()
	v.mu.Lock()
	v.closing = true
	server := v.server
	channels := make([]*lanui.SocketPageChannel, 0, len(v.sessions))
	for ch := range v.sessions {
		channels = append(channels, ch)
	}
	v.mu.Unlock()
	var result error
	for _, ch := range channels {
		result = errors.Join(result, ch.Close())
	}
	if server != nil {
		result = errors.Join(result, server.Shutdown(context.Background()))
	}
	<-v.done
	v.viewers.Wait()
	if result != nil {
		return fmt.Errorf("remote shutdown: %w", result)
	}
	return nil
}

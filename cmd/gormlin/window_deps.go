package main

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/diaghost"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/singleinstance"
	"github.com/jeffpierce/gormlin/internal/usage"
)

// windowDeps holds boot-owned dependencies and the deferred configuration
// admission callback. runWindow calls it only after provider bootstrap.
type windowDeps struct {
	instance        *singleinstance.Holder
	configAuthority *config.Authority
	startConfig     func() error
	diagnostics     *diaghost.Service
	environment     *LoginEnvironmentCapture
	lateEnvironment <-chan struct{}
	flags           cliFlags
	cfg             config.Config
	rev             config.Snapshot
	gate            Gate // cef-gate result; boot rejects a windowed launch when the engine is missing
	homes           *homes.Homes
	usage           *usage.Store // the process's one usage store (usagecomposition.go)
	store           *conversation.Store
	standing        seam.Conversation
	log             *slog.Logger
	// activation carries an OS notification activation to the alerts authority
	// once composition has built one (activation.go). Nil is a valid, unwired
	// state: the host runs and receives no clicks.
	activation      *activationRelay
	workspaceRoot   string
	workspaceSource string
	autorunStage    string
	// afterReady runs once in its own goroutine when the normal host is
	// published (host-ready). Boot hangs the previous-session diagnostics here
	// so no old-log read sits on the path to the first painted chat. Nil is valid.
	afterReady func()
}

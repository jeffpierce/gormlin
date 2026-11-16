package main

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/billing"
	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/discord"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/heartbeatruntime"
	"github.com/jeffpierce/gormlin/internal/imageimport"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/onboardinglocal"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/runartifacts"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/teams"
	"github.com/jeffpierce/gormlin/internal/toolface"
	"github.com/jeffpierce/gormlin/internal/workexecution"
)

type windowNormal struct {
	facePermissions  *toolface.FacePermissions
	dag              *dagcontrol.Service
	work             *workexecution.Executor
	goals            *goalruntime.Runtime
	pricing          *pricingHost
	billing          *billing.Host
	goalUsage        *goalUsageObserver
	recoverGoals     func(context.Context) error
	retryChildWakes  func(context.Context) error
	childWakeRetry   <-chan struct{}
	checkInGoals     func(context.Context) error
	authority        *message.Authority
	policyParks      *policyParkHost
	teams            *teams.Host
	heartbeats       *heartbeatruntime.Service
	presence         *agentPresenceRuntime
	review           *review.Host
	runArtifacts     *runartifacts.Store
	alerts           interface{ Close() }
	discordHost      *discord.Host
	mcpClients       *externalMCPClients
	palace           *palacestore.Store
	palaceIndex      *palacestore.IndexService
	palaceMaint      palaceMaintenanceWiring
	palaceBootstrap  palaceBootstrapWiring
	toolFace         *toolface.FaceSet
	localModels      *onboardinglocal.Manager
	codexInstall     seam.CodexInstaller
	onboardingAPIKey seam.OnboardingAPIKey
	workspaceChooser seam.WorkspaceChooser
	imports          *imageimport.Service
	browser          *browserWiring
	deps             bridge.Deps
	router           *bridge.Router
	ready            hostReady
}

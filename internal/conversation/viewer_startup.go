package conversation

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type viewerStartupTargets struct {
	route  hubRoute
	active seam.OpaqueID
}

// OpenViewerStartup publishes a fresh viewer endpoint and its first attachment.
// The host passes its bound desktop endpoint, whose registered process evidence
// also applies to the viewer router running in that process.
func (s *Store) OpenViewerStartup(ctx context.Context, desktop seam.SurfaceEndpoint) (endpoint seam.SurfaceEndpoint, opened seam.ConversationMutation, err error) {
	start := time.Now()
	var target seam.OpaqueID
	var cause any
	defer func() {
		log := s.log.Info
		effect := "viewer_attached"
		if err != nil {
			log = s.log.Warn
			effect, cause = "viewer_not_opened", err
		}
		log("conversation.viewer.startup", "module", "conversation", "endpoint_id", endpoint.EndpointID,
			"conversation_id", target, "elapsed_ms", time.Since(start).Milliseconds(), "effect", effect, "cause", cause)
	}()

	files := transcriptFilesForHomes(s.homes)
	if files == nil {
		return endpoint, opened, errors.New("conversation: viewer startup requires an open transcript authority")
	}
	for {
		hub.mu.Lock()
		live.mu.Lock()
		targets, captureErr := s.viewerStartupTargetsLocked(ctx, desktop)
		live.mu.Unlock()
		hub.mu.Unlock()
		if captureErr != nil {
			return endpoint, opened, captureErr
		}
		target = targets.active
		if target == "" {
			target = targets.route.conversation
		}
		var changed bool
		endpoint, opened, changed, cause, err = s.openCapturedViewer(ctx, files, desktop, targets, target)
		if !changed {
			if err == nil {
				target = opened.Conversation.ConversationID
			}
			return endpoint, opened, err
		}
	}
}

// Caller holds hub.mu then live.mu. The desktop already loaded the standing route.
func (s *Store) viewerStartupTargetsLocked(ctx context.Context, desktop seam.SurfaceEndpoint) (viewerStartupTargets, error) {
	if _, err := selectionForEndpointLocked(ctx, desktop); err != nil {
		return viewerStartupTargets{}, err
	}
	if hub.dataHomes != s.homes || live.primaryWindowEndpoint != desktop.EndpointID {
		return viewerStartupTargets{}, windowBindingError("Viewer startup requires the bound desktop window.")
	}
	route := hub.routes[StandingAgentID]
	if route == nil || route.conversation == "" {
		return viewerStartupTargets{}, catalogError(seam.CodeConversationMissing, "standing_route_missing", "The host has no saved Main route.")
	}
	return viewerStartupTargets{route: *route, active: hub.primaryWindowActive}, nil
}

func (s *Store) openCapturedViewer(ctx context.Context, files *TranscriptFiles, desktop seam.SurfaceEndpoint,
	targets viewerStartupTargets, target seam.OpaqueID) (endpoint seam.SurfaceEndpoint, opened seam.ConversationMutation, changed bool, cause string, err error) {
	main := targets.route.conversation
	// Archive/delete hold these exact lifecycle leases through placement,
	// attachment closure and route repair. Commits hold their head lock before hub.mu.
	lease, err := s.homes.ConversationLifecycle().Acquire(ctx, string(main), string(target))
	if err != nil {
		return endpoint, opened, false, "", err
	}
	defer lease.Release()

	mainCut, err := captureViewerCut(files, main)
	if err != nil {
		return endpoint, opened, false, "", err
	}
	targetCut := mainCut
	if target != main {
		targetCut, err = captureViewerCut(files, target)
		if err != nil {
			return endpoint, opened, false, "", err
		}
	}
	routeTarget, readErr := readViewerCoordinate(ctx, files, main)
	selected := routeTarget
	cause = "primary_active_tab"
	if targets.active == "" {
		cause = "primary_has_no_active_tab"
	} else if readErr == nil && target != main {
		selected, readErr = readViewerCoordinate(ctx, files, target)
		var typed seam.TypedError
		if errors.As(readErr, &typed) && typed.Code == seam.CodeConversationMissing {
			// A late desktop save or failed archive cleanup can leave a stale ID.
			selected, readErr, cause = routeTarget, nil, typed.UnderlyingCause.Type
		}
	}

	// Qualify both reads before taking either commit lock. Recheck the source
	// under the locks so a concurrent append cannot publish a stale ready head.
	defer files.lockCommits("viewer_startup", string(main), string(target))()
	for _, cut := range []viewerCoordinateCut{mainCut, targetCut} {
		current, checkErr := viewerSourceInfo(cut.path)
		if checkErr != nil {
			return endpoint, opened, false, "", checkErr
		}
		if !cut.matches(current) {
			s.log.Debug("conversation viewer startup coordinate changed", "module", "conversation",
				"conversation_id", target, "cause", string(transcriptIndexSnapshotChanged))
			return endpoint, opened, true, "", ctx.Err()
		}
	}

	hub.mu.Lock()
	defer hub.mu.Unlock()
	live.mu.Lock()
	defer live.mu.Unlock()
	current, err := s.viewerStartupTargetsLocked(ctx, desktop)
	if err != nil || current != targets {
		return endpoint, opened, err == nil, "", err
	}
	if readErr != nil {
		return endpoint, opened, false, "", readErr
	}

	orphanMem.mu.Lock()
	defer orphanMem.mu.Unlock()
	process, ok := orphanMem.processes[desktop.EndpointID]
	if !ok || !validProcessIdentity(process.Identity) {
		return endpoint, opened, false, "", orphanHeld("process_identity_missing", "The desktop has no registered host process identity.")
	}
	endpoint = seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID(), PrincipalID: desktop.PrincipalID}
	for live.endpoints[endpoint.EndpointID] != nil || orphanMem.processes[endpoint.EndpointID].Identity.PID != 0 {
		endpoint.EndpointID = seam.NewOpaqueID()
	}
	attachment := newAttachmentLocked(endpoint.EndpointID, selected.ConversationID)
	orphanMem.processes[endpoint.EndpointID] = process
	live.endpoints[endpoint.EndpointID] = &liveEndpoint{endpoint: endpoint,
		viewerWindow: &windowEntry{WindowID: string(seam.NewOpaqueID()), Tabs: []string{}}}
	live.attachments[attachment.AttachmentID] = attachment
	// Journal acknowledgements update the stored attachment in place.
	initial := *attachment
	route := seam.StandingRoute{RouteID: targets.route.id, RouteKey: string(targets.route.key), Revision: targets.route.revision, Target: routeTarget}
	opened = seam.ConversationMutation{StandingRoute: route, Conversation: selected, Attachment: &initial, CatalogRevision: hub.catalogRev}
	return endpoint, opened, false, cause, nil
}

func readViewerCoordinate(ctx context.Context, files *TranscriptFiles, id seam.OpaqueID) (seam.ConversationCoordinate, error) {
	head, generation, owner, err := files.indexedCoordinate(ctx, string(id), "viewer_startup_coordinate")
	return projectCoordinate(id, head, generation, owner, err)
}

type viewerCoordinateCut struct {
	path string
	info os.FileInfo
}

func captureViewerCut(files *TranscriptFiles, id seam.OpaqueID) (viewerCoordinateCut, error) {
	path, _, err := files.path(string(id))
	if err != nil {
		return viewerCoordinateCut{}, err
	}
	info, err := viewerSourceInfo(path)
	return viewerCoordinateCut{path, info}, err
}

func viewerSourceInfo(path string) (os.FileInfo, error) {
	info, err := statTranscript(path)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return info, err
}

func (c viewerCoordinateCut) matches(info os.FileInfo) bool {
	if c.info == nil || info == nil {
		return c.info == nil && info == nil
	}
	return os.SameFile(c.info, info) && c.info.Size() == info.Size() && c.info.ModTime().Equal(info.ModTime())
}

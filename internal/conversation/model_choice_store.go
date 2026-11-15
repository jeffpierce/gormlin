package conversation

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// modelChoiceFact is the conversation-fact line a conversation's model choice
// is stored as in its transcript; the last such line wins.
type modelChoiceFact struct {
	Route    *seam.RouteModelIntent `json:"route,omitempty"`
	Effort   string                 `json:"effort,omitempty"`
	Window   string                 `json:"window,omitempty"`
	Revision int64                  `json:"revision"`
}

const modelChoiceFactName = "model_choice"

// loadConversationChoice returns the conversation's saved choice from memory,
// reading its transcript fact line the first time this process asks.
func loadConversationChoice(ctx context.Context, conversationID seam.OpaqueID) (liveModelChoice, bool, error) {
	release, err := acquireChoiceTransaction(ctx, conversationID)
	if err != nil {
		return liveModelChoice{}, false, err
	}
	defer release()
	return loadConversationChoiceLocked(ctx, conversationID)
}

// The caller owns this conversation's transaction shard.
func loadConversationChoiceLocked(ctx context.Context, conversationID seam.OpaqueID) (liveModelChoice, bool, error) {
	if err := ctx.Err(); err != nil {
		return liveModelChoice{}, false, err
	}
	live.mu.Lock()
	cached, ok := live.choices[conversationID]
	live.mu.Unlock()
	if ok {
		return cloneLiveModelChoice(cached), true, nil
	}
	var fact modelChoiceFact
	found, err := lastConversationFact(ctx, string(conversationID), modelChoiceFactName, &fact)
	if err != nil || !found {
		return liveModelChoice{}, false, err
	}
	choice := liveModelChoice{route: fact.Route, effort: fact.Effort, window: fact.Window, revision: fact.Revision}
	live.mu.Lock()
	live.choices[conversationID] = choice
	live.mu.Unlock()
	return cloneLiveModelChoice(choice), true, nil
}

// storeConversationChoice appends the fact line, then caches it.
func storeConversationChoice(ctx context.Context, conversationID seam.OpaqueID, choice liveModelChoice) error {
	ctx, flushNotifications := stateNotificationScope(ctx)
	defer flushNotifications()
	release, err := acquireChoiceTransaction(ctx, conversationID)
	if err != nil {
		return err
	}
	defer release()
	return storeConversationChoiceLocked(ctx, conversationID, choice)
}

func storeConversationChoiceLocked(ctx context.Context, conversationID seam.OpaqueID, choice liveModelChoice) error {
	err := appendConversationFact(ctx, string(conversationID), modelChoiceFactName,
		modelChoiceFact{Route: choice.route, Effort: choice.effort, Window: choice.window, Revision: choice.revision})
	if err != nil {
		// The append may have reached disk despite a reported sync/close failure.
		// Force the next read through transcript reconciliation instead of using
		// a cached pre-append choice with an already-used revision.
		live.mu.Lock()
		delete(live.choices, conversationID)
		live.mu.Unlock()
		notifyStateContext(ctx, seam.StateTopicConversationModelChoice, string(conversationID), 0)
		slog.Default().Warn("conversation.model_choice.append_failed", "module", "conversation", "conversation_id", conversationID,
			"revision", choice.revision, "cause", err.Error(), "effect", "cached choice discarded; refresh reconciles transcript")
		return err
	}
	live.mu.Lock()
	live.choices[conversationID] = cloneLiveModelChoice(choice)
	live.mu.Unlock()
	notifyStateContext(ctx, seam.StateTopicConversationModelChoice, string(conversationID), choice.revision)
	return nil
}

var (
	modelDefaultMu     sync.Mutex
	modelDefaultCached *seam.RouteModelIntent
)

const modelDefaultSection = "model_default"

type modelDefaultSetting struct {
	RouteModel *seam.RouteModelIntent `json:"route_model"`
}

// loadModelDefault reads settings.json's model_default section and caches it
// for readers that have no Store.
func (s *Store) loadModelDefault() (*seam.RouteModelIntent, error) {
	var setting modelDefaultSetting
	if _, err := s.homes.Settings.Read(modelDefaultSection, &setting); err != nil {
		return nil, err
	}
	modelDefaultMu.Lock()
	defer modelDefaultMu.Unlock()
	modelDefaultCached = nil
	if setting.RouteModel != nil && setting.RouteModel.SelectionComplete() {
		modelDefaultCached = setting.RouteModel
	}
	return modelDefaultCached, nil
}

func (s *Store) saveModelDefault(choice seam.RouteModelIntent) error {
	if err := s.homes.Settings.Write(modelDefaultSection, modelDefaultSetting{RouteModel: routeModelIntentPointer(choice)}); err != nil {
		return err
	}
	modelDefaultMu.Lock()
	modelDefaultCached = routeModelIntentPointer(choice)
	modelDefaultMu.Unlock()
	notifyState(seam.StateTopicConversationModelChoice, modelChoiceEverywhere, 0)
	return nil
}

func cachedModelDefault() *seam.RouteModelIntent {
	modelDefaultMu.Lock()
	defer modelDefaultMu.Unlock()
	if modelDefaultCached == nil {
		return nil
	}
	return routeModelIntentPointer(*modelDefaultCached)
}

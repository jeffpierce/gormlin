package providerhost

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/modeldiscovery"
	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Source models implements contracts/catalog/source-models.v1.md: list a
// provider's models for a credential this machine already has, so nobody types
// a model ID. The host resolves the credential itself. The resolved value lives
// only in the call frame below; it never reaches the reply, a log line, a
// receipt, a diagnostic, an error message, or durable storage. Enrolled route
// inventories are retained without credentials or bindings, with short host-
// side suppression for repeated account reads.

// KeyedModelLister lists one provider's models for a bearer/API-key credential
// against that provider's fixed official origin. It is satisfied by the existing
// decoders in internal/onboardingkey/discovery.go once that package exports an
// entry point; it is injected rather than reimplemented so there is exactly one
// copy of each provider's inventory decode.
type KeyedModelLister func(ctx context.Context, provider seam.APIKeyProvider, credential string) ([]seam.ProviderModel, error)

// OllamaModelLister lists /api/tags on a host-observed endpoint. credential is
// empty for the local daemon and a bearer token for the cloud relay.
type OllamaModelLister func(ctx context.Context, endpoint, credential string, cloud bool) ([]seam.ProviderModel, error)

// SourceModelsCommand is the host side of gormlin.source-models.v1.
type SourceModelsCommand struct {
	owner  seam.OpaqueID
	keyed  KeyedModelLister
	ollama OllamaModelLister
	signIn AnthropicSignInLister
	codex  CodexModelLister
	// accounts resolves the enrolled-account form from configuration authority.
	accounts          AccountRouteResolver
	accountsExact     AccountRouteSelector
	accountCredential AccountCredentialLister
	runtime           *providerruntime.Registry
	modelDiscovery    *modeldiscovery.Authority
	accountListings   sourceModelsAccountListingGuard
	log               *slog.Logger
	now               func() time.Time
}

// SourceModelsOption wires one additional listing path after construction, so a
// host that has the dependency can supply it without every caller changing.
type SourceModelsOption func(*SourceModelsCommand)

// NewSourceModels builds the listing command. A nil lister is a valid, unwired
// state: the affected kind is refused with unsupported rather than reported as
// an empty or unavailable inventory it never observed.
func NewSourceModels(owner seam.OpaqueID, keyed KeyedModelLister, ollama OllamaModelLister, log *slog.Logger, options ...SourceModelsOption) *SourceModelsCommand {
	if log == nil {
		log = slog.Default()
	}
	if ollama == nil {
		ollama = listOllamaModels
	}
	command := &SourceModelsCommand{owner: owner, keyed: keyed, ollama: ollama, log: log,
		now: time.Now, accountListings: newSourceModelsAccountListingGuard(60 * time.Second)}
	for _, option := range options {
		if option != nil {
			option(command)
		}
	}
	return command
}

// Owner is the principal this command was composed for.
func (c *SourceModelsCommand) Owner() seam.OpaqueID {
	if c == nil {
		return ""
	}
	return c.owner
}

// List performs one bounded authenticated listing request: no inference, no paid
// completion, no endpoint other than the provider's fixed origin or the
// host-observed local endpoint.
func (c *SourceModelsCommand) List(ctx context.Context, request seam.SourceModelsRequest) (seam.SourceModelsReply, error) {
	if c == nil {
		return seam.SourceModelsReply{}, machineFactError(seam.CodeRouteUnavailable, "source_models_unavailable",
			"Gormlin has no model listing for this host endpoint right now. List the source again once the host reports ready.")
	}
	if ctx == nil || ctx.Err() != nil {
		return seam.SourceModelsReply{}, machineFactError(seam.CodeRouteUnavailable, "source_models_cancelled",
			"This model listing stopped before it observed an inventory. List the source again.")
	}
	if request.PrincipalID == "" || (c.owner != "" && request.PrincipalID != c.owner) {
		return seam.SourceModelsReply{}, machineFactError(seam.CodeProtocolUnqualified, "source_models_principal_invalid",
			"This model listing arrived for a different host endpoint. List the source again from the current surface.")
	}
	// Exactly one form: one discovery row, or one enrolled account. A request
	// that mixes them, or names neither, is refused before any resolution.
	if !request.ValidForm() {
		return seam.SourceModelsReply{}, machineFactError(seam.CodeProtocolUnqualified, "source_models_identity_invalid",
			"This model listing named no command and no single source. List one discovered source or one enrolled account.")
	}
	listCtx, cancel := context.WithTimeout(ctx, seam.SourceModelsDeadline)
	defer cancel()
	started := c.now()
	sourceID := request.SourceID
	if request.SourceModelsAccountForm() {
		sourceID = seam.SourceModelsAccountSourceID(request.AccountID)
	}
	models, route, cause := c.observe(listCtx, request)
	reply := seam.SourceModelsReply{SchemaVersion: seam.SourceModelsSchema, CommandID: request.CommandID,
		SourceID: sourceID, AccountID: request.AccountID, RouteTypeID: route.RouteTypeID,
		RouteInstanceID: route.RouteInstanceID, RouteGeneration: route.RouteGeneration,
		ConfigRevision: route.ConfigRevision, CredentialReferenceID: route.CredentialReferenceID,
		CredentialGeneration: route.CredentialGeneration,
		ObservationID:        route.ObservationID,
		ServedFrom:           route.ServedFrom,
		Age:                  route.Age,
		ObservedAt:           c.now().UTC().Format(time.RFC3339Nano),
		Models:               []seam.ProviderModel{}, InventoryObserved: cause == ""}
	if cause != "" {
		reply.CauseType, reply.CauseDetail = cause, route.CauseDetail
	} else {
		if len(models) > seam.ProviderModelLimit {
			reply.InventoryObserved = false
			reply.CauseType = seam.SourceModelsCauseInventoryInvalid
			models = nil
		}
		if reply.CauseType == "" {
			reply.Models = append(reply.Models, models...)
		}
	}
	if route.ObservationTime != "" {
		reply.ObservedAt = route.ObservationTime
	}
	if !request.SourceModelsAccountForm() {
		c.log.Info("source models observed", "module", "providerhost", "operation_id", string(request.CommandID),
			"source_id", reply.SourceID, "account_id", request.AccountID, "route_type_id", route.RouteTypeID,
			"route_instance_id", route.RouteInstanceID, "route_generation", route.RouteGeneration,
			"config_revision", route.ConfigRevision, "credential_generation", route.CredentialGeneration,
			"observation_id", reply.ObservationID, "provider", string(request.Provider), "kind", string(request.Kind),
			"state", sourceModelsState(reply.InventoryObserved), "cause_type", string(reply.CauseType),
			"cause_detail", reply.CauseDetail, "models", len(reply.Models),
			"duration_ms", c.now().Sub(started).Milliseconds())
	}
	return reply, nil
}

// observe resolves the credential and performs the listing. The credential is
// held in this frame only and is passed straight into the lister.
// It returns the resolved route type for the account form and "" for the
// discovery form, which names a candidate rather than an enrolled route.
func (c *SourceModelsCommand) observe(ctx context.Context, request seam.SourceModelsRequest) ([]seam.ProviderModel, SourceModelsAccountRoute, seam.SourceModelsCause) {
	if request.SourceModelsAccountForm() {
		return c.listAccount(ctx, request)
	}
	models, cause := c.observeDiscovered(ctx, request)
	return models, SourceModelsAccountRoute{}, cause
}

// observeDiscovered is the discovery form, unchanged: the host re-derives the
// candidate the request names and refuses coordinates it did not publish.
func (c *SourceModelsCommand) observeDiscovered(ctx context.Context, request seam.SourceModelsRequest) ([]seam.ProviderModel, seam.SourceModelsCause) {
	if !sourceModelsCandidate(request) {
		return nil, seam.SourceModelsCauseUnsupported
	}
	switch request.Kind {
	case seam.CredentialSourceKindEnv:
		if request.Provider == seam.CredentialSourceProviderOllama {
			credential, present := os.LookupEnv(request.EnvName)
			if !present || credential == "" {
				return nil, seam.SourceModelsCauseCredentialAbsent
			}
			return c.listOllama(ctx, sourceModelsCloudOrigin, credential, true)
		}
		provider, ok := sourceModelsKeyedProvider(request.Provider)
		if !ok {
			return nil, seam.SourceModelsCauseUnsupported
		}
		credential, present := os.LookupEnv(request.EnvName)
		if !present || credential == "" {
			return nil, seam.SourceModelsCauseCredentialAbsent
		}
		return c.listKeyed(ctx, provider, credential)
	case seam.CredentialSourceKindClaudeSignInFile:
		return c.listSignInFile(ctx, request)
	case seam.CredentialSourceKindOllamaLocal:
		return c.listOllama(ctx, request.Endpoint, "", false)
	case seam.CredentialSourceKindOllamaSignedIn:
		if credentialsource.ProbeOllamaLocalAccount(ctx, request.Endpoint) != nil {
			return nil, seam.SourceModelsCauseProviderUnavailable
		}
		return c.listOllama(ctx, request.Endpoint, "", true)
	case seam.CredentialSourceKindCodexExecutable:
		// The 2026-09-22 codex arm (source_models_codex.go). An executable row
		// is still not a credential; this arm lists by asking the program, which
		// is the only authority for the models it will accept.
		return c.listCodex(ctx, request)
	default:
		return nil, seam.SourceModelsCauseUnsupported
	}
}

func (c *SourceModelsCommand) listKeyed(ctx context.Context, provider seam.APIKeyProvider, credential string) ([]seam.ProviderModel, seam.SourceModelsCause) {
	if c.keyed == nil {
		return nil, seam.SourceModelsCauseUnsupported
	}
	models, err := c.keyed(ctx, provider, credential)
	if err != nil {
		return nil, sourceModelsCause(ctx, err)
	}
	return models, ""
}

func (c *SourceModelsCommand) listOllama(ctx context.Context, endpoint, credential string, cloud bool) ([]seam.ProviderModel, seam.SourceModelsCause) {
	if c.ollama == nil {
		return nil, seam.SourceModelsCauseUnsupported
	}
	models, err := c.ollama(ctx, endpoint, credential, cloud)
	if err != nil {
		return nil, sourceModelsCause(ctx, err)
	}
	return models, ""
}

// sourceModelsCandidate re-derives the discovery candidate the request names and
// refuses coordinates this host did not publish. It does no I/O, so it never
// reports a machine fact of its own.
func sourceModelsCandidate(request seam.SourceModelsRequest) bool {
	switch request.Kind {
	case seam.CredentialSourceKindEnv:
		if request.EnvName == "" || request.Endpoint != "" {
			return false
		}
		if request.SourceID != "env:"+string(request.Provider)+":"+request.EnvName {
			return false
		}
		for _, name := range seam.CredentialDiscoveryEnvNames[request.Provider] {
			if name == request.EnvName {
				return true
			}
		}
		return false
	case seam.CredentialSourceKindClaudeSignInFile:
		return request.SourceID == "file:anthropic:claude-signin" &&
			request.Provider == seam.CredentialSourceProviderAnthropic &&
			request.EnvName == "" && request.Endpoint == ""
	case seam.CredentialSourceKindOllamaLocal:
		return request.SourceID == "endpoint:ollama:local" &&
			request.Provider == seam.CredentialSourceProviderOllama &&
			request.EnvName == "" && request.Endpoint == seam.CredentialDiscoveryOllamaEndpoint
	case seam.CredentialSourceKindOllamaSignedIn:
		return request.SourceID == "account:ollama:signed-in" &&
			request.Provider == seam.CredentialSourceProviderOllama && request.EnvName == "" &&
			request.Endpoint == seam.CredentialDiscoveryOllamaEndpoint
	case seam.CredentialSourceKindCodexExecutable:
		return request.SourceID == "native:codex:executable" &&
			request.Provider == seam.CredentialSourceProviderCodex
	default:
		return false
	}
}

func sourceModelsKeyedProvider(provider seam.CredentialSourceProvider) (seam.APIKeyProvider, bool) {
	switch provider {
	case seam.CredentialSourceProviderAnthropic:
		return seam.APIKeyProviderAnthropic, true
	case seam.CredentialSourceProviderOpenAI:
		return seam.APIKeyProviderOpenAI, true
	case seam.CredentialSourceProviderGemini:
		return seam.APIKeyProviderGemini, true
	default:
		return "", false
	}
}

func sourceModelsState(observed bool) string {
	if observed {
		return "inventory-observed"
	}
	return "inventory-unobserved"
}

var _ seam.SourceModels = (*SourceModelsCommand)(nil)

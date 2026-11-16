/** One route setup session shared by Admin and onboarding. Connect enrolls through the canonical host authority. */
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { ProviderTopology } from '../bridge/generated/providers.gen';
import { type ProviderRouteEnrollment } from '../bridge/generated/providers.gen';
import type { DiscoveredCredentialSource } from '../bridge/generated/providers.gen';
import { refusalPresentation } from '../bridge/refusalCause';
import { useOnboardingAPIKeys, type OnboardingAPIKeyController } from '../onboarding/useOnboardingAPIKeys';
import { apiKeyMetadata } from '../onboarding/apiKeyMetadata';
import { loadingScreen, routeScreen, unreadableScreen, type RouteScreen } from '../onboarding/providerRouteScreen';
import { useClaudeCodeSetup, type ClaudeCodeSetup } from '../onboarding/useClaudeCodeSetup';
import { useCodexInstall } from '../onboarding/useCodexInstall';
import { useRouteDiscovery } from '../onboarding/useRouteDiscovery';
import { DEFAULT_PROVIDER_ROUTE, providerRoute, type ProviderRouteId, } from '../providers/providerRoutes';
import { providerChoiceForRoute, routeKeyProvider } from './addAccountRoute';
import { codexAccountCount, codexSignInLine, effectiveScreen, ollamaCloudLine, ollamaCloudSource, ollamaHalfAccount, sourceInUse, type KeyChoice } from './addAccountExisting';
import { useOllamaEndpoint } from './ollamaEndpoint';
import { routeForSource, defaultAccountName, enrollmentFailureLine, enrollmentFailureState, observedRouteEnrollment, } from './providerAddAccount';
import { routeKind } from './providerAccounts';
import { connectionCancelLine } from '../bridge/providerConnectionCancel';
import { stateFor, type PresentationState } from '../state-vocab';
import { adminErrorText } from './adminErrorText';
const errorText = (e: unknown) => adminErrorText(e, 'Not confirmed');
/** A path the person chose through the OS picker: discovery is stateless and will not report it back. */
const pickedCodexSource = (path: string, installationPath: string): DiscoveredCredentialSource => ({
    source_id: `codex:user-picked:${installationPath}`, provider: 'codex', kind: 'codex-executable',
    label: path, state: 'found', endpoint: path, installation_path: installationPath, provenance: 'user-picked'
});
export function useAddAccount(client: HostClient, active: boolean, revision: number, taken: readonly string[], refreshTopology: () => Promise<ProviderTopology>, freshSetup = false, existing: ProviderTopology | null = null) {
    const [routeId, setRouteId] = useState<ProviderRouteId>(freshSetup ? 'ollama-local' : DEFAULT_PROVIDER_ROUTE);
    const [keyChoice, setKeyChoice] = useState<KeyChoice>('found');
    const [picked, setPicked] = useState<DiscoveredCredentialSource | null>(null);
    const [connecting, setConnecting] = useState(false);
    const [connectError, setConnectError] = useState<string | null>(null);
    const [connectErrorState, setConnectErrorState] = useState<PresentationState | undefined>();
    const [filePickPending, setFilePickPending] = useState(false);
    const [filePickError, setFilePickError] = useState<string | null>(null);
    const revisionRef = useRef(revision);
    revisionRef.current = revision;
    const sourceIntent = useRef<ProviderRouteEnrollment>();
    const cancelWanted = useRef(false), connectionRunning = useRef(false);
    const [cancelPending, setCancelPending] = useState(false);
    const lifetime = useRef(0);
    useEffect(() => {
        lifetime.current++;
        return () => {
            lifetime.current++;
            if (connectionRunning.current && sourceIntent.current)
                void client.cancelProviderRouteEnrollment(sourceIntent.current.command_id).catch(() => undefined);
        };
    }, [active, client]);
    const route = providerRoute(routeId);
    // Closing the form ends the session: the discovery hook drops its rows and stops
    // reading, and opening it again is a fresh bounded observation, not a stale one.
    const discovery = useRouteDiscovery(client, active);
    const setup = useClaudeCodeSetup(client);
    const codexInstall = useCodexInstall(client, active && routeId === 'openai-codex', discovery.recheck, freshSetup ? 'onboarding' : 'admin');
    const apiKeys: OnboardingAPIKeyController = useOnboardingAPIKeys(client.connectOnboardingAPIKey, freshSetup, client.cancelOnboardingAPIKey, client.uiEvent);
    // A path the person picked replaces whatever the host's own search found for that
    // one kind, and is otherwise an ordinary row.
    const sources = useMemo(() => {
        if (!discovery.sources)
            return null;
        if (!picked)
            return discovery.sources;
        return [...discovery.sources.filter((row) => !(row.provider === picked.provider && row.kind === picked.kind)), picked];
    }, [discovery.sources, picked]);
    const baseScreen: RouteScreen = useMemo(() => sources ? routeScreen(route, sources)
        : discovery.failure !== null ? unreadableScreen(discovery.failure) : loadingScreen(), [discovery.failure, route, sources]);
    const inUseBy = sourceInUse(existing, baseScreen.source);
    const chosenScreen = useMemo(() => effectiveScreen(baseScreen, routeId, keyChoice, inUseBy), [baseScreen, routeId, keyChoice, inUseBy]);
    const endpoint = useOllamaEndpoint(routeId, active, chosenScreen);
    const screen = endpoint.screen;
    const setOllamaEndpoint = useCallback((value: string) => { sourceIntent.current = undefined; endpoint.setText(value); }, [endpoint.setText]);
    // The Ollama on this computer: its found sign-in (cloud models), and the existing account, if any, that holds it without them.
    const cloud = useMemo(() => ollamaCloudSource(sources, screen.source), [sources, screen.source]);
    const joins = useMemo(() => {
        if (routeId !== 'ollama-local' || !screen.source || endpoint.labelSuffix) return undefined;
        const half = ollamaHalfAccount(existing);
        // A local-only account gains the cloud route only when this Ollama is signed in; a cloud-only one gains the local route.
        return half && (half.has === 'cloud' || cloud) ? half : undefined;
    }, [cloud, endpoint.labelSuffix, existing, routeId, screen.source]);
    const ollamaLine = routeId === 'ollama-local' && screen.source ? ollamaCloudLine(cloud, joins) : undefined;
    // The one place a paste field resolves to an api-key provider. A route that
    // declares none - the Claude subscription route - can never reach one.
    const keyProvider = routeKeyProvider(route, screen);
    // Opening the form starts a fresh discovery session.
    useEffect(() => {
        if (!active)
            return;
        setRouteId(freshSetup ? 'ollama-local' : DEFAULT_PROVIDER_ROUTE);
        setKeyChoice('found');
        setPicked(null);
        sourceIntent.current = undefined;
        setConnectError(null);
        setConnectErrorState(undefined);
        setFilePickPending(false);
        setFilePickError(null);
        setup.close();
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [active, freshSetup]);
    const setRoute = useCallback((next: ProviderRouteId) => {
        setRouteId(next);
        setKeyChoice('found');
        setPicked(null);
        sourceIntent.current = undefined;
        setConnectError(null);
        setConnectErrorState(undefined);
        setFilePickError(null);
        setup.close();
    }, [setup]);
    const recheck = useCallback(async () => {
        setConnectError(null);
        setConnectErrorState(undefined);
        setup.close();
        await discovery.recheck();
    }, [discovery, setup]);
    /** Runs the open consent panel's command, then re-reads the machine: the discovery row is the authority on the outcome, not the exit code. */
    const runSetupCommand = useCallback(async () => {
        const landed = await setup.run();
        if (landed || setup.panel === 'install')
            await discovery.recheck();
    }, [discovery, setup]);
    /**
     * The OS picker resolves the path; no typed field exists on this path. The reply's
     * row is discovery-shaped, so everything downstream treats it like a found row.
     */
    const pickFile = useCallback(() => {
        if (filePickPending)
            return;
        setFilePickPending(true);
        setFilePickError(null);
        client.pickNativeFile({
            command_id: crypto.randomUUID(), purpose: 'codex-executable'
        }).then((reply) => {
            if (reply.status === 'cancelled')
                return;
            if (reply.status !== 'selected' || !reply.path || !reply.installation_path) {
                setFilePickError(refusalPresentation(reply.cause_type || undefined)?.word ?? 'Not confirmed');
                return;
            }
            setPicked(pickedCodexSource(reply.path, reply.installation_path));
            sourceIntent.current = undefined;
        }).catch((e) => setFilePickError(errorText(e)))
            .finally(() => setFilePickPending(false));
    }, [client, filePickPending]);
    const canConnect = Boolean(!connecting && !cancelPending
        && setup.panel === 'none' && (screen.source || keyProvider !== undefined && apiKeys.status(keyProvider) !== 'connecting' && apiKeys.value(keyProvider).length > 0));
    const fail = useCallback((line: string) => {
        setConnectError(line);
        setConnectErrorState(stateFor('failed'));
    }, []);
    const connect = useCallback(async (): Promise<{
        accountId: string;
        routeInstanceId: string;
    } | null> => {
        if (!canConnect || connecting)
            return null;
        const session = lifetime.current;
        cancelWanted.current = false;
        connectionRunning.current = true;
        setConnecting(true);
        setConnectError(null);
        setConnectErrorState(undefined);
        try {
            if (screen.source) {
                const derived = routeForSource(screen.source);
                if (!derived) {
                    fail('This source has no known route.');
                    return null;
                }
                const choice = providerChoiceForRoute(route);
                // One Ollama on this computer is one account, named for the service, not for one of its two routes.
                const ollamaLocal = derived.route === 'ollama.local.proxy';
                const name = defaultAccountName(choice.label, ollamaLocal ? '' : routeKind(derived.route) || choice.label, taken, endpoint.labelSuffix);
                const cloudRequest = (account: { readonly account_id: string; readonly label: string }): ProviderRouteEnrollment => ({
                    command_id: crypto.randomUUID(), route_type_id: 'ollama.subscription.local-relay', execution_mode: 'ordinary',
                    account_id: account.account_id, account_label: account.label, account_purpose: 'local and cloud',
                    billing_lane_id: crypto.randomUUID(), billing_lane_label: `${account.label} cloud`,
                    route_instance_id: crypto.randomUUID(), route_label: `${account.label} cloud`,
                    credential_source_id: crypto.randomUUID(), credential_reference_id: crypto.randomUUID(),
                    base_url: derived.baseUrl, environment_name: '', local_only: false
                });
                // An account that already holds half of this Ollama gets the other half; nothing is registered twice.
                const joinsLocal = ollamaLocal && joins?.has === 'cloud' ? joins : undefined;
                const request: ProviderRouteEnrollment = sourceIntent.current ?? (ollamaLocal && joins?.has === 'local' ? cloudRequest(joins) : {
                    command_id: crypto.randomUUID(),
                    route_type_id: derived.route, execution_mode: derived.executionMode ?? 'ordinary',
                    ...(derived.nativeExecutable ? {
                        native_executable: derived.nativeExecutable
                    } : {}),
                    ...(derived.nativeInstallationPath ? { native_installation_path: derived.nativeInstallationPath } : {}),
                    account_id: joinsLocal?.account_id ?? crypto.randomUUID(), account_label: joinsLocal?.label ?? name,
                    account_purpose: routeKind(derived.route) || choice.label,
                    billing_lane_id: crypto.randomUUID(), billing_lane_label: joinsLocal ? `${joinsLocal.label} local` : name,
                    route_instance_id: crypto.randomUUID(), route_label: joinsLocal ? `${joinsLocal.label} local` : name,
                    credential_source_id: crypto.randomUUID(), credential_reference_id: crypto.randomUUID(),
                    base_url: derived.baseUrl, environment_name: derived.environmentName, local_only: derived.localOnly
                });
                sourceIntent.current = request;
                const epoch = lifetime.current;
                // One attempt per press. A failure whose outcome is unknown is reconciled once against the observed topology;
                // if it did not land, it is shown with its cause and the same intent is kept, so pressing Connect again resends
                // the same command id. Nothing is retried automatically.
                if (cancelWanted.current)
                    throw Object.assign(new Error('Cancellation requested; the same connection intent is retained for reconciliation.'), {
                        code: 'ERR-CANCELLED'
                    });
                try {
                    await client.enrollProviderRoute(request);
                }
                catch (cause) {
                    if (lifetime.current !== epoch)
                        return null;
                    const observed = await refreshTopology().catch(() => null);
                    if (!(observed && observedRouteEnrollment(observed, request)))
                        throw cause;
                }
                if (lifetime.current !== epoch)
                    return null;
                if (cancelWanted.current) {
                    fail('This connection committed before cancellation completed and is preserved.');
                    return null;
                }
                sourceIntent.current = undefined;
                // A signed-in Ollama also serves Ollama's cloud models: its cloud route joins the account just made.
                // If that step fails, the intent is kept, so pressing Connect again adds only the cloud route.
                if (cloud && !joinsLocal && request.route_type_id === 'ollama.local.proxy') {
                    const companion = cloudRequest({ account_id: request.account_id, label: request.account_label });
                    sourceIntent.current = companion;
                    try {
                        await client.enrollProviderRoute(companion);
                    }
                    catch (cause) {
                        if (lifetime.current !== epoch)
                            return null;
                        const observed = await refreshTopology().catch(() => null);
                        if (!(observed && observedRouteEnrollment(observed, companion))) {
                            fail(`Ollama is connected with its local models. Its cloud models were not added: ${errorText(cause)}. Press Connect to try again.`);
                            return null;
                        }
                    }
                    if (lifetime.current !== epoch)
                        return null;
                    sourceIntent.current = undefined;
                }
                void refreshTopology().catch(() => undefined);
                return {
                    accountId: request.account_id, routeInstanceId: request.route_instance_id
                };
            }
            else if (keyProvider !== undefined) {
                const connected = await apiKeys.connect(keyProvider, apiKeyMetadata(keyProvider));
                if (lifetime.current !== session)
                    return null;
                void refreshTopology().catch(() => undefined);
                if (cancelWanted.current) {
                    fail('This connection committed before cancellation completed and is preserved.');
                    return null;
                }
                return {
                    accountId: connected.account_id, routeInstanceId: connected.route_instance_id
                };
            }
        }
        catch (e) {
            if (lifetime.current === session) {
                void client.uiEvent({ level: 'warn', event: 'provider.route_connect_failed', surface: 'admin', cause: errorText(e).slice(0, 200) }).catch(() => undefined);
                setConnectError(enrollmentFailureLine(e));
                setConnectErrorState(enrollmentFailureState(e));
            }
        }
        finally {
            connectionRunning.current = false;
            if (lifetime.current === session)
                setConnecting(false);
        }
        return null;
    }, [apiKeys, canConnect, client, cloud, connecting, fail, joins, keyProvider, refreshTopology, route, screen.source, taken, endpoint.labelSuffix]);
    const cancelConnect = useCallback(async () => {
        if (cancelPending)
            return;
        cancelWanted.current = true;
        setCancelPending(true);
        const epoch = lifetime.current;
        try {
            const reply = sourceIntent.current
                ? await client.cancelProviderRouteEnrollment(sourceIntent.current.command_id)
                : keyProvider !== undefined ? await apiKeys.cancel(keyProvider) : null;
            if (reply && lifetime.current === epoch) {
                setConnectError(connectionCancelLine(reply));
                setConnectErrorState(stateFor('cancelled'));
            }
        }
        catch (cause) {
            if (lifetime.current === epoch)
                fail(`Cancellation was not confirmed: ${errorText(cause)}`);
        }
        finally {
            if (lifetime.current === epoch)
                setCancelPending(false);
        }
    }, [apiKeys, cancelPending, client, fail, keyProvider]);
    return {
        route, setRoute, screen, discoveryReading: discovery.reading, setup, codexInstall, runSetupCommand, recheck, apiKeyProvider: keyProvider, keyGuidance: route.keyGuidance, apiKeys, keyChoice, setKeyChoice,
        keyChoiceOffered: Boolean(baseScreen.alternativePaste && !inUseBy), codexSignInLine: codexSignInLine(codexAccountCount(existing)),
        canConnect, connecting, connectError, connectErrorState, connect, cancelConnect, cancelPending, connectHold: null as string | null,
        filePickPending, filePickError, pickFile, ollamaEndpoint: endpoint.text, ollamaEndpointOffered: endpoint.offered, setOllamaEndpoint, ollamaLine,
    };
}
export type AddAccountController = ReturnType<typeof useAddAccount>;

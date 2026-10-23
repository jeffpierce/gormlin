import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from 'react';
import type { HostClient, HostReady } from '../bridge/client';
import { chatBindingsFromTopology } from '../bridge/providerCatalog';
import type { ProviderTopologyPayload } from '../bridge/providerAdminWire';
import type { ProviderTopologyObservation } from '../admin/providerTopologyObservation';
import { subscribeProviderModelInvalidation } from '../bridge/providerModelInvalidationEvents';

type InFlight = { readonly source: string; readonly generation: number; readonly promise: Promise<ProviderTopologyPayload> };
const topologyErrorText = (cause: unknown): string => cause instanceof Error ? cause.message : 'Provider topology could not be read.';
const chatErrorText = (cause: unknown): string => cause instanceof Error ? cause.message : 'Chat models could not be verified. The earlier catalog is retained.';
const identityOf = (ready: HostReady | null) => ready?.endpoint === undefined ? null
  : [ready.endpoint.principal_id, ready.endpoint.endpoint_id, ready.endpoint.endpoint_generation, ready.endpoint.host_id].join(':');

export function useChatModelCatalog(client: HostClient, ready: HostReady | null, setReady: Dispatch<SetStateAction<HostReady | null>>) {
  const [busy, setBusy] = useState(false), [error, setError] = useState<string | null>(null), [revision, setRevision] = useState<number | null>(null);
  const [topologyView, setTopologyView] = useState<ProviderTopologyPayload | null>(null), [topologyBusy, setTopologyBusy] = useState(false);
  const [topologyError, setTopologyError] = useState<string | null>(null), [topologyStale, setTopologyStale] = useState(false), [observedAt, setObservedAt] = useState<string | null>(null);
  const readyRef = useRef(ready), sourceRef = useRef<string | null>(null), generation = useRef(0);
  const mounted = useRef(false), clientRef = useRef(client);
  const observedClient = useRef<HostClient | null>(null);
  const inFlight = useRef<InFlight | null>(null), topologyViewRef = useRef<ProviderTopologyPayload | null>(null);
  readyRef.current = ready; topologyViewRef.current = topologyView; clientRef.current = client;
  const source = identityOf(ready);

  const readTopology = useCallback((coalesce: boolean): Promise<ProviderTopologyPayload> => {
    const currentSource = sourceRef.current, currentGeneration = generation.current;
    if (!mounted.current || currentSource === null || identityOf(readyRef.current) !== currentSource || clientRef.current !== client)
      return Promise.reject(new Error('Wait for the host before reading provider topology.'));
    const existing = inFlight.current;
    if (existing && existing.source === currentSource && existing.generation === currentGeneration) {
      if (coalesce) return existing.promise;
      return existing.promise.catch(() => undefined).then(() => {
        if (sourceRef.current !== currentSource || generation.current !== currentGeneration) throw new Error('The host identity changed before provider topology could be refreshed.');
        return readTopology(false);
      });
    }
    const isCurrent = () => mounted.current && sourceRef.current === currentSource && generation.current === currentGeneration
      && identityOf(readyRef.current) === currentSource && clientRef.current === client;
    setTopologyBusy(true); setTopologyError(null);
    const promise = (async () => {
      try {
        const next = await client.readProviderTopology();
        if (!isCurrent()) throw new Error('A newer provider topology read superseded this one.');
        const expected = readyRef.current?.config_revision;
        if (expected !== undefined && next.config_revision < Number(expected)) throw new Error('The provider topology response is older than the current host configuration. Refresh again.');
        topologyViewRef.current = next;
        setTopologyView(next); setTopologyStale(false); setObservedAt(new Date().toISOString()); setTopologyError(null);
        return next;
      } catch (cause) {
        if (isCurrent()) { setTopologyError(topologyErrorText(cause)); setTopologyStale(topologyViewRef.current !== null); }
        throw cause;
      } finally {
        if (isCurrent()) { setTopologyBusy(false); if (inFlight.current?.generation === currentGeneration && inFlight.current.source === currentSource) inFlight.current = null; }
      }
    })();
    inFlight.current = { source: currentSource, generation: currentGeneration, promise };
    return promise;
  }, [client]);

  useEffect(() => {
    mounted.current = true;
    observedClient.current = client;
    generation.current += 1; sourceRef.current = source; topologyViewRef.current = null;
    setTopologyView(null); setTopologyError(null); setTopologyStale(false); setObservedAt(null); setTopologyBusy(false);
    setBusy(false); setError(null); setRevision(null);
    if (source !== null) void readTopology(true).catch(() => undefined);
    return () => { mounted.current = false; generation.current += 1; };
  }, [client, readTopology, source]);

  const refreshTopology = useCallback(() => readTopology(true), [readTopology]);
  const refreshChatModels = useCallback(async () => {
    const currentTicket = generation.current;
    const currentSource = sourceRef.current;
    setBusy(true); setError(null);
    try {
      if (!readyRef.current || sourceRef.current === null) throw new Error('Wait for the host before refreshing chat models.');
      const topology = await readTopology(false);
      if (generation.current !== currentTicket) throw new Error('A newer chat model read superseded this one.');
      // The host topology is also the source for the route inventory picker.
      // A held runtime has no activated legacy bindings; it is still a valid
      // topology read and must not make model discovery fail a second time.
      const bindings = topology.runtime_state === 'active' && topology.runtime_revision === topology.config_revision
        ? chatBindingsFromTopology(topology) : [];
      if (topology.config_revision < Number(readyRef.current.config_revision)) throw new Error('The model catalog response is older than the current host configuration. Refresh again.');
      setReady((previous) => {
        if (previous === null || identityOf(previous) !== currentSource || clientRef.current !== client || generation.current !== currentTicket) return previous;
        const remaining = new Map(bindings.map((binding) => [binding.model_binding_id, binding]));
        const ordered = previous.bindings.flatMap((binding) => {
          const current = remaining.get(binding.model_binding_id);
          if (!current) return [];
          remaining.delete(binding.model_binding_id);
          return [current];
        });
        return { ...previous, bindings: [...ordered, ...remaining.values()], config_revision: topology.config_revision };
      });
      setRevision(topology.config_revision);
      return topology;
    } catch (cause) {
      if (generation.current === currentTicket) setError(chatErrorText(cause));
      throw cause;
    } finally { if (generation.current === currentTicket) setBusy(false); }
  }, [client, readTopology, setReady]);

  useEffect(() => subscribeProviderModelInvalidation(() => { void refreshChatModels().catch(() => undefined); }), [refreshChatModels]);

  // Effects clear state after commit; never render the previous identity in that interval.
  const observationCurrent = mounted.current && sourceRef.current === source && observedClient.current === client;
  const providerTopology: ProviderTopologyObservation = {
    view: observationCurrent ? topologyView : null, busy: observationCurrent ? topologyBusy : source !== null,
    error: observationCurrent ? topologyError : null, stale: observationCurrent && topologyStale,
    observedAt: observationCurrent ? observedAt : null, refresh: refreshTopology,
  };
  return { refreshChatModels, chatModelsBusy: busy, chatModelsError: error, chatModelsRevision: revision, providerTopology };
}

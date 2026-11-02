import { useEffect, useState } from 'react';
import type { DiscoveredCredentialSource } from '../bridge/credentialDiscoveryWire';
import type { RouteScreen } from '../onboarding/providerRouteScreen';
import type { ProviderRouteId } from '../providers/providerRoutes';
import { stateFor } from '../state-vocab';

const LOOPBACK = new Set(['localhost', '127.0.0.1', '[::1]']);

/**
 * The cause an Ollama (local) endpoint cannot be enrolled, else null. This is the
 * host's own rule (providerhost enrollment_validation.go: http, loopback host, a
 * valid port, no path), checked here so the operator sees it before sending.
 * A second installation is another loopback port; an address on another machine
 * is refused by the host because this route is the local-data route.
 */
export function ollamaEndpointProblem(raw: string): string | null {
  let url: URL;
  try { url = new URL(raw.trim()); } catch { return 'The endpoint must be a URL like http://127.0.0.1:11435.'; }
  if (url.protocol !== 'http:') return 'The local Ollama endpoint must start with http://.';
  if (!LOOPBACK.has(url.hostname)) return 'The local Ollama route only reaches this computer (localhost, 127.0.0.1 or [::1]); another machine is not allowed on this route.';
  if (url.username || url.password || url.search || url.hash || (url.pathname !== '/' && url.pathname !== '')) return 'The endpoint must be just a host and port, with no path, query or credentials.';
  return null;
}

const origin = (raw: string): string => new URL(raw.trim()).origin;

/** Typed endpoint for the Ollama (local) route; empty keeps the discovered one. */
export function useOllamaEndpoint(routeId: ProviderRouteId, active: boolean, screen: RouteScreen) {
  const [text, setText] = useState('');
  useEffect(() => { setText(''); }, [routeId, active]);
  const custom = routeId === 'ollama-local' && text.trim() !== '';
  const problem = custom ? ollamaEndpointProblem(text) : null;
  if (!custom) return { text, setText, offered: routeId === 'ollama-local', labelSuffix: '', screen };
  if (problem) return { text, setText, offered: true, labelSuffix: '', screen: { ...screen, state: stateFor('unavailable'), line: problem, cause: undefined, controls: [], source: undefined } };
  const endpoint = origin(text);
  const source: DiscoveredCredentialSource = { source_id: `ollama-local:${endpoint}`, provider: 'ollama', kind: 'ollama-local', label: 'Ollama local server', state: 'found', endpoint };
  return { text, setText, offered: true, labelSuffix: new URL(endpoint).host, screen: { ...screen, state: stateFor('healthy'), line: `Using ${endpoint}`, cause: undefined, controls: [], source } };
}

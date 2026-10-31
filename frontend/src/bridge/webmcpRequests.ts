import { WEBMCP, type WebMCPClient, type WebMCPConsentAnswer, type WebMCPConsentReply, type WebMCPGrantForget, type WebMCPGrantForgetReply, type WebMCPInteractionAnswer, type WebMCPState } from './webmcpWire';

type Request = (kind: string, schema: string, payload: Record<string, unknown>, replies: readonly string[], deadlineMs?: number) => Promise<unknown>;
type Obj = Record<string, unknown>;
const object = (value: unknown): Obj | null => value && typeof value === 'object' && !Array.isArray(value) ? value as Obj : null;
const str = (value: unknown): boolean => typeof value === 'string';
const bad = (what: string): never => { throw new Error(`The host returned a malformed ${what}.`); };

function annotations(value: unknown): boolean {
  const a = object(value);
  return a !== null && ['read_only', 'untrusted_content', 'consequential', 'debugging'].every((key) => typeof a[key] === 'boolean');
}
function consent(value: unknown): void {
  const c = object(value); const tool = object(c?.tool);
  if (!c || !tool || !['consent_id', 'operation_id', 'conversation_id', 'tab_id', 'origin', 'url', 'page_title', 'input_preview', 'created_at', 'expires_at'].every((key) => str(c[key]))
    || !c.consent_id || !Array.isArray(c.changed_fields) || typeof c.always_offered !== 'boolean' || typeof c.input_bytes !== 'number'
    || typeof c.input_preview_clipped !== 'boolean' || !str(tool.name) || !str(tool.description) || !annotations(tool.annotations)
    || (tool.kind !== 'imperative' && tool.kind !== 'declarative')) bad('site tool consent');
}
function interaction(value: unknown): void {
  const i = object(value);
  if (!i || !['interaction_id', 'operation_id', 'tab_id', 'origin', 'tool', 'opened_at', 'expires_at'].every((key) => str(i[key])) || !i.interaction_id) bad('site tool interaction');
}
function active(value: unknown): void {
  if (value === null) return;
  const a = object(value);
  if (!a || !str(a.tab_id) || !str(a.url) || !['none', 'insecure', 'ready', 'degraded'].includes(String(a.registry_state)) || !Array.isArray(a.tools)
    || !Array.isArray(a.grants) || typeof a.grants_overridden_by_gormlin_json !== 'boolean'
    || a.tools.some((t) => { const tool = object(t); return !tool || !str(tool.name) || !str(tool.digest) || !annotations(tool.annotations) || !['ask', 'allow', 'allow_stale', 'deny'].includes(String(tool.grant)); })
    || a.grants.some((g) => { const grant = object(g); return !grant || !str(grant.tool) || !['allow', 'deny'].includes(String(grant.decision)); })) bad('site tools view');
}
function state(value: unknown): WebMCPState {
  const s = object(value);
  if (!s || !Array.isArray(s.consents) || !Array.isArray(s.interactions) || !str(s.observed_at)) return bad('site tools state');
  s.consents.forEach(consent); s.interactions.forEach(interaction); active(s.active ?? null);
  return { ...s, active: s.active ?? null } as unknown as WebMCPState;
}
// A reply must echo the ids it answers; a mismatch is a wrong-target answer, not a success.
function echoes(value: unknown, sent: object, keys: readonly string[], what: string): Obj {
  const r = object(value); const s = sent as Obj;
  if (!r || keys.some((key) => r[key] !== s[key])) return bad(`${what} (it did not match this request)`);
  return r;
}

export function webmcpRequests(request: Request): WebMCPClient {
  return {
    webmcpState: () => request('query', WEBMCP.state, {}, [WEBMCP.state]).then(state),
    answerWebMCPConsent: (answer: WebMCPConsentAnswer) => request('command', WEBMCP.consentAnswer, { ...answer }, [WEBMCP.consentAnswer])
      .then((value) => echoes(value, answer, ['consent_id', 'command_id', 'decision'], 'consent answer') as unknown as WebMCPConsentReply),
    answerWebMCPInteraction: (answer: WebMCPInteractionAnswer) => request('command', WEBMCP.interactionAnswer, { ...answer }, [WEBMCP.interactionAnswer])
      .then((value) => echoes(value, answer, ['interaction_id', 'command_id', 'decision'], 'interaction answer') as unknown as WebMCPInteractionAnswer),
    forgetWebMCPGrant: (forget: WebMCPGrantForget) => request('command', WEBMCP.grantForget, { ...forget }, [WEBMCP.grantForget]).then((value) => {
      const reply = echoes(value, forget, ['origin', 'tool', 'command_id'], 'grant forget');
      if (reply.outcome !== 'removed' && reply.outcome !== 'overridden_by_gormlin_json') bad('grant forget outcome');
      return reply as unknown as WebMCPGrantForgetReply;
    }),
  };
}

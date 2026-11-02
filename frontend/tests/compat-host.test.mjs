import assert from 'node:assert/strict';
import { test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { build } from 'vite';

const built = await build({ configFile: false, logLevel: 'silent', build: { write: false, minify: false,
  lib: { entry: fileURLToPath(new URL('./fixtures/compatHostExports.ts', import.meta.url)), formats: ['es'], fileName: 'compat-host' } } });
const chunk = (Array.isArray(built) ? built : [built]).flatMap((o) => o.output).find((i) => i.type === 'chunk' && i.isEntry);
const { onboardingAPIKeyRequests, validOnboardingAPIKeyRequest, parseOnboardingAPIKeyReply, compatProblem, compatBaseURLAcceptable, parseCompatProbe, parseCompatRouteView } =
  await import('data:text/javascript;base64,' + Buffer.from(chunk.code).toString('base64'));

const KEY = 'sk-test-SECRET-do-not-leak';
const compat = (over = {}) => ({ base_url: 'https://openrouter.ai/api/v1', host_kind: 'openrouter', display_name: 'OpenRouter', price_source: 'listing', ...over });
const request = (over = {}) => ({ action: 'connect', command_id: 'c', provider: 'openai-compat', account_id: 'a', account_label: 'A', account_purpose: 'p',
  billing_lane_id: 'b', billing_lane_label: 'B', route_instance_id: 'r', route_label: 'R', credential_source_id: 's', credential_reference_id: 'k', secret: KEY,
  compat: compat(), ...over });

test('compat block is required exactly for openai-compat and refused elsewhere', () => {
  assert.equal(validOnboardingAPIKeyRequest(request()), true);
  assert.equal(validOnboardingAPIKeyRequest(request({ compat: undefined })), false);
  assert.equal(validOnboardingAPIKeyRequest(request({ provider: 'openai' })), false);
  assert.equal(validOnboardingAPIKeyRequest(request({ provider: 'openai', compat: undefined })), true);
});

test('operator prices are required exactly for the operator price source', () => {
  assert.equal(compatProblem(compat({ price_source: 'operator' })) !== undefined, true);
  assert.equal(compatProblem(compat({ price_source: 'operator', operator_input_per_million: '0.25', operator_output_per_million: 'abc' })) !== undefined, true);
  assert.equal(compatProblem(compat({ price_source: 'operator', operator_input_per_million: '0.25', operator_output_per_million: '1.5' })), undefined);
  assert.equal(compatProblem(compat({ operator_input_per_million: '0.25' })) !== undefined, true);
});

test('plain http is refused off loopback; unknown fields are refused', () => {
  assert.equal(compatBaseURLAcceptable('http://example.com/v1'), false);
  assert.equal(compatBaseURLAcceptable('http://localhost:11434/v1'), true);
  assert.equal(compatBaseURLAcceptable('http://127.0.0.1:8080/v1'), true);
  assert.equal(compatBaseURLAcceptable('https://user:pw@example.com/v1'), false);
  assert.equal(compatProblem({ ...compat(), extra: 1 }) !== undefined, true);
});

test('an invalid request throws without the key in the error text', async () => {
  const api = onboardingAPIKeyRequests(async () => { throw new Error('must not be sent'); });
  await assert.rejects(api.connectOnboardingAPIKey(request({ compat: compat({ base_url: 'http://example.com/v1' }) })), (e) => {
    assert.equal(String(e.message).includes(KEY), false);
    assert.equal(JSON.stringify(e).includes(KEY), false);
    return true;
  });
});

test('add-account reply keeps model price and capability facts', () => {
  const reply = parseOnboardingAPIKeyReply({ schema_version: 'gormlin.onboarding.api-key.v1', command_id: 'c', account_id: 'a', billing_lane_id: 'b', route_instance_id: 'r',
    credential_reference_id: 'k', credential_source_id: 's', provider: 'openai-compat', route_type_id: 'RT-OPENAI-COMPAT-HTTP', inventory_observed: true, status: 'connected',
    models: [{ id: 'm', input_token_limit: 1000, capabilities: { tool_calling: true }, listed_price: { input_per_million: '0.1', output_per_million: '0.2' } }] });
  assert.equal(reply.route_type_id, 'RT-OPENAI-COMPAT-HTTP');
  assert.equal(reply.models[0].capabilities.tool_calling, true);
  assert.equal(reply.models[0].listed_price.output_per_million, '0.2');
  assert.equal(reply.models[0].input_token_limit, 1000);
});

test('probe reply parses steps, dialect with previous values, and account state', () => {
  const probe = parseCompatProbe({ host: 'openrouter.ai', model: 'm', model_count: 3,
    steps: [{ name: 'list', ok: true, duration_ms: 12 }, { name: 'chat', ok: false, cause: 'rate_limited', duration_ms: 40 }],
    dialect: [{ name: 'tool_calling', state: 'observed', value: 'supported', previous: 'declared:unsupported' }, { name: 'stream_usage', state: 'unknown' }],
    account: { limit_remaining: 4.5, is_free_tier: false, observed_at: '2026-11-02T10:00:00Z' } });
  assert.equal(probe.steps[1].cause, 'rate_limited');
  assert.equal(probe.dialect[0].previous, 'declared:unsupported');
  assert.equal(probe.account.limit_remaining, 4.5);
  assert.throws(() => parseCompatProbe({ host: 'h', model: 'm', model_count: 0, steps: [], dialect: [{ name: 'bogus', state: 'observed' }] }));
  assert.equal(parseCompatRouteView(undefined), undefined);
  assert.equal(parseCompatRouteView({ display_name: 'D', host_kind: 'custom', base_url: 'https://h/v1', price_source: 'unpriced', dialect: [] }).host_kind, 'custom');
});

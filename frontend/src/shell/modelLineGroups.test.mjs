import assert from 'node:assert/strict';
import test from 'node:test';
import { currentModelLineKeys, orderModelLines, releaseDateOf, splitModelChoices } from './modelLineGroups.ts';

const option = (modelId, { routeId = 'openai', releasedAt, createdAt, line, label = modelId } = {}) => ({
  key: `${routeId}:${modelId}`, accountId: 'account', routeId, modelId, label, line, releasedAt, createdAt,
});

test('OpenAI created_at chronology sorts an unsorted 70-model inventory and feeds the newest shortlist', () => {
  const rows = Array.from({ length: 70 }, (_, index) => option(`model-${index}`, {
    createdAt: new Date(Date.UTC(2025, 0, index + 1)).toISOString(),
  })).reverse();
  const originalFirst = rows[0].modelId;
  const ordered = orderModelLines(rows);
  assert.equal(ordered.length, 70);
  assert.deepEqual(ordered.map((row) => row.modelId), Array.from({ length: 70 }, (_, index) => `model-${69 - index}`));
  assert.equal(ordered[0].modelId, 'model-69');
  assert.equal(ordered.at(-1).modelId, 'model-0');
  assert.equal(rows[0].modelId, originalFirst, 'sorting does not mutate the provider response');
  const shortlist = currentModelLineKeys(ordered);
  assert.equal(shortlist.size, 10);
  assert.deepEqual(ordered.filter((row) => shortlist.has(row.key)).map((row) => row.modelId),
    Array.from({ length: 10 }, (_, index) => `model-${69 - index}`));
  assert.equal(ordered.filter((row) => !shortlist.has(row.key)).length, 60, 'all older models remain reachable in More');
});

test('catalog creation date is the release date and sorts together with explicit release dates', () => {
  const rows = [
    option('release-middle', { releasedAt: '2026-03-01T00:00:00Z' }),
    option('release-newest', { releasedAt: '2026-10-01T00:00:00Z' }),
    option('mutable-alias', { createdAt: '2026-11-01T00:00:00Z' }),
    option('release-oldest', { releasedAt: '2025-01-01T00:00:00Z' }),
  ];
  const ordered = orderModelLines(rows);
  assert.deepEqual(ordered.map((row) => row.modelId), ['mutable-alias', 'release-newest', 'release-middle', 'release-oldest']);
  assert.equal(releaseDateOf(ordered[0]), '2026-11-01T00:00:00Z', 'createdAt is the release date when releasedAt is absent');
});

test('Anthropic created_at age is sorted newest first within its provider inventory', () => {
  const rows = [option('claude-old', { routeId: 'anthropic', createdAt: '2025-01-01T00:00:00Z' }),
    option('claude-new', { routeId: 'anthropic', createdAt: '2026-10-01T00:00:00Z' }),
    option('claude-middle', { routeId: 'anthropic', createdAt: '2026-03-01T00:00:00Z' })];
  assert.deepEqual(orderModelLines(rows).map((row) => row.modelId), ['claude-new', 'claude-middle', 'claude-old']);
});

test('missing, invalid, and tied dates use a deterministic fallback independent of response order', () => {
  const rows = [option('z', { createdAt: 'invalid', label: 'Zulu' }),
    option('dated-old', { releasedAt: '2024-01-01T00:00:00Z' }), option('a', { label: 'Alpha' }),
    option('dated-new', { releasedAt: '2025-01-01T00:00:00Z' }),
    option('same-date-b', { createdAt: '2025-02-01T00:00:00Z', label: 'Beta' }),
    option('same-date-a', { createdAt: '2025-02-01T00:00:00Z', label: 'Alpha' })];
  const expected = ['same-date-a', 'same-date-b', 'dated-new', 'dated-old', 'a', 'z'];
  assert.deepEqual(orderModelLines(rows).map((row) => row.modelId), expected);
  assert.deepEqual(orderModelLines([...rows].reverse()).map((row) => row.modelId), expected);
});

test('routes remain grouped while models within each route are sorted newest first', () => {
  const rows = [option('b-new', { routeId: 'route-b', releasedAt: '2026-02-01T00:00:00Z' }),
    option('a-old', { routeId: 'route-a', releasedAt: '2025-01-01T00:00:00Z' }),
    option('b-old', { routeId: 'route-b', releasedAt: '2025-01-01T00:00:00Z' }),
    option('a-new', { routeId: 'route-a', releasedAt: '2026-02-01T00:00:00Z' })];
  assert.deepEqual(orderModelLines(rows).map((row) => row.modelId), ['b-new', 'b-old', 'a-new', 'a-old']);
});

test('each route shortlist is its ten newest choices and every full-inventory row remains available', () => {
  const rows = [option('embed-new', { line: 'embedding', releasedAt: '2026-03-01T00:00:00Z' }),
    option('main-old', { line: 'main', releasedAt: '2025-01-01T00:00:00Z' }),
    option('speech', { line: 'speech', releasedAt: '2026-01-01T00:00:00Z' }),
    option('main-new', { line: 'main', releasedAt: '2026-06-01T00:00:00Z' }),
    ...Array.from({ length: 9 }, (_, index) => option(`neutral-${index}`, { releasedAt: `2025-${String(index + 1).padStart(2, '0')}-01T00:00:00Z` }))];
  const ordered = orderModelLines(rows), shortlist = currentModelLineKeys(ordered);
  assert.equal(shortlist.size, 10);
  assert.deepEqual(ordered.filter((row) => shortlist.has(row.key)).map((row) => row.modelId),
    ['main-new', 'embed-new', 'speech', 'neutral-8', 'neutral-7', 'neutral-6', 'neutral-5', 'neutral-4', 'neutral-3', 'neutral-2']);
  assert.equal(shortlist.size + ordered.filter((row) => !shortlist.has(row.key)).length, rows.length);
});

test('a valid selected older model stays visible when refresh adds newer models', () => {
  const rows = [option('old-selected', { releasedAt: '2024-01-01T00:00:00Z' }),
    ...Array.from({ length: 12 }, (_, index) => option(`new-${index}`, {
      releasedAt: new Date(Date.UTC(2026, 0, index + 1)).toISOString(),
    }))];
  const ordered = orderModelLines(rows), current = currentModelLineKeys(ordered);
  const { primary, older } = splitModelChoices(ordered, current, 'openai:old-selected');
  assert(primary.some((row) => row.key === 'openai:old-selected'));
  assert(!older.some((row) => row.key === 'openai:old-selected'));
  assert.equal(ordered.length, primary.length + older.length);
  assert(older.some((row) => row.modelId === 'new-0'));
});

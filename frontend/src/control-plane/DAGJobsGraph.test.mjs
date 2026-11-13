import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { fileURLToPath } from 'node:url';
import test from 'node:test';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { buildSync } from 'esbuild';
import postcss from 'postcss';

const require = createRequire(import.meta.url);
const bundle = buildSync({ entryPoints: [fileURLToPath(new URL('./DAGJobsGraph.tsx', import.meta.url))], bundle: true,
  platform: 'node', format: 'cjs', jsx: 'automatic', write: false, external: ['react', 'react/jsx-runtime'], loader: { '.css': 'empty' } });
const compiled = { exports: {} };
new Function('require', 'module', 'exports', bundle.outputFiles[0].text)(require, compiled, compiled.exports);
const { DAGJobsGraph } = compiled.exports;
const css = postcss.parse(readFileSync(new URL('./DAGJobs.css', import.meta.url), 'utf8'));
const tokens = new Map();
postcss.parse(readFileSync(new URL('../tokens/colors.css', import.meta.url), 'utf8')).walkDecls(/^--/, (d) => tokens.set(d.prop, d.value));
const resolve = (value) => value.replace(/var\((--[\w-]+)\)/g, (_, token) => {
  assert.ok(tokens.has(token), `Unresolved graph paint token ${token}`);
  return resolve(tokens.get(token));
});
const task = (key, state, dependencies = []) => ({ task_id: key, state,
  spec: { key, title: key === 'join' ? 'Join times' : `Clock ${key}`, standing_agent_id: 'operator77-worker', depends_on: dependencies } });
function graph(left = 'completed', right = 'completed') {
  return renderToStaticMarkup(React.createElement(DAGJobsGraph, {
    run: { tasks: [task('left', left), task('right', right), task('join', 'completed', ['left', 'right'])] },
    agents: [], selectedTaskId: 'join', onSelectTask: () => {},
  }));
}
const edgeMarkup = (html) => html.match(/<g[^>]*class="dagJobs__edges"[^>]*>([\s\S]*?)<\/g>/)?.[1] ?? '';
function paintFor(selector, property) {
  let paint;
  css.walkRules((rule) => {
    if (rule.parent.type === 'atrule') return;
    if (rule.selectors.includes(selector)) rule.walkDecls(property, (d) => { paint = resolve(d.value); });
  });
  return paint;
}
const strokeFor = (state) => paintFor(`.dagJobs__edge--${state}`, 'stroke');

test('the witnessed two-root join renders both supplied orthogonal connectors', () => {
  const html = graph();
  const edges = edgeMarkup(html);
  assert.equal((edges.match(/<path /g) ?? []).length, 2);
  assert.match(edges, /d="M228 50 H286"/);
  assert.match(edges, /d="M228 122 H257 V50 H286"/);
  assert.equal((html.match(/<foreignObject /g) ?? []).length, 3);
  assert.equal((html.match(/aria-pressed="true"/g) ?? []).length, 1);
  assert.ok(!html.includes('<marker'), 'The supplied graph uses plain connectors without arrowheads');
  assert.match(html, /class="dagJobs__zoomCapsule"><button[^>]*aria-label="Zoom out"[^>]*>−<\/button><span aria-live="polite">100%<\/span><button[^>]*aria-label="Zoom in"[^>]*>\+<\/button><i aria-hidden="true"><\/i><button[^>]*>Fit<\/button><\/div>/);
  assert.doesNotMatch(html, />Zoom (?:in|out|100%)/);
});

test('upstream connectors retain the supplied Mission Control SVG literal colours', () => {
  // Redesign-C2-MissionControl.dc.html:820-827. These are not the node palette.
  for (const [state, colour] of Object.entries({ completed: 'oklch(0.55 0.14 155)', running: 'oklch(0.52 0.11 195)',
    holding: 'oklch(0.58 0.13 80)', pending: 'oklch(0.38 0.01 260)', ready: 'oklch(0.38 0.01 260)', uncertain: 'oklch(0.38 0.01 260)' })) assert.equal(strokeFor(state), colour, state);
  // Undrawn branches use the packet's explicit state palette (DOT/TASK_VISUAL).
  assert.equal(strokeFor('failed'), 'oklch(0.62 0.22 25)');
  assert.equal(strokeFor('cancelled'), 'oklch(0.78 0.01 260)');
  assert.equal(strokeFor('gated'), 'oklch(0.75 0.15 80)');
  const edges = edgeMarkup(graph('failed', 'held'));
  assert.match(edges, /class="dagJobs__edge--failed"/);
  assert.match(edges, /class="dagJobs__edge--holding"/);
});

test('the repaired node borders retain the supplied TASK_VISUAL literal colours', () => {
  for (const [state, colour] of Object.entries({ completed: 'oklch(0.65 0.18 155)', holding: 'oklch(0.75 0.15 80)', failed: 'oklch(0.62 0.22 25)' }))
    assert.equal(paintFor(`.dagJobs__node--${state}`, 'border-color'), colour, state);
});

test('unsatisfied and forced-colour paths preserve the designed graph treatment', () => {
  const edges = edgeMarkup(graph('pending', 'ready'));
  assert.equal((edges.match(/stroke-dasharray="4 4"/g) ?? []).length, 2);
  const path = css.nodes.find((node) => node.type === 'rule' && node.selector === '.dagJobs__edges path');
  assert.ok(path.nodes.some((node) => node.prop === 'fill' && node.value === 'none'));
  assert.ok(path.nodes.some((node) => node.prop === 'stroke-width' && node.value === '1.6'));
  const forced = css.nodes.find((node) => node.type === 'atrule' && node.params === '(forced-colors: active)');
  assert.ok(forced.nodes.some((rule) => rule.selector === '.dagJobs__edges path' && rule.nodes.some((d) => d.prop === 'stroke' && d.value === 'CanvasText')));
});

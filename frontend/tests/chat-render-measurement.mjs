// Synthetic React render-path measurement for the current ChatSurface shape.
// Run from frontend/: node tests/chat-render-measurement.mjs
// The component tree mirrors LayoutContent -> ChatSurface -> memoized Transcript + local Composer:
// draft edits rerender the editor only; state replies rerender the shell without rebuilding rows.
import { JSDOM } from 'jsdom';
import React from 'react';
import { performance } from 'node:perf_hooks';

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', { pretendToBeVisual: true });
for (const key of ['window', 'document', 'Node', 'HTMLElement', 'Event', 'navigator', 'MutationObserver']) {
  Object.defineProperty(globalThis, key, { configurable: true, value: key === 'window' ? dom.window : key === 'document' ? dom.window.document : dom.window[key] });
}
const { createRoot } = await import('react-dom/client');
const { flushSync } = await import('react-dom');
const h = React.createElement;
const counts = { layout: 0, chat: 0, transcript: 0, message: 0, segment: 0, toolResult: 0, composer: 0 };
let currentCommitRenders = 0;
let commitMeasurements = [];
const composerRef = React.createRef();
const revisions = new WeakMap();
let nextRevision = 0;
function transcriptRevision(messages) {
  let revision = revisions.get(messages);
  if (revision === undefined) { revision = ++nextRevision; revisions.set(messages, revision); }
  return revision;
}

function counted(name) { counts[name] += 1; currentCommitRenders += 1; }
function ToolResult({ text }) { counted('toolResult'); return h('pre', null, text); }
function Segment({ segment }) {
  counted('segment');
  return segment.tool ? h(ToolResult, { text: segment.text }) : h('p', null, segment.text);
}
function Message({ message }) {
  counted('message');
  return h('article', { 'data-message': message.id }, message.segments.map((segment, i) => h(Segment, { key: i, segment })));
}
function TranscriptView({ messages, windowed }) {
  counted('transcript');
  const mounted = windowed ? messages.slice(-16) : messages;
  return h('section', { 'aria-label': 'Conversation transcript' }, mounted.map((message) => h(Message, { key: message.id, message })));
}
const Transcript = React.memo(TranscriptView);
function Composer(_props, ref) {
  counted('composer');
  const [value, setValue] = React.useState('');
  React.useImperativeHandle(ref, () => ({ key(next) { setValue(next); } }), []);
  return h('div', null, h('input', { 'aria-label': 'Message', value, onChange: (event) => setValue(event.target.value) }));
}
const LocalComposer = React.forwardRef(Composer);
const largeResult = 'tool result frame: ' + 'x'.repeat(16 * 1024);
function conversation(turns) {
  const messages = [];
  for (let i = 0; i < turns; i += 1) {
    messages.push({ id: `u${i}`, segments: [{ text: `Question ${i}` }] });
    messages.push({ id: `a${i}`, segments: [{ text: `Answer ${i}` }, ...(i % 10 === 0 ? [{ tool: true, text: largeResult }] : [])] });
  }
  return messages;
}

const root = createRoot(document.getElementById('root'));
let controls;
let currentWindowed = false;
function LayoutOwner() {
  counted('layout');
  const [messages, setMessages] = React.useState([]);
  const [usage, setUsage] = React.useState(0);
  const [usagePush, setUsagePush] = React.useState(0);
  const [goal, setGoal] = React.useState(0);
  const revision = transcriptRevision(messages);
  React.useImperativeHandle(controls, () => ({
    key(value) { composerRef.current.key(value); },
    delta(index) { setMessages((items) => items.map((item, i) => i === items.length - 1
      ? { ...item, segments: [{ text: `stream ${index} ${'d'.repeat(index * 8)}` }] } : item)); },
    usagePush(value) { setUsagePush(value); },
    usageReply(value) { setUsage(value); },
    goalPush(value) { setGoal(value); },
    reset(messagesValue) { setMessages(messagesValue); setUsage(0); setUsagePush(0); setGoal(0); },
  }), []);
  return h(ChatSurface, { messages, usage, usagePush, goal, revision, windowed: currentWindowed });
}
function ChatSurface({ messages, usage, usagePush, goal, revision, windowed }) {
  counted('chat');
  return h(React.Fragment, null,
    h('output', { hidden: true }, `${usage}:${usagePush}:${goal}:${revision}`),
    h(Transcript, { messages, windowed }),
    h(LocalComposer, { ref: composerRef }));
}
function onRender(_id, _phase, actualDuration) {
  commitMeasurements.push({ renders: currentCommitRenders, reactMs: actualDuration });
  currentCommitRenders = 0;
}
controls = React.createRef();
flushSync(() => root.render(h(React.Profiler, { id: 'chat', onRender }, h(LayoutOwner))));

function measure(turns, messages, windowed) {
  const reset = () => { commitMeasurements = []; currentCommitRenders = 0; };
  const action = (fn) => {
    reset(); const start = performance.now(); flushSync(fn);
    const elapsed = performance.now() - start;
    if (commitMeasurements.length !== 1) throw new Error(`expected one React commit, got ${commitMeasurements.length}`);
    return { commits: commitMeasurements.length, ms: elapsed, renders: commitMeasurements[0].renders, reactMs: commitMeasurements[0].reactMs };
  };
  currentWindowed = windowed;
  flushSync(() => controls.current.reset(messages));
  let draft = '';
  const keyTimes = Array.from({ length: 20 }, (_, i) => {
    draft += String.fromCharCode(97 + i % 26);
    return action(() => controls.current.key(draft));
  });
  const deltaTimes = Array.from({ length: 20 }, (_, i) => action(() => controls.current.delta(i + 1)));
  // Ten seconds of the measured live-turn cadence, delivered synchronously to avoid sleeps:
  // one goal read reply/s plus one usage summary reply/s.
  const goalReplyTimes = [];
  const usagePushTimes = [];
  const usageReplyTimes = [];
  for (let i = 1; i <= 10; i += 1) {
    goalReplyTimes.push(action(() => controls.current.goalPush(i)));
    usagePushTimes.push(action(() => controls.current.usagePush(i)));
    usageReplyTimes.push(action(() => controls.current.usageReply(i)));
  }
  const avg = (items, key) => items.reduce((sum, item) => sum + item[key], 0) / items.length;
  return {
    turns,
    mountedMessages: document.querySelectorAll('[data-message]').length,
    mountedToolResults: document.querySelectorAll('pre').length,
    commitsPerKeystroke: keyTimes[0].commits,
    componentsPerCommit: keyTimes[0].renders,
    keystrokeMs: avg(keyTimes, 'ms'),
    reactMsPerKeystroke: avg(keyTimes, 'reactMs'),
    deltaMs: avg(deltaTimes, 'ms'),
    deltaComponentsPerCommit: deltaTimes[0].renders,
    goalReplyMs: avg(goalReplyTimes, 'ms'),
    goalReplyComponentsPerCommit: goalReplyTimes[0].renders,
    usagePushMs: avg(usagePushTimes, 'ms'),
    usagePushComponentsPerCommit: usagePushTimes[0].renders,
    usageReplyMs: avg(usageReplyTimes, 'ms'),
    usageReplyComponentsPerCommit: usageReplyTimes[0].renders,
  };
}

const median = (values) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];
const rows = [];
for (const windowed of [false, true]) for (const turns of [50, 500, 2000]) {
  const runs = Array.from({ length: 5 }, () => measure(turns, conversation(turns), windowed));
  const first = runs[0];
  rows.push({ ...first, windowed: windowed ? 'windowed model' : 'full-tree baseline', runs: runs.length,
    keystrokeMs: median(runs.map((run) => run.keystrokeMs)), reactMsPerKeystroke: median(runs.map((run) => run.reactMsPerKeystroke)),
    deltaMs: median(runs.map((run) => run.deltaMs)), deltaComponentsPerCommit: median(runs.map((run) => run.deltaComponentsPerCommit)) });
}
console.log('Synthetic model comparison (not a production-component measurement); each cell is the median of five runs. Each run drives 20 keystrokes, 20 streamed deltas, and 10 s x (1 goal + 1 usage push/reply per second), no sleeps. Large tool-result text: 16 KiB every 10th assistant message.');
console.table(rows.map(({ windowed, turns, runs, mountedMessages, mountedToolResults, commitsPerKeystroke, componentsPerCommit, keystrokeMs, reactMsPerKeystroke, deltaMs, deltaComponentsPerCommit, goalReplyMs, goalReplyComponentsPerCommit, usagePushMs, usagePushComponentsPerCommit, usageReplyMs, usageReplyComponentsPerCommit }) => ({
  mode: windowed, turns, runs, mountedMessages, mountedToolResults, commitsPerKeystroke, componentsPerCommit,
  msPerKeystroke: keystrokeMs.toFixed(3), reactMsPerKeystroke: reactMsPerKeystroke.toFixed(3),
  componentsPerDelta: deltaComponentsPerCommit, msPerDelta: deltaMs.toFixed(3),
  componentsPerGoalReply: goalReplyComponentsPerCommit, msPerGoalReply: goalReplyMs.toFixed(3),
  componentsPerUsagePush: usagePushComponentsPerCommit, msPerUsagePush: usagePushMs.toFixed(3),
  componentsPerUsageReply: usageReplyComponentsPerCommit, msPerUsageReply: usageReplyMs.toFixed(3),
})));
root.unmount();
dom.window.close();

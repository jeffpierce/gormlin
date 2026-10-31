// core.js: part 1 of the WebMCP polyfill. The parts (core, register, forms,
// formfields, exec, install) are concatenated by embed.go into one function
// body and share its scope; the last statement of install.js returns deliver.
// Wire: bodies are the JSON of internal/seam/webmcp_page*.go. Lengths are
// UTF-16 units (JS .length). Nothing here ever logs; the host does.
const jsonStringify = JSON.stringify.bind(JSON);
const jsonParse = JSON.parse.bind(JSON);
const NativePromise = Promise;
const NativeAbortController = AbortController;
const NativeDOMException = DOMException;
const NativeMap = Map;
const NativeSet = Set;
const nativeFreeze = Object.freeze;
const nativeDefine = Object.defineProperty;
const nativeSetTimeout = setTimeout.bind(globalThis);
const nativeNow = () => Date.now();
const doc = document;

const MAX_TOOLS = 64, MAX_NAME = 128, MAX_TITLE = 256, MAX_DESCRIPTION = 4096;
const MAX_SCHEMA = 32 << 10, MAX_EXPOSED = 16, MAX_EXPOSED_UNITS = 256;
const MAX_TOOLS_BODY = 512 << 10, MAX_RESULT_VALUE = 128 << 10;
const MAX_ERROR_NAME = 64, MAX_ERROR_MESSAGE = 1024, MAX_CALLS = 32;
const SNAPSHOT_MIN_GAP_MS = 100;

const registry = new NativeMap(); // tool name -> record, insertion ordered
const modelContext = new (class ModelContext extends EventTarget {})();
const CONTROL_CHARS = /[\u0000-\u001f\u007f-\u009f]/;

function clip(value, limit) {
  const text = typeof value === 'string' ? value : String(value);
  return text.length > limit ? text.slice(0, limit) : text;
}

function domError(name, message) {
  return new NativeDOMException(clip(message, MAX_ERROR_MESSAGE), name);
}

// postText sends one already-serialized body. It returns false when the
// native channel refuses (a cap, or a frame that is going away); every caller
// that can recover checks the size before it commits, so a refusal here is a
// host-visible native.refused line, not something to retry.
function postText(type, text) {
  try {
    nativePost(type, text);
    return true;
  } catch (e) {
    return false;
  }
}

function post(type, body) {
  let text;
  try {
    text = jsonStringify(body);
  } catch (e) {
    return false;
  }
  return postText(type, text);
}

function postRejected(kind, name, cause) {
  let shown = '';
  try {
    shown = clip(name === undefined || name === null ? '' : name, MAX_NAME);
  } catch (e) {
    shown = '';
  }
  post('rejected', { kind, name: shown, cause });
}

function fireEvent(type, toolName) {
  const event = new Event(type);
  if (toolName !== undefined) {
    nativeDefine(event, 'toolName', { value: String(toolName), enumerable: true });
  }
  try {
    modelContext.dispatchEvent(event);
  } catch (e) {
    // dispatchEvent reports a throwing page listener itself.
  }
}

function wireTool(rec) {
  const wire = {
    name: rec.name,
    description: rec.description,
    input_schema: rec.schema,
    annotations: rec.annotations,
    kind: rec.kind,
  };
  if (rec.title) wire.title = rec.title;
  if (rec.kind === 'declarative') wire.autosubmit = rec.autosubmit;
  if (rec.exposedTo && rec.exposedTo.length) wire.exposed_to = rec.exposedTo;
  return wire;
}

function sortedRecords() {
  return Array.from(registry.values()).sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
}

function snapshotText(seq) {
  return jsonStringify({ seq, tools: sortedRecords().map(wireTool) });
}

// fits reports whether the snapshot would stay under the C cap with rec added
// (or replacing the record of the same name).
function fits(rec) {
  const previous = registry.get(rec.name);
  registry.set(rec.name, rec);
  let ok;
  try {
    ok = snapshotText(snapshotSeq + 1).length <= MAX_TOOLS_BODY;
  } finally {
    if (previous) registry.set(rec.name, previous);
    else registry.delete(rec.name);
  }
  return ok;
}

let snapshotSeq = 0;
let lastSnapshotAt = 0;
let snapshotTimer = false;

// markDirty schedules one full snapshot, at most one per SNAPSHOT_MIN_GAP_MS;
// changes inside the gap coalesce into it. Snapshots, not deltas, so a dropped
// one loses nothing.
function markDirty() {
  if (snapshotTimer) return;
  snapshotTimer = true;
  const wait = Math.max(0, SNAPSHOT_MIN_GAP_MS - (nativeNow() - lastSnapshotAt));
  nativeSetTimeout(() => {
    snapshotTimer = false;
    lastSnapshotAt = nativeNow();
    snapshotSeq += 1;
    postText('tools', snapshotText(snapshotSeq));
    fireEvent('toolchange');
  }, wait);
}

function removeRecord(rec) {
  if (registry.get(rec.name) !== rec) return;
  registry.delete(rec.name);
  markDirty();
}

function validName(name) {
  return typeof name === 'string' && name.length >= 1 && name.length <= MAX_NAME && !CONTROL_CHARS.test(name);
}

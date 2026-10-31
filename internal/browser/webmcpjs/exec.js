// exec.js: part 5. Host-to-page delivery and imperative execution. deliver()
// is what C calls with each host body; it never throws into C.

const calls = new NativeMap(); // call_id -> call, executing calls only
const pendingDocuments = new NativeSet();
const MAX_PENDING_DOCUMENTS = 4, MAX_LD_JSON = 32 << 10, MAX_INTERACTIONS_OPEN = 8;

function validId(id) {
  return typeof id === 'string' && id.length >= 1 && id.length <= 64;
}

function errorParts(e) {
  let name = 'Error', message = '';
  try {
    if (e !== null && typeof e === 'object') {
      if (typeof e.name === 'string' && e.name) name = e.name;
      message = typeof e.message === 'string' ? e.message : '';
    } else if (e !== undefined) {
      message = String(e);
    }
  } catch (x) {
    message = '';
  }
  return { name: clip(name, MAX_ERROR_NAME), message: clip(message, MAX_ERROR_MESSAGE) };
}

function postError(id, name, message) {
  post('result', {
    call_id: id,
    ok: false,
    error: { name: clip(name, MAX_ERROR_NAME), message: clip(message, MAX_ERROR_MESSAGE) },
  });
}

function postValueText(id, valueText, declarative) {
  const outcome = declarative ? ',"declarative":' + jsonStringify(declarative) : '';
  postText('result', '{"call_id":' + jsonStringify(id) + ',"ok":true' + outcome + ',"value":' + valueText + '}');
}

function serializeResult(value) {
  if (value === undefined) return { text: 'null' };
  let text;
  try {
    text = jsonStringify(value);
  } catch (e) {
    return { name: 'DataCloneError', message: 'result_not_serializable' };
  }
  if (typeof text !== 'string') return { name: 'DataCloneError', message: 'result_not_serializable' };
  if (text.length > MAX_RESULT_VALUE) return { name: 'QuotaExceededError', message: 'result_too_large' };
  return { text };
}

function finishCall(call) {
  call.settled = true;
  calls.delete(call.id);
  if (call.cleanup) call.cleanup();
}

function finishValue(call, value, declarative) {
  finishCall(call);
  const out = serializeResult(value);
  if (out.text !== undefined) postValueText(call.id, out.text, declarative);
  else postError(call.id, out.name, out.message);
}

function finishError(call, error) {
  finishCall(call);
  const parts = errorParts(error);
  postError(call.id, parts.name, parts.message);
}

function requestInteraction(call, callback) {
  if (typeof callback !== 'function') {
    return NativePromise.reject(new TypeError('requestUserInteraction: callback must be a function'));
  }
  if (call.cancelled || call.settled) {
    return NativePromise.reject(domError('NotAllowedError', 'no_executing_call'));
  }
  if (call.interactions.size >= MAX_INTERACTIONS_OPEN) {
    return NativePromise.reject(domError('NotAllowedError', 'interactions_full'));
  }
  call.asked += 1;
  const id = 'i' + call.asked;
  return new NativePromise((resolve, reject) => {
    call.interactions.set(id, { resolve, reject, callback, state: 'asked' });
    post('interaction', { call_id: call.id, interaction_id: id, phase: 'request' });
  });
}

function endInteraction(call, id, entry, ok) {
  if (entry.state !== 'open') return false;
  entry.state = 'ended';
  call.interactions.delete(id);
  post('interaction', { call_id: call.id, interaction_id: id, phase: 'end', ok });
  return true;
}

function onInteraction(m) {
  const call = calls.get(m.call_id);
  const id = m.interaction_id;
  const entry = call && validId(id) ? call.interactions.get(id) : undefined;
  if (!entry) return;
  // The host posts 'open' and later 'declined' for the same interaction, so a
  // decline must also reach an entry whose callback is already running.
  if (entry.state === 'open' && m.decision === 'declined') {
    entry.state = 'closed';
    call.interactions.delete(id);
    entry.reject(domError('NotAllowedError', typeof m.cause === 'string' ? m.cause : 'declined'));
    return;
  }
  if (entry.state !== 'asked') return;
  if (m.decision !== 'open') {
    entry.state = 'closed';
    call.interactions.delete(id);
    entry.reject(domError('NotAllowedError', typeof m.cause === 'string' ? m.cause : String(m.decision)));
    return;
  }
  entry.state = 'open';
  let pending;
  try {
    pending = entry.callback();
  } catch (e) {
    if (endInteraction(call, id, entry, false)) entry.reject(e);
    return;
  }
  NativePromise.resolve(pending).then(
    (value) => { if (endInteraction(call, id, entry, true)) entry.resolve(value); },
    (error) => { if (endInteraction(call, id, entry, false)) entry.reject(error); },
  );
}

function runImperative(call, input) {
  const rec = call.rec;
  let pending;
  try {
    pending = rec.execute.call(rec.thisArg, input, nativeFreeze({
      signal: call.ac.signal,
      requestUserInteraction: (callback) => requestInteraction(call, callback),
    }));
  } catch (e) {
    finishError(call, e);
    return;
  }
  NativePromise.resolve(pending).then(
    (value) => finishValue(call, value, undefined),
    (error) => finishError(call, error),
  );
}

function onExecute(m) {
  const id = m.call_id;
  if (!validId(id)) return;
  if (calls.has(id)) return postError(id, 'InvalidStateError', 'duplicate_call');
  if (calls.size >= MAX_CALLS) return postError(id, 'QuotaExceededError', 'too_many_calls');
  const rec = typeof m.name === 'string' ? registry.get(m.name) : undefined;
  if (!rec) return postError(id, 'NotFoundError', 'tool_not_found');
  const call = {
    id, rec, ac: new NativeAbortController(), interactions: new NativeMap(),
    asked: 0, cancelled: false, settled: false, cleanup: null,
  };
  calls.set(id, call);
  if (rec.kind === 'declarative') runDeclarative(call, m.input);
  else runImperative(call, m.input);
}

function onCancel(m) {
  const call = calls.get(m.call_id);
  if (!call) return;
  const cause = typeof m.cause === 'string' ? m.cause : 'operation_cancelled';
  call.cancelled = true;
  calls.delete(call.id);
  for (const entry of call.interactions.values()) {
    entry.state = 'closed';
    entry.reject(domError('AbortError', cause));
  }
  call.interactions.clear();
  call.ac.abort(domError('AbortError', cause));
  if (call.rec.kind === 'declarative') fireEvent('toolcancel', call.rec.name);
  if (call.cleanup) call.cleanup();
}

function answerDocument(id) {
  pendingDocuments.delete(id);
  const script = doc.querySelector('script[type="application/ld+json"]');
  if (!script) return postValueText(id, 'null', 'document');
  const text = script.textContent;
  if (text.length > MAX_LD_JSON) return postError(id, 'QuotaExceededError', 'document_value_too_large');
  let value;
  try {
    value = jsonStringify(jsonParse(text));
  } catch (e) {
    return postError(id, 'SyntaxError', 'ld_json_not_parseable');
  }
  if (value.length > MAX_LD_JSON) return postError(id, 'QuotaExceededError', 'document_value_too_large');
  postValueText(id, value, 'document');
}

function onDocumentResponse(m) {
  const id = m.call_id;
  if (!validId(id)) return;
  if (pendingDocuments.size >= MAX_PENDING_DOCUMENTS) return postError(id, 'QuotaExceededError', 'too_many_document_responses');
  pendingDocuments.add(id);
  if (doc.readyState === 'loading') doc.addEventListener('DOMContentLoaded', () => answerDocument(id), { once: true });
  else answerDocument(id);
}

function deliver(text) {
  let m;
  try {
    m = jsonParse(text);
  } catch (e) {
    return;
  }
  if (m === null || typeof m !== 'object') return;
  try {
    if (m.type === 'execute') onExecute(m);
    else if (m.type === 'cancel') onCancel(m);
    else if (m.type === 'interaction') onInteraction(m);
    else if (m.type === 'document_response') onDocumentResponse(m);
  } catch (e) {
    if (validId(m.call_id)) {
      const parts = errorParts(e);
      postError(m.call_id, parts.name, parts.message);
    }
  }
}

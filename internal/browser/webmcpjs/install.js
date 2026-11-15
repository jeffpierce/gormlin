// install.js: part 6, last. Defines document.modelContext (only that; there is
// no navigator.modelContext), starts the form scan, says hello, and returns
// deliver, which C keeps and calls with each host body.

if (!globalThis.isSecureContext) {
  // A plain-http site gets no WebMCP, as the spec requires. Returning nothing
  // makes C treat the context as not installed.
  post('hello', { secure: false });
  return undefined;
}

const contextPrototype = Object.getPrototypeOf(modelContext);

function defineMethod(name, fn) {
  nativeDefine(contextPrototype, name, { value: fn, writable: true, configurable: true });
}

function annotationHints(flags) {
  return {
    readOnlyHint: flags.read_only,
    untrustedContentHint: flags.untrusted_content,
    consequentialHint: flags.consequential,
    debugging: flags.debugging,
  };
}

// getTools and executeTool see this document's own tools only. A page that
// calls its own tool through them skips host consent and the audit log, exactly
// as if it called its own function.
function getTools() {
  return NativePromise.resolve(nativeFreeze(sortedRecords().map((rec) => nativeFreeze({
    name: rec.name,
    title: rec.title,
    description: rec.description,
    inputSchema: jsonParse(jsonStringify(rec.schema)),
    annotations: nativeFreeze(annotationHints(rec.annotations)),
  }))));
}

function executeTool(tool, input, options) {
  const name = typeof tool === 'string' ? tool : tool && tool.name;
  const rec = registry.get(name);
  if (!rec) return NativePromise.reject(domError('NotFoundError', 'tool_not_found'));
  if (rec.kind !== 'imperative') return NativePromise.reject(domError('NotSupportedError', 'declarative_tool_runs_through_the_host'));
  const signal = options && options.signal;
  if (signal && signal.aborted) return NativePromise.reject(signal.reason);
  const ac = new NativeAbortController();
  if (signal) signal.addEventListener('abort', () => ac.abort(signal.reason), { once: true });
  return new NativePromise((resolve) => resolve(rec.execute.call(rec.thisArg, input, nativeFreeze({
    signal: ac.signal,
    requestUserInteraction: () => NativePromise.reject(domError('NotAllowedError', 'no_host_call')),
  })))).then((value) => {
    const out = serializeResult(value);
    if (out.text === undefined) throw domError(out.name, out.message);
    return out.text;
  });
}

defineMethod('registerTool', registerTool);
defineMethod('getTools', getTools);
defineMethod('executeTool', executeTool);
nativeDefine(contextPrototype, Symbol.toStringTag, { value: 'ModelContext', configurable: true });
for (const type of ['toolchange', 'toolactivated', 'toolcancel']) {
  const handlers = new WeakMap();
  nativeDefine(contextPrototype, 'on' + type, {
    enumerable: true,
    configurable: true,
    get() { return handlers.get(this) || null; },
    set(fn) {
      const old = handlers.get(this);
      if (old) this.removeEventListener(type, old);
      if (typeof fn === 'function') {
        handlers.set(this, fn);
        this.addEventListener(type, fn);
      } else {
        handlers.delete(this);
      }
    },
  });
}

// Own and non-configurable: it shadows any native getter on Document.
nativeDefine(doc, 'modelContext', { value: modelContext, enumerable: true, configurable: false, writable: false });

new MutationObserver(scheduleScan).observe(doc, {
  subtree: true,
  childList: true,
  attributes: true,
  characterData: true,
  // Keep this list aligned with collectFields, fieldSchema and labelText.
  attributeFilter: ['toolname', 'tooldescription', 'toolparamdescription', 'toolautosubmit',
    'name', 'required', 'disabled', 'type', 'min', 'max', 'step', 'minlength', 'maxlength',
    'multiple', 'value', 'label', 'for', 'id', 'form', 'aria-description'],
});
if (doc.readyState === 'loading') doc.addEventListener('DOMContentLoaded', syncForms, { once: true });
else syncForms();

post('hello', { secure: true });
markDirty();
return deliver;

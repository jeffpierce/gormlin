// register.js: part 2. document.modelContext.registerTool and its validation.
// Each failure rejects the promise (TypeError for a bad field, DOMException for
// a duplicate or a bound) and posts one "rejected" body with the cause.

function rejectTool(kind, name, cause, error) {
  postRejected(kind, name, cause);
  return NativePromise.reject(error);
}

function annotationFlags(annotations) {
  const a = annotations && typeof annotations === 'object' ? annotations : {};
  return {
    read_only: a.readOnlyHint === true,
    untrusted_content: a.untrustedContentHint === true,
    consequential: a.consequentialHint === true,
    debugging: a.debugging === true,
  };
}

function readSchema(inputSchema) {
  if (inputSchema === undefined) return { schema: {} };
  if (inputSchema === null || typeof inputSchema !== 'object' || Array.isArray(inputSchema)) {
    return { cause: 'input_schema_invalid' };
  }
  let text;
  try {
    text = jsonStringify(inputSchema);
  } catch (e) {
    return { cause: 'input_schema_invalid' };
  }
  if (typeof text !== 'string') return { cause: 'input_schema_invalid' };
  if (text.length > MAX_SCHEMA) return { cause: 'input_schema_too_large' };
  return { schema: jsonParse(text) };
}

function readExposedTo(options) {
  const list = options.exposedTo;
  if (list === undefined) return { value: [] };
  if (!Array.isArray(list) || list.length > MAX_EXPOSED) return { cause: 'exposed_to_invalid' };
  const out = [];
  for (const entry of list) {
    if (typeof entry !== 'string' || entry.length > MAX_EXPOSED_UNITS) return { cause: 'exposed_to_invalid' };
    out.push(entry);
  }
  return { value: out };
}

function registerTool(tool, options) {
  const kind = 'imperative';
  if (tool === null || typeof tool !== 'object') {
    return rejectTool(kind, '', 'name_invalid', new TypeError('registerTool: tool must be an object'));
  }
  const opts = options === undefined || options === null ? {} : options;
  if (typeof opts !== 'object') {
    return rejectTool(kind, tool.name, 'exposed_to_invalid', new TypeError('registerTool: options must be an object'));
  }
  if (opts.signal && opts.signal.aborted) {
    return NativePromise.reject(opts.signal.reason !== undefined ? opts.signal.reason : domError('AbortError', 'aborted'));
  }
  const name = tool.name;
  if (!validName(name)) {
    return rejectTool(kind, name, 'name_invalid', new TypeError('registerTool: invalid name'));
  }
  if (registry.has(name)) {
    return rejectTool(kind, name, 'name_duplicate', domError('InvalidStateError', 'a tool named ' + name + ' is registered'));
  }
  if (tool.description === undefined || tool.description === null) {
    return rejectTool(kind, name, 'description_invalid', new TypeError('registerTool: description is required'));
  }
  const description = String(tool.description);
  if (description.length < 1 || description.length > MAX_DESCRIPTION) {
    return rejectTool(kind, name, 'description_invalid', new TypeError('registerTool: description must be 1..4096 units'));
  }
  const title = tool.title === undefined || tool.title === null ? '' : String(tool.title);
  if (title.length > MAX_TITLE) {
    return rejectTool(kind, name, 'title_too_long', new TypeError('registerTool: title is over 256 units'));
  }
  const schema = readSchema(tool.inputSchema);
  if (schema.cause) {
    return rejectTool(kind, name, schema.cause, new TypeError('registerTool: ' + schema.cause));
  }
  if (typeof tool.execute !== 'function') {
    return rejectTool(kind, name, 'execute_not_function', new TypeError('registerTool: execute must be a function'));
  }
  const exposed = readExposedTo(opts);
  if (exposed.cause) {
    return rejectTool(kind, name, exposed.cause, new TypeError('registerTool: exposedTo is invalid'));
  }
  if (registry.size >= MAX_TOOLS) {
    return rejectTool(kind, name, 'tools_full', domError('QuotaExceededError', 'at most 64 tools per document'));
  }
  const rec = {
    name,
    title,
    description,
    schema: schema.schema,
    annotations: annotationFlags(tool.annotations),
    kind,
    autosubmit: false,
    exposedTo: exposed.value,
    execute: tool.execute,
    thisArg: tool,
  };
  if (!fits(rec)) {
    return rejectTool(kind, name, 'snapshot_full', domError('QuotaExceededError', 'the tool list would be too large'));
  }
  registry.set(name, rec);
  if (opts.signal) {
    opts.signal.addEventListener('abort', () => removeRecord(rec), { once: true });
  }
  markDirty();
  return NativePromise.resolve(undefined);
}

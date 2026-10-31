// forms.js: part 3. Declarative tools: keep the registry in step with
// form[toolname][tooldescription] elements, and execute a call by filling the
// form and submitting it. See formfields.js for schema synthesis and filling.

const formRejects = new WeakMap(); // form -> last cause posted, so a rescan stays quiet
const SCAN_GAP_MS = 250;

function rejectForm(form, name, cause) {
  if (formRejects.get(form) === cause) return;
  formRejects.set(form, cause);
  postRejected('declarative', name, cause);
}

function declarativeRecord(form) {
  const name = form.getAttribute('toolname');
  const description = form.getAttribute('tooldescription');
  if (!validName(name)) return { name, cause: 'name_invalid' };
  if (description.length < 1 || description.length > MAX_DESCRIPTION) return { name, cause: 'description_invalid' };
  const collected = collectFields(form);
  if (collected.cause) return { name, cause: collected.cause };
  const schema = formSchema(collected.fields);
  if (jsonStringify(schema).length > MAX_SCHEMA) return { name, cause: 'input_schema_too_large' };
  return {
    name,
    rec: {
      name, title: '', description, schema, kind: 'declarative',
      annotations: { read_only: false, untrusted_content: false, consequential: false, debugging: false },
      autosubmit: form.hasAttribute('toolautosubmit'), exposedTo: [], form,
    },
  };
}

function sameWire(a, b) {
  return jsonStringify(wireTool(a)) === jsonStringify(wireTool(b));
}

function syncForms() {
  let changed = false;
  const forms = Array.from(doc.querySelectorAll('form[toolname][tooldescription]'));
  for (const rec of Array.from(registry.values())) {
    if (rec.kind !== 'declarative') continue;
    if (!forms.includes(rec.form) || rec.form.getAttribute('toolname') !== rec.name) {
      registry.delete(rec.name);
      changed = true;
    }
  }
  for (const form of forms) {
    const built = declarativeRecord(form);
    const holder = built.name ? registry.get(built.name) : undefined;
    if (built.cause) {
      if (holder && holder.form === form) {
        registry.delete(built.name);
        changed = true;
      }
      rejectForm(form, built.name, built.cause);
      continue;
    }
    const rec = built.rec;
    if (holder && holder.form !== form) { rejectForm(form, rec.name, 'name_duplicate'); continue; }
    if (holder && sameWire(holder, rec)) { formRejects.delete(form); continue; }
    if (!holder && registry.size >= MAX_TOOLS) { rejectForm(form, rec.name, 'tools_full'); continue; }
    if (!fits(rec)) { rejectForm(form, rec.name, 'snapshot_full'); continue; }
    registry.set(rec.name, rec);
    formRejects.delete(form);
    changed = true;
  }
  if (changed) markDirty();
}

let scanScheduled = false;
function scheduleScan() {
  if (scanScheduled) return;
  scanScheduled = true;
  nativeSetTimeout(() => { scanScheduled = false; syncForms(); }, SCAN_GAP_MS);
}

function focusSubmit(form) {
  const button = form.querySelector('input[type="submit"],button[type="submit"],button:not([type])');
  if (button) button.focus();
}

// submitForCall runs form.requestSubmit() with a one-shot capture listener that
// marks the event agentInvoked and gives it respondWith. requestSubmit
// dispatches synchronously, so everything the page did is known when it returns.
function submitForCall(call, form) {
  const state = { event: null, responded: null };
  const listener = (event) => {
    if (event.target !== form) return;
    state.event = event;
    nativeDefine(event, 'agentInvoked', { value: true });
    nativeDefine(event, 'respondWith', {
      value: (promise) => {
        if (!event.defaultPrevented) throw domError('InvalidStateError', 'respondWith_requires_preventDefault');
        if (state.responded) throw domError('InvalidStateError', 'respondWith_called_twice');
        state.responded = NativePromise.resolve(promise);
      },
    });
  };
  window.addEventListener('submit', listener, true);
  try {
    form.requestSubmit();
  } catch (e) {
    finishError(call, e);
    return;
  } finally {
    window.removeEventListener('submit', listener, true);
  }
  if (!state.event) return finishError(call, domError('InvalidStateError', 'form_validation_failed'));
  if (state.responded) {
    state.responded.then((value) => finishValue(call, value, 'responded'), (error) => finishError(call, error));
    return;
  }
  if (state.event.defaultPrevented) {
    return finishError(call, domError('InvalidStateError', 'default_prevented_without_respondWith'));
  }
  post('navigating', { call_id: call.id });
}

function runDeclarative(call, input) {
  const form = call.rec.form;
  if (!form.isConnected) return finishError(call, domError('InvalidStateError', 'form_removed'));
  const collected = collectFields(form);
  if (collected.cause) return finishError(call, domError('QuotaExceededError', collected.cause));
  const bad = fillFields(collected.fields, input);
  if (bad) return finishError(call, bad);
  fireEvent('toolactivated', call.rec.name);
  const onReset = () => {
    if (call.cancelled || call.settled) return;
    fireEvent('toolcancel', call.rec.name);
    finishError(call, domError('AbortError', 'page_reset'));
  };
  form.addEventListener('reset', onReset);
  call.cleanup = () => form.removeEventListener('reset', onReset);
  if (!call.rec.autosubmit) {
    focusSubmit(form);
    finishValue(call, null, 'awaiting_user_submit');
    return;
  }
  submitForCall(call, form);
}

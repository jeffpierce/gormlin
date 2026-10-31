// formfields.js: part 4. Declarative tools: read a form's controls into fields,
// synthesize the JSON Schema from them, and fill them from a tool call.
// Excluded on purpose: hidden, file, password, submit, button, reset and image
// controls, and disabled or unnamed ones. Regex and nested constraints are lost.

const SKIP_INPUT_TYPES = new NativeSet(['hidden', 'file', 'password', 'submit', 'button', 'reset', 'image']);
const STRING_FORMATS = {
  email: 'email', url: 'uri', date: 'date', time: 'time',
  'datetime-local': 'date-time', month: 'month', week: 'week',
};
const MAX_FORM_PROPERTIES = 64, MAX_PARAM_DESCRIPTION = 512, MAX_OPTIONS = 256;

function nativeSetter(ctor, property) {
  return Object.getOwnPropertyDescriptor(ctor.prototype, property).set;
}
const setInputValue = nativeSetter(HTMLInputElement, 'value');
const setInputChecked = nativeSetter(HTMLInputElement, 'checked');
const setTextareaValue = nativeSetter(HTMLTextAreaElement, 'value');
const setSelectValue = nativeSetter(HTMLSelectElement, 'value');

function setOwn(target, key, value) {
  nativeDefine(target, key, { value, enumerable: true, writable: true, configurable: true });
}

function labelText(el) {
  const parts = [];
  for (const label of el.labels || []) {
    const copy = label.cloneNode(true);
    for (const inner of copy.querySelectorAll('input,select,textarea,button,output')) inner.remove();
    const text = copy.textContent.replace(/\s+/g, ' ').trim();
    if (text) parts.push(text);
  }
  return parts.join(' ');
}

// describe: toolparamdescription, then the label text, then aria-description.
function describe(el) {
  const text = el.getAttribute('toolparamdescription') || labelText(el) || el.getAttribute('aria-description') || '';
  return clip(text.trim(), MAX_PARAM_DESCRIPTION);
}

function numberAttribute(el, attribute) {
  const raw = el.getAttribute(attribute);
  if (raw === null || raw.trim() === '') return undefined;
  const value = Number(raw);
  return Number.isFinite(value) ? value : undefined;
}

function optionList(items, valueOf, titleOf) {
  const out = [];
  for (const item of items) {
    const value = valueOf(item);
    if (value === '' || out.length >= MAX_OPTIONS) continue;
    out.push({ const: value, title: clip(titleOf(item) || value, MAX_PARAM_DESCRIPTION) });
  }
  return out;
}

function fieldKind(el, type) {
  if (el.tagName === 'SELECT') return el.multiple ? 'multiselect' : 'select';
  if (el.tagName === 'TEXTAREA') return 'text';
  if (type === 'checkbox') return 'check';
  if (type === 'radio') return 'radio';
  return 'text';
}

function fieldSchema(field) {
  const el = field.els[0];
  let schema;
  if (field.kind === 'text') {
    const type = field.type;
    if (type === 'number' || type === 'range') {
      schema = { type: 'number' };
      const min = numberAttribute(el, 'min'), max = numberAttribute(el, 'max'), step = numberAttribute(el, 'step');
      if (min !== undefined) schema.minimum = min;
      if (max !== undefined) schema.maximum = max;
      if (step !== undefined && step > 0) schema.multipleOf = step;
    } else {
      schema = { type: 'string' };
      if (STRING_FORMATS[type]) schema.format = STRING_FORMATS[type];
      if (el.maxLength >= 0) schema.maxLength = el.maxLength;
      if (el.minLength >= 0) schema.minLength = el.minLength;
    }
  } else if (field.kind === 'check' && field.els.length === 1) {
    schema = { type: 'boolean' };
  } else if (field.kind === 'check') {
    const items = optionList(field.els, (c) => c.value, labelText);
    schema = { type: 'array', items: { oneOf: items }, uniqueItems: true };
  } else if (field.kind === 'radio') {
    schema = { type: 'string', oneOf: optionList(field.els, (r) => r.value, labelText) };
  } else {
    const options = optionList(Array.from(el.options).filter((o) => !o.disabled), (o) => o.value, (o) => o.text.trim());
    schema = field.kind === 'multiselect'
      ? { type: 'array', items: { oneOf: options }, uniqueItems: true }
      : { type: 'string', oneOf: options };
  }
  const description = describe(el);
  if (description) schema.description = description;
  return schema;
}

// collectFields reads the form as it is now. cause is set when it has too many
// controls to describe.
function collectFields(form) {
  const byName = new NativeMap();
  for (const el of form.elements) {
    const tag = el.tagName;
    if (tag !== 'INPUT' && tag !== 'SELECT' && tag !== 'TEXTAREA') continue;
    if (el.disabled) continue;
    const name = el.getAttribute('name');
    if (!name || name.length > MAX_NAME) continue;
    const type = tag === 'INPUT' ? (el.type || 'text').toLowerCase() : tag.toLowerCase();
    if (tag === 'INPUT' && SKIP_INPUT_TYPES.has(type)) continue;
    const kind = fieldKind(el, type);
    const field = byName.get(name);
    if (field) {
      if (field.kind === kind && (kind === 'check' || kind === 'radio')) {
        field.els.push(el);
        field.required = field.required || el.required;
      }
      continue;
    }
    if (byName.size >= MAX_FORM_PROPERTIES) return { cause: 'form_properties_full' };
    byName.set(name, { name, kind, type, els: [el], required: el.required });
  }
  return { fields: Array.from(byName.values()) };
}

function formSchema(fields) {
  const properties = {};
  const required = [];
  for (const field of fields) {
    setOwn(properties, field.name, fieldSchema(field));
    if (field.required) required.push(field.name);
  }
  const schema = { type: 'object', properties, additionalProperties: false };
  if (required.length) schema.required = required;
  return schema;
}

function notify(el) {
  el.dispatchEvent(new Event('input', { bubbles: true }));
  el.dispatchEvent(new Event('change', { bubbles: true }));
}

function badInput(message) {
  return { name: 'TypeError', message: clip(message, MAX_ERROR_MESSAGE) };
}

function fillField(field, value) {
  const el = field.els[0];
  const label = clip(field.name, 64);
  if (field.kind === 'text') {
    if (typeof value !== 'string' && typeof value !== 'number') return badInput('type_mismatch:' + label);
    (el.tagName === 'TEXTAREA' ? setTextareaValue : setInputValue).call(el, String(value));
    notify(el);
  } else if (field.kind === 'check' && field.els.length === 1) {
    if (typeof value !== 'boolean') return badInput('type_mismatch:' + label);
    setInputChecked.call(el, value);
    notify(el);
  } else if (field.kind === 'check' || field.kind === 'multiselect') {
    if (!Array.isArray(value) || value.some((v) => typeof v !== 'string')) return badInput('type_mismatch:' + label);
    if (field.kind === 'check') {
      for (const box of field.els) { setInputChecked.call(box, value.includes(box.value)); notify(box); }
    } else {
      for (const option of el.options) option.selected = value.includes(option.value);
      notify(el);
    }
  } else if (field.kind === 'radio') {
    const pick = typeof value === 'string' ? field.els.find((r) => r.value === value) : undefined;
    if (!pick) return badInput('value_not_offered:' + label);
    setInputChecked.call(pick, true);
    notify(pick);
  } else {
    if (typeof value !== 'string') return badInput('type_mismatch:' + label);
    setSelectValue.call(el, value);
    if (el.value !== value) return badInput('value_not_offered:' + label);
    notify(el);
  }
  return null;
}

// fillFields applies the call's input; the first problem is returned as an
// {name, message} error and nothing further is touched.
function fillFields(fields, input) {
  if (input === null || typeof input !== 'object' || Array.isArray(input)) return badInput('input_not_object');
  const byName = new NativeMap(fields.map((f) => [f.name, f]));
  const keys = Object.keys(input);
  for (const key of keys) if (!byName.has(key)) return badInput('unknown_field:' + clip(key, 64));
  for (const key of keys) {
    const bad = fillField(byName.get(key), input[key]);
    if (bad) return bad;
  }
  return null;
}

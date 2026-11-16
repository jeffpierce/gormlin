import type { Field, FieldValue } from '../bridge/generated/askUser.gen';
import type { AskUserQuestion } from '../bridge/askUserClient';

/** Editable state of one MCP form field before it becomes a wire value. */
type DraftValue = string | readonly string[];
export type McpDraft = Readonly<Record<string, DraftValue>>;

const label = (field: Field): string => field.title?.trim() || field.name;

function defaultDraft(field: Field): DraftValue {
  const value = field.default;
  switch (field.kind) {
    case 'boolean': return value?.bool === undefined ? '' : value.bool ? 'yes' : 'no';
    case 'number': case 'integer': return value?.number === undefined ? '' : String(value.number);
    case 'choice': return value?.choices?.[0] ?? '';
    case 'choices': return value?.choices ?? [];
    default: return value?.text ?? '';
  }
}

export function initialMcpDraft(question: AskUserQuestion | undefined): McpDraft {
  const draft: Record<string, DraftValue> = {};
  for (const field of question?.form ?? []) draft[field.name] = defaultDraft(field);
  return draft;
}

// A datetime-local input has no zone; the protocol's date-time is RFC 3339.
const toDateTime = (local: string): string => {
  const parsed = new Date(local);
  return Number.isNaN(parsed.getTime()) ? local : parsed.toISOString().replace(/\.\d{3}Z$/, 'Z');
};

/** The submitted form, or the first field that still needs an answer. */
export function mcpDraftValues(question: AskUserQuestion, draft: McpDraft): { values: Record<string, FieldValue>; problem: string | null } {
  const values: Record<string, FieldValue> = {};
  for (const field of question.form ?? []) {
    const raw = draft[field.name];
    if (raw === undefined || raw === '') {
      if (field.required) return { values, problem: `${label(field)} needs an answer.` };
      continue;
    }
    // An unticked optional list is left out; a required one is sent empty and
    // the server's own limits decide.
    if (Array.isArray(raw) && raw.length === 0 && !field.required) continue;
    switch (field.kind) {
      case 'boolean': values[field.name] = { bool: raw === 'yes' }; break;
      case 'number': case 'integer': {
        const number = Number(raw);
        if (!Number.isFinite(number) || (field.kind === 'integer' && !Number.isInteger(number))) return { values, problem: `${label(field)} needs ${field.kind === 'integer' ? 'a whole number' : 'a number'}.` };
        values[field.name] = { number };
        break;
      }
      case 'choice': values[field.name] = { choices: [raw as string] }; break;
      case 'choices': values[field.name] = { choices: [...(raw as readonly string[])] }; break;
      default: values[field.name] = { text: field.format === 'date-time' ? toDateTime(raw as string) : raw as string };
    }
  }
  return { values, problem: null };
}

const textInputType = (format?: string): string => format === 'email' ? 'email' : format === 'uri' ? 'url'
  : format === 'date' ? 'date' : format === 'date-time' ? 'datetime-local' : 'text';

/** The fields of an MCP server's form. Every server string is plain text. */
export function McpFormFields({ question, draft, onChange, disabled }: {
  readonly question: AskUserQuestion; readonly draft: McpDraft; readonly disabled: boolean;
  readonly onChange: (name: string, value: DraftValue) => void;
}) {
  const fields = question.form ?? [];
  if (fields.length === 0) return null;
  return <div className="askUserDialog__form">{fields.map((field) => {
    const id = `ask-user-${question.question_id}-${field.name}`;
    const value = draft[field.name] ?? defaultDraft(field);
    const caption = <>{label(field)}{field.required ? <span className="askUserDialog__required"> (required)</span> : null}</>;
    const help = field.description ? <small className="askUserDialog__fieldHelp">{field.description}</small> : null;
    if (field.kind === 'boolean' || field.kind === 'choice' || field.kind === 'choices') {
      const options = field.kind === 'boolean' ? [{ value: 'yes', label: 'Yes' }, { value: 'no', label: 'No' }] : field.choices ?? [];
      const many = field.kind === 'choices';
      if (!many && options.length > 6) {
        return <div key={field.name} className="askUserDialog__field"><label htmlFor={id}>{caption}</label>{help}
          <select id={id} value={value as string} disabled={disabled} onChange={(event) => onChange(field.name, event.target.value)}>
            <option value="">Choose one</option>
            {options.map((option) => <option key={option.value} value={option.value}>{option.label}</option>)}
          </select></div>;
      }
      return <fieldset key={field.name} className="askUserDialog__field askUserDialog__fieldset" disabled={disabled}>
        <legend>{caption}</legend>{help}
        {options.map((option) => {
          const picked = many ? (value as readonly string[]).includes(option.value) : value === option.value;
          return <label key={option.value} className="askUserDialog__fieldChoice">
            <input type={many ? 'checkbox' : 'radio'} name={id} checked={picked} onChange={() => onChange(field.name, many
              ? picked ? (value as readonly string[]).filter((v) => v !== option.value) : [...(value as readonly string[]), option.value]
              : option.value)} />
            <span>{option.label}</span>
          </label>;
        })}
      </fieldset>;
    }
    const numeric = field.kind === 'number' || field.kind === 'integer';
    return <div key={field.name} className="askUserDialog__field"><label htmlFor={id}>{caption}</label>{help}
      <input id={id} type={numeric ? 'number' : textInputType(field.format)} value={value as string} disabled={disabled}
        step={field.kind === 'integer' ? 1 : numeric ? 'any' : undefined} min={field.minimum} max={field.maximum}
        maxLength={numeric ? undefined : field.max_length ?? 8192} autoComplete="off"
        onChange={(event) => onChange(field.name, event.target.value)} /></div>;
  })}</div>;
}

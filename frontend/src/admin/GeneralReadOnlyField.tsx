type FieldKind = 'text' | 'select' | 'toggle';
export interface GeneralField<Draft> { readonly label: string; readonly span: 1 | 2 | 3 | 6; readonly kind?: FieldKind; readonly help?: string; /** The longer explanation: the help line’s tooltip, never on the page. */ readonly detail?: string; readonly options?: readonly string[]; readonly draftKey?: keyof Draft; readonly supported?: boolean; /** Paths and URLs are shown in the mono face. */ readonly mono?: boolean }

export const fieldID = (section: string, label: string): string => `general-${section}-${label}`.toLowerCase().replace(/[^a-z0-9]+/g, '-');

export function UnavailableField<Draft>({ field, section }: { readonly field: GeneralField<Draft>; readonly section: string }) {
  const options = field.options ?? [];
  return <div className="generalPanel__field" style={{ gridColumn: `span ${field.span}` }}>
    <label className="generalPanel__label" htmlFor={fieldID(section, field.label)}>{field.label}<span className="generalPanel__dirty" aria-hidden="true" /></label>
    {field.kind === 'select' ? <select id={fieldID(section, field.label)} className="generalPanel__control" disabled value="" aria-label={`${field.label} unavailable`} onChange={() => undefined}><option value="">Unavailable</option>{options.map((option) => <option key={option} value={option}>{option}</option>)}</select> : <input id={fieldID(section, field.label)} className="generalPanel__control" disabled value="" placeholder="Unavailable" aria-label={`${field.label} unavailable`} readOnly />}
    {field.help && <span className="generalPanel__help" title={field.detail}>{field.help}</span>}
  </div>;
}

export function ObservedField<Draft>({ field, section, value, help }: { readonly field: GeneralField<Draft>; readonly section: string; readonly value: string | null; readonly help: string }) {
  const id = fieldID(section, field.label);
  return <div className="generalPanel__field" style={{ gridColumn: `span ${field.span}` }}>
    <label className="generalPanel__label" htmlFor={id}>{field.label}<span className="generalPanel__dirty" aria-hidden="true" /></label>
    <input id={id} className="generalPanel__control" value={value ?? ''} placeholder={value === null ? 'Unavailable' : undefined} aria-label={`${field.label}${value === null ? ' unavailable' : ''}`} readOnly disabled={value === null} />
    <span className="generalPanel__help">{help}</span>
  </div>;
}

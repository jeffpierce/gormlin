import { CodedMessage } from '../shell/CodedMessage';
import { useEffect, useState } from 'react';
import { DEFAULT_TEXT_PREFERENCES, saveTextPreferences, useTextPreferences, type TextPreferences } from '../shell/textPreferences';

export function TextSizeFields() {
  const preferences = useTextPreferences();
  const [draft, setDraft] = useState(() => ({ ui: String(preferences.ui), prose: String(preferences.prose), code: String(preferences.code) }));
  useEffect(() => { setDraft({ ui: String(preferences.ui), prose: String(preferences.prose), code: String(preferences.code) }); }, [preferences]);
  const [error, setError] = useState('');
  const apply = (next: TextPreferences) => {
    try { saveTextPreferences(next); setError(''); }
    catch { setError('The text size preference could not be saved.'); }
  };
  return <section className="generalPanel__section" aria-labelledby="general-text-size-heading">
    <div className="generalPanel__sectionHead"><h3 id="general-text-size-heading">Text size</h3></div>
    <div className="generalPanel__grid">
      {([{ key: 'ui', label: 'Menus and controls' }, { key: 'prose', label: 'Chat prose' }, { key: 'code', label: 'Code' }] as const).map(({ key, label }) => <div key={key} className="generalPanel__field" style={{ gridColumn: 'span 2' }}>
        <label className="generalPanel__label" htmlFor={`general-text-${key}`}>{label} (%)</label>
        <input id={`general-text-${key}`} className="generalPanel__control" type="number" min="50" max="200" step="5" value={draft[key]}
          onChange={(event) => { setDraft({ ...draft, [key]: event.target.value }); if (event.target.value !== '' && event.target.validity.valid) apply({ ...preferences, [key]: Number(event.target.value) }); }}
          onBlur={(event) => { if (!event.target.validity.valid || event.target.value === '') setDraft({ ...draft, [key]: String(preferences[key]) }); }} />
      </div>)}
    </div>
    <button type="button" className="generalPanel__control" style={{ width: 'auto', marginTop: 12 }} onClick={() => apply(DEFAULT_TEXT_PREFERENCES)}>Reset text sizes</button>
    {error && <p className="generalPanel__capability" role="alert"><CodedMessage text={error} /></p>}
  </section>;
}

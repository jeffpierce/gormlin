import { useCallback, useEffect, useRef, useState } from 'react';
import { IdleBackoff, observeReply, scheduleIdle } from '../bridge/idleBackoff';
import type { HostClient } from '../bridge/client';
import type { AskUserAnswer, AskUserQuestion } from '../bridge/askUserClient';
import { Modal } from '../primitives/modal/Modal';
import './AskUserDialog.css';

type Mode = 'options' | 'typed';
type Dictation = { start(): void; lang: string; onresult: ((event: { results: ArrayLike<ArrayLike<{ transcript: string }>> }) => void) | null; onerror: (() => void) | null };
type SpeechWindow = Window & { SpeechRecognition?: new () => Dictation; webkitSpeechRecognition?: new () => Dictation };
const messageOf = (error: unknown): string => error instanceof Error ? error.message : 'The question host could not be reached.';

export function AskUserDialog({ client, enabled }: { readonly client: HostClient; readonly enabled: boolean }) {
  const [questions, setQuestions] = useState<readonly AskUserQuestion[]>([]);
  const [selected, setSelected] = useState<readonly number[]>([]);
  const [mode, setMode] = useState<Mode>('options');
  const [text, setText] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [retained, setRetained] = useState<AskUserAnswer | null>(null);
  const [canDictate, setCanDictate] = useState(false);
  const intro = useRef<HTMLParagraphElement>(null);
  const textInput = useRef<HTMLTextAreaElement | HTMLInputElement | null>(null);
  const active = questions[0];
  const reading = useRef(false);
  const idle = useRef(new IdleBackoff(2000, 6000));

  const refresh = useCallback(async () => {
    if (!enabled || reading.current) return;
    reading.current = true;
    try {
      const next = await client.askUserPending(); observeReply(idle.current, next); setQuestions(next);
    } catch {
      // A failed background poll keeps the last observed questions; the bridge already logged the cause.
    } finally {
      reading.current = false;
    }
  }, [client, enabled]);
  useEffect(() => {
    if (!enabled) { setQuestions([]); return; }
    void refresh();
    idle.current.reset();
    return scheduleIdle(idle.current, () => { void refresh(); });
  }, [enabled, refresh]);
  useEffect(() => {
    setSelected([]); setMode(active?.freeform_only ? 'typed' : 'options'); setText(active?.secret ? '' : active?.suggested_answer ?? '');
    setRetained(null); setError(null);
  }, [active?.question_id]);
  useEffect(() => {
    const speech = window as SpeechWindow;
    setCanDictate(Boolean(speech.SpeechRecognition || speech.webkitSpeechRecognition));
  }, []);

  const send = useCallback(async (answer: AskUserAnswer) => {
    if (busy || !active || answer.question_id !== active.question_id) return;
    setBusy(true); setRetained(answer); setError(null);
    try {
      await client.answerAskUser(answer);
      setRetained(null);
      if (active.secret) setText('');
      await refresh();
    } catch (cause) { setError(messageOf(cause)); }
    finally { setBusy(false); }
  }, [active, busy, client, refresh]);
  const submit = (outcome: AskUserAnswer['outcome']) => {
    if (!active || retained) return;
    const answer: AskUserAnswer = { question_id: active.question_id, command_id: crypto.randomUUID(), outcome,
      ...(outcome === 'selected' ? { selected } : {}), ...(outcome === 'typed' ? { text: active.secret ? text : text.trim() } : {}) };
    void send(answer);
  };
  const stop = async () => {
    if (!active || busy) return;
    setBusy(true); setError(null);
    try { await client.cancel(active.operation_id); await refresh(); }
    catch (cause) { setError(messageOf(cause)); }
    finally { setBusy(false); }
  };
  const dictate = () => {
    const speech = window as SpeechWindow;
    const Constructor = speech.SpeechRecognition || speech.webkitSpeechRecognition;
    if (!Constructor) return;
    const recognition = new Constructor();
    recognition.lang = navigator.language;
    recognition.onresult = (event) => {
      const spoken = event.results[0]?.[0]?.transcript?.trim();
      if (spoken) setText((current) => current ? `${current} ${spoken}` : spoken);
      textInput.current?.focus();
    };
    recognition.onerror = () => setError('Voice input could not start. You can type or use device dictation.');
    try { recognition.start(); } catch { setError('Voice input could not start. You can type or use device dictation.'); }
  };
  if (!active) return null;
  return <Modal open onClose={() => submit('dismissed')} closeLabel="Dismiss question" title={active.question} initialFocusRef={intro} className="askUserDialog">
    <p ref={intro} tabIndex={-1} className="askUserDialog__intro">{active.secret
      ? 'Your answer goes directly to the provider for this question. It is hidden while you type and is not saved as a tool result.'
      : active.freeform_only ? 'Type your answer, or dismiss this question.'
        : 'Choose an answer. Nothing is selected yet. You can type your own answer or dismiss this question.'}</p>
    {questions.length > 1 && <p className="askUserDialog__queued">Question 1 of {questions.length}</p>}
    {!active.freeform_only && <fieldset className="askUserDialog__choices" disabled={busy || retained !== null}>
      <legend>{active.multiple ? 'Choose one or more' : 'Choose one'}</legend>
      {active.options.map((option, index) => <label key={`${active.question_id}:${index}`} className="askUserDialog__choice">
        <input type={active.multiple ? 'checkbox' : 'radio'} name={`ask-user-${active.question_id}`} checked={mode === 'options' && selected.includes(index)} onChange={() => {
          setMode('options'); setSelected((current) => active.multiple
            ? current.includes(index) ? current.filter((value) => value !== index) : [...current, index]
            : [index]);
        }} />
        <span><strong>{option.label}</strong>{option.description && <small>{option.description}</small>}</span>
      </label>)}
    </fieldset>}
    {!active.freeform_only && <button type="button" className="askUserDialog__typeChoice" aria-pressed={mode === 'typed'} onClick={() => { setMode('typed'); setSelected([]); requestAnimationFrame(() => textInput.current?.focus()); }} disabled={busy || retained !== null}>Type your own</button>}
    {mode === 'typed' && <div className="askUserDialog__freeText"><label htmlFor="ask-user-text">Your answer</label>{active.secret
      ? <input id="ask-user-text" type="password" ref={(node) => { textInput.current = node; }} value={text} onChange={(event) => setText(event.target.value)} autoComplete="off" spellCheck={false} maxLength={8192} disabled={busy || retained !== null} />
      : <textarea id="ask-user-text" ref={(node) => { textInput.current = node; }} value={text} onChange={(event) => setText(event.target.value)} maxLength={8192} rows={3} disabled={busy || retained !== null} />}
      {canDictate && !active.secret && <button type="button" onClick={dictate} disabled={busy || retained !== null}>Dictate answer</button>}
    </div>}
    {error && <p className="askUserDialog__error" role="alert">{error}</p>}
    <div className="askUserDialog__actions">
      {retained ? <button type="button" className="askUserDialog__primary" onClick={() => void send(retained)} disabled={busy}>Retry same answer</button>
        : <button type="button" className="askUserDialog__primary" onClick={() => submit(mode === 'typed' ? 'typed' : 'selected')} disabled={busy || (mode === 'typed' ? active.secret ? text.length === 0 : !text.trim() : selected.length === 0)}>Send answer</button>}
      <button type="button" onClick={() => submit('dismissed')} disabled={busy || retained !== null}>Dismiss</button>
      <button type="button" className="askUserDialog__stop" onClick={() => void stop()} disabled={busy}>Stop agent</button>
    </div>
  </Modal>;
}

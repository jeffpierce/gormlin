import { useEffect, useRef, useState } from 'react';
import type { HostClient } from '../bridge/client';
import type { PalaceInstructionRef, PalaceInstructionSnapshot, PalaceMemory, PalaceMemoryMutation } from '../bridge/palaceWire';
import { adminErrorText } from './adminErrorText';
import './PalaceInstructionPicker.css';

export interface PalaceInstructionPickerProps {
  readonly client: HostClient;
  readonly label: 'Soul' | 'Role';
  readonly value: PalaceInstructionRef | null;
  readonly onChange: (value: PalaceInstructionRef | null) => void;
  readonly disabled?: boolean;
  readonly applied?: boolean;
}

const errorText = (reason: unknown): string => adminErrorText(reason, 'Palace instruction authority is unavailable.');
const rejectionCode = (reason: unknown): string => typeof reason === 'object' && reason !== null && 'code' in reason && typeof reason.code === 'string' ? reason.code : '';
const memoryLabel = (memory: PalaceMemory): string => `${memory.subject || '(untitled)'} · ${new Date(memory.updated_at).toLocaleString()}`;
const AGENTS_DATABASE = 'agents';

export function PalaceInstructionPicker({ client, label, value, onChange, disabled = false, applied = false }: PalaceInstructionPickerProps) {
  const displayLabel = label === 'Soul' ? 'persona' : 'role';
  const [memories, setMemories] = useState<readonly PalaceMemory[]>([]);
  const [memoryID, setMemoryID] = useState(value?.database === AGENTS_DATABASE ? value.memory_id : 0);
  const [creating, setCreating] = useState(false);
  const [newSubject, setNewSubject] = useState(''); const [newContent, setNewContent] = useState('');
  const [createBusy, setCreateBusy] = useState(false); const [createError, setCreateError] = useState<string | null>(null);
  const [createStatus, setCreateStatus] = useState<string | null>(null);
  const [pendingCreate, setPendingCreate] = useState<PalaceMemoryMutation | null>(null);
  const [pinnedPreview, setPinnedPreview] = useState<PalaceInstructionSnapshot | null>(null);
  const [catalogBusy, setCatalogBusy] = useState(false); const [resolving, setResolving] = useState(false); const [capturing, setCapturing] = useState(false); const [catalogError, setCatalogError] = useState<string | null>(null); const [resolveError, setResolveError] = useState<string | null>(null); const [captureError, setCaptureError] = useState<string | null>(null);
  const generation = useRef(0); const resolveGeneration = useRef(0); const captureGeneration = useRef(0); const mounted = useRef(true);
  const loadMemories = async (token = generation.current) => {
    setCatalogBusy(true); setMemories([]); setMemoryID(0);
    try { const next = await client.palaceRecent({ database: AGENTS_DATABASE, limit: 100 }); if (mounted.current && generation.current === token) { setMemories(next.memories.filter((memory) => !memory.archived && memory.memory_type === label.toLowerCase())); setCatalogError(null); } }
    catch (reason) { if (mounted.current && generation.current === token) setCatalogError(errorText(reason)); }
    finally { if (mounted.current && generation.current === token) setCatalogBusy(false); }
  };
  useEffect(() => {
    const token = ++generation.current;
    setCatalogBusy(true); setCatalogError(null);
    void loadMemories(token);
    return () => { ++generation.current; };
  }, [client, label]);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; ++generation.current; ++resolveGeneration.current; ++captureGeneration.current; }; }, []);
  useEffect(() => {
    const token = ++resolveGeneration.current; setMemoryID(value?.database === AGENTS_DATABASE ? value.memory_id : 0); setPinnedPreview(null); setResolveError(null); setResolving(Boolean(value));
    if (!value) return () => { ++resolveGeneration.current; };
    void client.palaceInstructionResolve(value).then((snapshot) => { if (mounted.current && resolveGeneration.current === token) setPinnedPreview(snapshot); }).catch((reason) => { if (mounted.current && resolveGeneration.current === token) setResolveError(`Saved ${label.toLowerCase()} source unavailable: ${errorText(reason)}`); }).finally(() => { if (mounted.current && resolveGeneration.current === token) setResolving(false); });
    return () => { ++resolveGeneration.current; };
  }, [client, label, value?.database, value?.memory_id, value?.digest]);
  const selected = memories.find((memory) => memory.id === memoryID);
  const chooseMemory = (next: number) => { setMemoryID(next); setCaptureError(null); };
  const createMemory = async (retry?: PalaceMemoryMutation) => {
    if (createBusy || (!retry && pendingCreate)) return;
    const subject = newSubject.trim(); const content = newContent;
    const encoder = new TextEncoder();
    if (!retry && (!subject || !content.trim() || encoder.encode(subject).length > 1024 || encoder.encode(content).length > 65536)) {
      setCreateError('Enter a subject (up to 1,024 bytes) and source text (up to 65,536 bytes).'); return;
    }
    let mutation: PalaceMemoryMutation;
    try {
      mutation = retry ?? { command_id: crypto.randomUUID(), database: AGENTS_DATABASE, action: 'save', expected_updated_at: '',
        memory: { id: 0, created_at: '', updated_at: '', memory_type: label.toLowerCase(), subject, content,
          keywords: [], tags: [], foundational: false, archived: false } };
    } catch (reason) { setCreateError(errorText(reason)); return; }
    setPendingCreate(mutation); setCreateBusy(true); setCreateError(null); setCreateStatus(null);
    try {
      const receipt = await client.palaceMemoryMutate(mutation);
      if (receipt.database !== AGENTS_DATABASE || receipt.action !== 'save' || receipt.memory.id <= 0
        || receipt.memory.subject !== mutation.memory.subject || receipt.memory.content !== mutation.memory.content
        || receipt.memory.memory_type !== mutation.memory.memory_type) throw new Error('Palace save receipt did not confirm this source. Retry the same command.');
      const fresh = await client.palaceMemoryGet({ database: AGENTS_DATABASE, memory_id: receipt.memory.id });
      if (fresh.updated_at !== receipt.memory.updated_at || fresh.subject !== mutation.memory.subject
        || fresh.content !== mutation.memory.content || fresh.memory_type !== mutation.memory.memory_type)
        throw new Error('Saved source changed before readback. Retry the same command and inspect it.');
      const captured = await client.palaceInstructionCapture({ database: AGENTS_DATABASE, memory_id: fresh.id, expected_updated_at: fresh.updated_at });
      if (!mounted.current) return;
      setMemories((prior) => [fresh, ...prior.filter((memory) => memory.id !== fresh.id)].slice(0, 100));
      setMemoryID(fresh.id); setPendingCreate(null); setCreating(false); setNewSubject(''); setNewContent('');
      onChange(captured.reference);
      setCreateStatus(`${label} source #${fresh.id} selected. Save the agent definition to use it on new turns.`);
    } catch (reason) { if (mounted.current) { if (rejectionCode(reason).startsWith('ERR-') || errorText(reason).startsWith('Invalid Palace memory')) setPendingCreate(null); setCreateError(errorText(reason)); } }
    finally { if (mounted.current) setCreateBusy(false); }
  };
  const useVersion = async () => {
    if (!selected) return;
    const token = ++captureGeneration.current; setCapturing(true); setCaptureError(null);
    try { const snapshot = await client.palaceInstructionCapture({ database: AGENTS_DATABASE, memory_id: selected.id, expected_updated_at: selected.updated_at }); if (mounted.current && captureGeneration.current === token) onChange(snapshot.reference); }
    catch (reason) { if (mounted.current && captureGeneration.current === token) setCaptureError(errorText(reason)); }
    finally { if (mounted.current && captureGeneration.current === token) setCapturing(false); }
  };
  const busy = catalogBusy || resolving || capturing || createBusy;
  return <fieldset className="palaceInstruction" disabled={disabled || busy}><legend>{label === 'Soul' ? 'Persona (soul)' : 'Role'}</legend>
    <div className="palaceInstruction__controls"><label>Saved {displayLabel}<select value={memoryID || ''} onChange={(event) => chooseMemory(Number(event.target.value) || 0)} disabled={Boolean(pendingCreate)}><option value="">Choose a {displayLabel}</option>{memories.map((memory) => <option key={memory.id} value={memory.id}>{memoryLabel(memory)}</option>)}</select></label></div>
    {catalogBusy && <p className="palaceInstruction__muted">Reading saved {displayLabel} sources…</p>}{selected && <div className="palaceInstruction__preview"><strong>{selected.subject || '(untitled)'}</strong><span>Observed version {selected.updated_at}</span><p>{selected.content}</p><button type="button" onClick={() => void useVersion()} disabled={Boolean(pendingCreate)}>Use this version</button></div>}
    <div className="palaceInstruction__create"><button type="button" onClick={() => { setCreating((open) => !open); setCreateError(null); }} disabled={Boolean(pendingCreate)} aria-expanded={creating}>Create {displayLabel}</button></div>
    {creating && <div className="palaceInstruction__createForm"><label>Name<input value={newSubject} onChange={(event) => setNewSubject(event.target.value)} maxLength={1024} disabled={Boolean(pendingCreate)} /></label><label>{label === 'Soul' ? 'Persona' : 'Role'} text<textarea value={newContent} onChange={(event) => setNewContent(event.target.value)} rows={5} disabled={Boolean(pendingCreate)} /></label><button type="button" onClick={() => void createMemory()} disabled={Boolean(pendingCreate)}>Save and select {displayLabel}</button></div>}
    {pendingCreate && !createBusy && <button type="button" onClick={() => void createMemory(pendingCreate)}>Retry same Palace save command</button>}
    {createError && <p className="palaceInstruction__error" role="alert">{createError}</p>}{createStatus && <p className="palaceInstruction__muted" role="status">{createStatus}</p>}
    {value && !pinnedPreview && <div className="palaceInstruction__saved"><strong>{resolving ? `Resolving pinned ${label.toLowerCase()} source…` : applied ? `Saved ${label.toLowerCase()} source is unavailable` : `Selected ${label.toLowerCase()} source is unresolved`}</strong><span>{value.database} · memory {value.memory_id} · {value.digest}</span>{resolveError && <button type="button" onClick={() => onChange(null)}>Remove source</button>}</div>}{pinnedPreview && <div className="palaceInstruction__saved"><strong>{applied ? `Saved ${label.toLowerCase()} source` : `Selected version for ${label.toLowerCase()} definition`}</strong><span>{pinnedPreview.reference.database} · memory {pinnedPreview.reference.memory_id} · {pinnedPreview.reference.digest} · source version {pinnedPreview.source_updated_at}</span><p>{pinnedPreview.subject || '(untitled)'}{pinnedPreview.content ? `\n${pinnedPreview.content}` : ''}</p><button type="button" onClick={() => onChange(null)}>{applied ? 'Remove saved source' : 'Remove selected source'}</button></div>}
    {catalogError && <p className="palaceInstruction__error" role="alert">{catalogError}</p>}{resolveError && <p className="palaceInstruction__error" role="alert">{resolveError}</p>}{captureError && <p className="palaceInstruction__error" role="alert">{captureError}</p>}
  </fieldset>;
}

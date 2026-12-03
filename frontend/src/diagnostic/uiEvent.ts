import type { UIEventInput } from '../bridge/uiEventClient';
import type { DiagnosticLevel } from './metadataRing';
import { recordDiagnosticMetadata } from './metadataRing';

type SendEvent = (event: UIEventInput) => Promise<unknown>;
interface PendingEvent { input: UIEventInput; key: string; last: number; repeats: number }

// This process-local outbox is intentionally independent of the 100-row display
// ring. WARN/ERROR records remain queued while the native bridge is unavailable.
const outbox: PendingEvent[] = [];
const owners = new Set<symbol>();
let activeSender: SendEvent | undefined;
let timer: ReturnType<typeof setTimeout> | undefined;
let flushing = false;
let retry = 250;
const MAX_RETRY = 30_000;
const sensitive = /(token|secret|password|credential|authorization|api[_-]?key|cookie)/i;
const credentialValue = /(bearer\s+\S+|sk-[a-z0-9_-]{8,}|gh[pousr]_[a-z0-9_]{8,})/ig;

function redact(value: string): string { return value.replace(credentialValue, '[REDACTED]'); }

function safeInput(value: UIEventInput): UIEventInput {
  const fields: Record<string, string | number | boolean | null> = {};
  Object.entries(value.fields ?? {}).slice(0, 16).forEach(([key, item]) => {
    if (sensitive.test(key)) return;
    fields[key.slice(0, 64)] = typeof item === 'string' ? redact(item.slice(0, 256) + (item.length > 256 ? '…[truncated]' : '')) : item;
  });
  return { ...value, event: value.event.slice(0, 64), ...(value.cause === undefined ? {} : { cause: redact(value.cause.slice(0, 512)) }),
    ...(value.operation_id === undefined ? {} : { operation_id: value.operation_id.slice(0, 128) }),
    ...(value.conversation_id === undefined ? {} : { conversation_id: value.conversation_id.slice(0, 128) }),
    fields };
}

function identity(event: UIEventInput): string {
  return JSON.stringify([event.level, event.event, event.cause ?? '', event.surface ?? '', event.operation_id ?? '', event.conversation_id ?? '', event.fields ?? {}]);
}

/**
 * WARN/ERROR records wait here, the same record within 5 s counted as a repeat. The outbox holds at most OUTBOX_MAX
 * distinct records: past that a new record is dropped and counted, and as soon as there is room again one WARN
 * (ui.events_dropped, with the count) is queued, by the next flush or ahead of the next record, whichever comes first,
 * so the queue never grows without bound and a drop is reported even if nothing else arrives.
 */
export const OUTBOX_MAX = 256;
let droppedEvents = 0;
function queueDropNote(now: number, room: number): void {
  if (droppedEvents === 0 || outbox.length > OUTBOX_MAX - room) return;
  const note = safeInput({ level: 'warn', event: 'ui.events_dropped', cause: 'ui_event_outbox_full', fields: { dropped: droppedEvents, outbox_max: OUTBOX_MAX } });
  outbox.push({ input: note, key: identity(note), last: now, repeats: 1 }); droppedEvents = 0;
}
function enqueue(input: UIEventInput): void {
  const now = Date.now();
  const key = identity(input);
  const previous = [...outbox].reverse().find((item) => item.key === key && now - item.last <= 5000);
  if (previous) { previous.repeats += 1; previous.last = now; }
  else if (outbox.length >= OUTBOX_MAX) droppedEvents += 1;
  else {
    queueDropNote(now, 2);
    outbox.push({ input, key, last: now, repeats: 1 });
  }
  void flush();
}

function schedule(delay: number): void {
  if (timer !== undefined || owners.size === 0) return;
  timer = setTimeout(() => { timer = undefined; void flush(); }, delay);
}

async function flush(): Promise<void> {
  // A drop is reported once the outbox has room for the note, without waiting for another record.
  queueDropNote(Date.now(), 1);
  const send = activeSender;
  if (flushing || send === undefined || owners.size === 0 || outbox.length === 0) return;
  const item = outbox[0];
  // Only the captured count is acknowledged; reports arriving during the send
  // remain queued on this same item for the next flush.
  const sentRepeats = item.repeats;
  flushing = true;
  try {
    await send({ ...item.input, ...(sentRepeats > 1 ? { fields: { ...item.input.fields, repeat: sentRepeats } } : {}) });
    if (outbox[0] === item) {
      item.repeats -= sentRepeats;
      if (item.repeats === 0) outbox.shift();
    }
    retry = 250;
    schedule(0);
  } catch {
    if (item.input.level === 'warn' || item.input.level === 'error') {
      retry = Math.min(MAX_RETRY, retry * 2);
      schedule(retry);
    } else {
      outbox.shift();
      schedule(0);
    }
  } finally {
    flushing = false;
  }
}

export function createUIEventReporter(send: SendEvent): { report(event: UIEventInput): void; dispose(): void } {
  const owner = Symbol('ui-event-reporter');
  owners.add(owner);
  activeSender = send;
  void flush();
  let disposed = false;
  return {
    report(raw: UIEventInput): void {
      if (disposed) return;
      const input = safeInput(raw);
      const level = input.level as DiagnosticLevel;
      recordDiagnosticMetadata(input.event, { ...(input.fields ?? {}), ...(input.cause ? { cause: input.cause } : {}), ...(input.surface ? { surface: input.surface } : {}) }, level);
      if (input.level === 'debug' || input.level === 'info') {
        void send(input).catch(() => undefined);
        return;
      }
      enqueue(input);
    },
    dispose(): void {
      if (disposed) return;
      disposed = true;
      owners.delete(owner);
      if (owners.size === 0) {
        activeSender = undefined;
        if (timer !== undefined) clearTimeout(timer);
        timer = undefined;
      }
    },
  };
}

/** Send a bounded UI observation through the currently active host reporter.
 * WARN/ERROR wait in the outbox until a reporter is active; DEBUG/INFO without one are kept only in the ring. */
export function reportActiveUIEvent(raw: UIEventInput): void {
  const send = activeSender;
  const input = safeInput(raw);
  const level = input.level as DiagnosticLevel;
  recordDiagnosticMetadata(input.event, { ...(input.fields ?? {}), ...(input.cause ? { cause: input.cause } : {}), ...(input.surface ? { surface: input.surface } : {}) }, level);
  if (input.level === 'debug' || input.level === 'info') {
    if (send !== undefined && owners.size > 0) void send(input).catch(() => undefined);
    return;
  }
  enqueue(input);
}

/** Send an event whose acknowledged result controls durable caller state. */
export function sendActiveUIEvent(raw: UIEventInput): Promise<unknown> {
  const send = activeSender;
  if (send === undefined || owners.size === 0) return Promise.reject(new Error('UI event bridge is unavailable.'));
  const input = safeInput(raw);
  recordDiagnosticMetadata(input.event, { ...(input.fields ?? {}), ...(input.cause ? { cause: input.cause } : {}), ...(input.surface ? { surface: input.surface } : {}) }, input.level as DiagnosticLevel);
  return send(input);
}

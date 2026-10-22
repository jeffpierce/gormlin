/**
 * Small process-local diagnostic metadata ring. Entries are deliberately
 * scalar-only so operational receipts cannot accidentally retain transcript,
 * page, or tool bodies.
 */
export type DiagnosticScalar = string | number | boolean | null;
export type DiagnosticFields = Readonly<Record<string, DiagnosticScalar>>;
export type DiagnosticLevel = 'debug' | 'info' | 'warn' | 'error';

export interface DiagnosticMetadataEntry {
  readonly id: number;
  readonly time: string;
  readonly kind: string;
  readonly level: DiagnosticLevel;
  readonly fields: DiagnosticFields;
}

const MAX_ENTRIES = 100;
let nextId = 1;
let entries: readonly DiagnosticMetadataEntry[] = [];
const listeners = new Set<() => void>();

function isScalar(value: unknown): value is DiagnosticScalar {
  return value === null || typeof value === 'string' || typeof value === 'number' || typeof value === 'boolean';
}

export function recordDiagnosticMetadata(kind: string, fields: DiagnosticFields, level: DiagnosticLevel = 'info'): void {
  const safeFields: Record<string, DiagnosticScalar> = {};
  Object.entries(fields).forEach(([key, value]) => {
    if (isScalar(value)) safeFields[key] = value;
  });
  const entry: DiagnosticMetadataEntry = Object.freeze({
    id: nextId,
    time: new Date().toISOString(),
    kind,
    level,
    fields: Object.freeze(safeFields),
  });
  nextId += 1;
  entries = [...entries, entry].slice(-MAX_ENTRIES);
  listeners.forEach((listener) => listener());
}

export function readDiagnosticMetadata(): readonly DiagnosticMetadataEntry[] {
  return entries;
}

export function subscribeDiagnosticMetadata(listener: () => void): () => void {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

import type { ReviewDiffLine } from '../bridge/generated/review.gen';

export type ReviewDiffRowKind = ReviewDiffLine['kind'];

/** One painted row of the unified diff, built from one retained hunk line. */
export interface ReviewDiffRow {
  readonly kind: ReviewDiffRowKind;
  /** The visible '+' or '-' glyph; a space on every other row so the column keeps its width. */
  readonly sign: string;
  readonly oldNumber: string;
  readonly newNumber: string;
  /** Text a screen reader skips (the raw '@@ … @@' range of a hunk header). */
  readonly marker: string;
  readonly text: string;
  /** Read before the text, so the kind of line never depends on colour. */
  readonly label: string;
}

const HUNK = /^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@ ?(.*)$/;

const range = (start: number, count: number): string =>
  count === 0 ? 'nothing' : count === 1 ? `line ${start}` : `lines ${start} to ${start + count - 1}`;

/** A hunk header reads as the two line ranges it covers; its function context stays readable text. */
function hunkRow(text: string): ReviewDiffRow {
  const match = HUNK.exec(text);
  if (!match) return { kind: 'hunk', sign: ' ', oldNumber: '', newNumber: '', marker: text, text: '', label: 'Section' };
  const oldCount = match[2] === undefined ? 1 : Number(match[2]);
  const newCount = match[4] === undefined ? 1 : Number(match[4]);
  const context = match[5] ?? '';
  const marker = context ? text.slice(0, text.length - context.length).trimEnd() : text;
  return { kind: 'hunk', sign: ' ', oldNumber: '', newNumber: '', marker, text: context ? ` ${context}` : '',
    label: `Section: before ${range(Number(match[1]), oldCount)}, after ${range(Number(match[3]), newCount)}` };
}

const numbered = (word: string, line: number | undefined, text: string): string =>
  `${word}${text === '' ? ' blank' : ''} line${line === undefined ? '' : ` ${line}`}`;

export function reviewDiffRow(line: ReviewDiffLine): ReviewDiffRow {
  const oldNumber = line.old_line === undefined ? '' : String(line.old_line);
  const newNumber = line.new_line === undefined ? '' : String(line.new_line);
  switch (line.kind) {
    case 'hunk': return hunkRow(line.text);
    case 'note': return { kind: 'note', sign: ' ', oldNumber: '', newNumber: '', marker: '', text: line.text, label: 'Note' };
    case 'added': return { kind: 'added', sign: '+', oldNumber, newNumber, marker: '', text: line.text, label: numbered('Added', line.new_line, line.text) };
    case 'removed': return { kind: 'removed', sign: '-', oldNumber, newNumber, marker: '', text: line.text, label: numbered('Removed', line.old_line, line.text) };
    default: return { kind: 'context', sign: ' ', oldNumber, newNumber, marker: '', text: line.text, label: numbered('Unchanged', line.new_line, line.text) };
  }
}

export const reviewDiffRows = (lines: readonly ReviewDiffLine[]): readonly ReviewDiffRow[] => lines.map(reviewDiffRow);

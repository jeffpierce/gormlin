import type { ReviewDiffLine } from '../../bridge/reviewWire';

export interface DiffSides {
  readonly original: string; readonly modified: string;
  /** Real file line number for each 1-based model line (hunks are concatenated, so these differ from the model index). */
  readonly originalNumbers: readonly (number | undefined)[]; readonly modifiedNumbers: readonly (number | undefined)[];
}

/** Rebuild the two sides of a retained hunk list; hunk and note rows carry no file text. */
export function diffSides(lines: readonly ReviewDiffLine[]): DiffSides {
  const original: string[] = [], modified: string[] = [], originalNumbers: (number | undefined)[] = [], modifiedNumbers: (number | undefined)[] = [];
  for (const line of lines) {
    if (line.kind === 'hunk' || line.kind === 'note') continue;
    if (line.kind !== 'added') { original.push(line.text); originalNumbers.push(line.old_line); }
    if (line.kind !== 'removed') { modified.push(line.text); modifiedNumbers.push(line.new_line); }
  }
  return { original: original.join('\n'), modified: modified.join('\n'), originalNumbers, modifiedNumbers };
}

/** Language id from the file name via the languages Monaco registered; plaintext when none claims it. */
export function languageFor(path: string, languages: readonly { id: string; extensions?: string[]; filenames?: string[] }[]): string {
  const name = path.slice(path.lastIndexOf('/') + 1).toLowerCase();
  const dot = name.lastIndexOf('.');
  const extension = dot > 0 ? name.slice(dot) : '';
  const match = languages.find((l) => l.filenames?.some((f) => f.toLowerCase() === name) || (extension && l.extensions?.some((e) => e.toLowerCase() === extension)));
  return match?.id ?? 'plaintext';
}

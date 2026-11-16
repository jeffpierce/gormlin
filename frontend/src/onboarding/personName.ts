/**
 * What the person asks their agents to call them: the same rule the host applies (internal/config/person_name.go).
 * The value is trimmed; empty means no name is set. Otherwise it is at most PERSON_NAME_MAX_CHARS code points of
 * letters in any script, their combining marks, spaces, apostrophes and hyphens, with at least one letter.
 */
export const PERSON_NAME_MAX_CHARS = 64;
const ALLOWED = /^[\p{L}\p{M} '’\-‐]+$/u;
const LETTER = /\p{L}/u;

export const normalizePersonName = (value: string): string => value.trim();

/** The plain sentence shown under the field when the value cannot be saved, or '' when it can. */
export function personNameProblem(value: string): string {
  const name = normalizePersonName(value);
  if (name === '') return '';
  if ([...name].length > PERSON_NAME_MAX_CHARS) return `Use ${PERSON_NAME_MAX_CHARS} characters or fewer.`;
  if (!ALLOWED.test(name)) return 'Use letters, spaces, apostrophes and hyphens only.';
  if (!LETTER.test(name)) return 'Include at least one letter.';
  return '';
}

import type { ComposerModelOption } from './useComposerModelOptions';

const maxVisiblePerRoute = 10;
const routeKey = (option: ComposerModelOption) => `${option.accountId}\u0000${option.routeId}`;

/** The catalog date is the release date (the project lead's ruling); an explicit release date wins when present. */
export function releaseDateOf(option: Pick<ComposerModelOption, 'releasedAt' | 'createdAt'>): string | undefined {
  return option.releasedAt || option.createdAt || undefined;
}

function chronology(option: ComposerModelOption): { timestamp: number } | undefined {
  for (const value of [option.releasedAt, option.createdAt]) {
    if (!value) continue;
    const parsed = Date.parse(value);
    if (Number.isFinite(parsed)) return { timestamp: parsed };
  }
  return undefined;
}

/** Why a route's rows are ordered as they are: dates, version groups, or both. */
export function sortBasis(rows: readonly ComposerModelOption[]): 'provider_date' | 'version_groups' | 'mixed' {
  const dated = rows.filter((row) => chronology(row)).length;
  return dated === rows.length ? 'provider_date' : dated === 0 ? 'version_groups' : 'mixed';
}

/** Numeric version groups in a model ID (gpt-6.1-sol -> [6, 1]); dates win when present. */
function versionOf(option: ComposerModelOption): number[] {
  return (option.modelId.match(/\d+/g) ?? []).slice(0, 4).map(Number);
}

function compareVersionsNewestFirst(a: ComposerModelOption, b: ComposerModelOption): number {
  const va = versionOf(a), vb = versionOf(b);
  for (let i = 0; i < Math.max(va.length, vb.length); i++) {
    const x = va[i] ?? 0, y = vb[i] ?? 0;
    if (x !== y) return y - x;
  }
  return 0;
}

function compareModels(a: ComposerModelOption, b: ComposerModelOption): number {
  const dateA = chronology(a), dateB = chronology(b);
  if (dateA && !dateB) return -1;
  if (!dateA && dateB) return 1;
  if (dateA && dateB && dateA.timestamp !== dateB.timestamp) return dateB.timestamp - dateA.timestamp;
  // Routes without provider dates (Codex app-server, Ollama) still list the
  // newest version first instead of falling back to plain alphabetical order.
  if (!dateA && !dateB) {
    const version = compareVersionsNewestFirst(a, b);
    if (version !== 0) return version;
  }
  const labelA = a.label.normalize('NFKC').toLowerCase(), labelB = b.label.normalize('NFKC').toLowerCase();
  const label = labelA < labelB ? -1 : labelA > labelB ? 1 : 0;
  if (label !== 0) return label;
  const modelA = a.modelId.normalize('NFKC').toLowerCase(), modelB = b.modelId.normalize('NFKC').toLowerCase();
  const model = modelA < modelB ? -1 : modelA > modelB ? 1 : 0;
  return model || (a.key < b.key ? -1 : a.key > b.key ? 1 : 0);
}

/** Sort every configured route by provider chronology, independent of API order. */
export function orderModelLines(options: readonly ComposerModelOption[]): readonly ComposerModelOption[] {
  const routes = new Map<string, ComposerModelOption[]>();
  for (const option of options) {
    const key = routeKey(option), rows = routes.get(key) ?? [];
    rows.push(option);
    routes.set(key, rows);
  }
  return Array.from(routes.values()).flatMap((rows) => [...rows].sort(compareModels));
}

/** The newest ten models per route are shortlisted; every other choice stays in More. */
export function currentModelLineKeys(options: readonly ComposerModelOption[]): ReadonlySet<string> {
  const routes = new Map<string, ComposerModelOption[]>();
  for (const option of options) {
    const key = routeKey(option), rows = routes.get(key) ?? [];
    rows.push(option);
    routes.set(key, rows);
  }
  const visible = new Set<string>();
  for (const rows of routes.values()) {
    for (const option of [...rows].sort(compareModels).slice(0, maxVisiblePerRoute)) visible.add(option.key);
  }
  return visible;
}

/** Keep a valid current selection visible when a refresh adds newer rows. */
export function splitModelChoices(options: readonly ComposerModelOption[], currentKeys: ReadonlySet<string>, selectedKey?: string) {
  return {
    primary: options.filter((option) => currentKeys.has(option.key) || option.key === selectedKey),
    older: options.filter((option) => !currentKeys.has(option.key) && option.key !== selectedKey),
  };
}

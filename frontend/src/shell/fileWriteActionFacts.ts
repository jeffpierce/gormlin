type WriteStatus = 'running' | 'done' | 'error' | 'unobserved';

export function describeFileWriteAction(path: string, rawResult: string | undefined, status: WriteStatus, written: boolean): string {
  const target = path === '' ? '' : ` ${path}`;
  if (rawResult?.includes('ERR-TOOL-TIER-DENIED')) return `Write refused${path ? `: ${path}` : ''}`;
  if (status === 'error') return `Write failed${path ? `: ${path}` : ''}`;
  if (written) return `Wrote${target}`;
  if (status === 'running') return `Writing${target}`;
  return `Write request${path ? `: ${path}` : ''}`;
}

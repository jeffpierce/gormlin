type Obj = Record<string, unknown>;
const obj = (v: unknown): Obj | null => typeof v === 'object' && v !== null && !Array.isArray(v) ? v as Obj : null;
const clean = (v: unknown): string => typeof v === 'string' ? v.trim().replace(/\s+/g, ' ') : '';
const number = (o: Obj | null, ...keys: string[]): number | null => {
  for (const k of keys) if (typeof o?.[k] === 'number' && Number.isFinite(o[k])) return o[k] as number;
  return null;
};
const countLabel = (n: number, noun: string): string => `${n} ${noun}${n === 1 ? '' : 's'}`;

/** Summaries use only fields present in the family result; source data stays in details. */
export function describePalaceResult(area: string, action: string, raw: string | undefined): string {
  if (!raw || raw.length > 128_000) return '';
  let root: Obj | null = null;
  try { root = obj(JSON.parse(raw)); } catch { return ''; }
  if (!root) return '';
  const payload = obj(root[area]) ?? root;
  const receipt = obj(payload.receipt) ?? obj(payload.memory) ?? payload;
  const page = obj(payload.page) ?? payload;
  const values = (...keys: string[]) => keys.map((k) => page[k]).filter((v) => Array.isArray(v)).map((v) => (v as unknown[]).length)[0];
  const count = (keys: string[], totalKeys: string[] = ['total', 'count']): string => {
    const n = number(page, ...totalKeys) ?? (typeof values(...keys) === 'number' ? values(...keys) as number : null);
    return n === null ? '' : countLabel(n, 'result');
  };
  const state = clean(receipt.state ?? receipt.status ?? receipt.outcome ?? payload.state ?? payload.status);
  const db = clean(payload.database ?? receipt.database ?? page.database);
  const target = db ? ` · ${db}` : '';
  const id = number(obj(receipt.memory), 'id') ?? number(receipt, 'memory_id', 'id');
  if (area === 'memory') {
    if (action === 'save' && id !== null) return `${receipt.replayed === true ? 'Saved result recovered' : 'Saved'} memory #${id}${target}`;
    if (action === 'delete' && id !== null) return `Deleted memory #${id}${target}`;
    if (action === 'get' && obj(receipt.memory)) return `Opened memory${id === null ? '' : ` #${id}`}${target}`;
    const n = count(['memories', 'items']); if (n) return `${n} returned${target}`;
  }
  if (area === 'crosslink') {
    if (action === 'link' || action === 'unlink') return state ? `Crosslink ${state}${target}` : `Crosslink ${action} receipt returned${target}`;
    const n = count(['rows', 'links']);
    if (n) return `${n} crosslinks returned${target}${number(page, 'total') !== null ? ` · total ${number(page, 'total')}` : ''}`;
  }
  if (area === 'citations') {
    const reply = obj(payload.citations) ?? payload;
    const key = action === 'backlinks' ? 'backlinks' : action === 'drift' ? 'drift' : 'forward';
    const postings = reply[key];
    const n = Array.isArray(postings) ? postings.length : number(reply, 'visible_total', 'postings');
    if (n !== null && n !== undefined) return `${countLabel(n, action === 'drift' ? 'drift record' : 'citation')} returned${target}`;
    if (reply.stats && typeof reply.stats === 'object') return `Citation statistics returned${target}`;
  }
  if (area === 'recall') {
    const n = count(['items', 'memories']);
    const evidence = Array.isArray(payload.candidate_evidence) ? payload.candidate_evidence.length : null;
    if (n || evidence !== null) return `${n || '0 results'}${evidence === null ? '' : ` · ${countLabel(evidence, 'evidence item')}`}${target}`;
  }
  if (area === 'graph') {
    const context = obj(payload.context); const expanded = obj(payload.expand);
    if (action === 'context' && context) {
      const nodes = Array.isArray(context.nodes) ? context.nodes.length : null;
      const edges = Array.isArray(context.edges) ? context.edges.length : null;
      return `Graph context returned${nodes === null ? '' : ` · ${countLabel(nodes, 'node')}`}${edges === null ? '' : ` · ${countLabel(edges, 'edge')}`}${target}`;
    }
    if (action === 'expand' && expanded && Array.isArray(expanded.paths)) return `${countLabel(expanded.paths.length, 'path')} expanded${target}`;
    const n = count(['edges', 'nodes', 'paths']);
    if (action === 'link' || action === 'unlink') return state ? `Graph edge ${state}${target}` : `Graph ${action} receipt returned${target}`;
    if (n) return `${n} graph ${action === 'expand' ? 'paths' : 'items'} returned${target}`;
  }
  if (area === 'index') {
    const run = obj(payload.run) ?? obj(payload.status) ?? obj(payload.coverage) ?? payload;
    const actualRun = obj(run.run) ?? run;
    const runState = clean(actualRun.state ?? actualRun.status ?? actualRun.outcome);
    const issues = number(actualRun, 'issue_total') ?? (Array.isArray(actualRun.issues) ? actualRun.issues.length : null);
    const succeeded = number(actualRun, 'succeeded'); const failed = number(actualRun, 'failed'); const total = number(actualRun, 'total');
    if (runState || succeeded !== null || failed !== null || issues !== null) return `${runState ? `Index ${runState}` : 'Index state returned'}${succeeded === null ? '' : ` · ${succeeded} succeeded`}${failed === null ? '' : ` · ${failed} failed`}${total === null ? '' : ` of ${total}`}${issues === null ? '' : ` · ${countLabel(issues, 'issue')}`}${target}`;
    const embedded = number(run, 'embedded'); const memories = number(run, 'memories'); const coverageState = clean(run.state);
    if (embedded !== null || memories !== null) return `Index coverage${coverageState ? ` ${coverageState}` : ''}${embedded === null ? '' : ` · ${embedded} embedded`}${memories === null ? '' : ` of ${memories} memories`}${target}`;
  }
  if (area === 'semantic' || area === 'similarity') {
    const n = count(['hits', 'neighbors', 'records']);
    if (action === 'embed' && state) return `Embedding ${state}${target}`;
    if (n) return `${n} ${area === 'semantic' ? 'matches' : 'neighbors'} returned${target}`;
  }
  if (area === 'bootstrap') {
    const bootstrap = obj(payload.bootstrap) ?? payload;
    const groups = ['roles', 'recent', 'sessions', 'project', 'shared', 'about'];
    const n = groups.reduce((sum, key) => sum + (Array.isArray(bootstrap[key]) ? (bootstrap[key] as unknown[]).length : 0), 0);
    if (n || typeof bootstrap.complete === 'boolean') return `Bootstrap ${bootstrap.complete === true ? 'completed' : bootstrap.complete === false ? 'returned incomplete' : 'returned'} · ${countLabel(n, 'context item')}${target}`;
    const statusText = clean(bootstrap.status ?? bootstrap.outcome);
    if (statusText) return `Bootstrap ${statusText}${target}`;
  }
  if (area === 'backup') {
    const list = obj(payload.list); const verify = obj(payload.verify);
    const backupReceipt = obj(payload.receipt) ?? payload;
    const n = Array.isArray(list?.sets) ? list.sets.length : null;
    if (action === 'verify' && typeof verify?.ok === 'boolean') return `Backup verification ${verify.ok ? 'passed' : 'failed'}${clean(verify.cause) ? ` · ${clean(verify.cause)}` : ''}${target}`;
    if (action === 'list' && n !== null) return `${countLabel(n, 'backup set')} returned${target}`;
    if (typeof backupReceipt.verify_ok === 'boolean') return `Backup ${clean(backupReceipt.action) || action} ${backupReceipt.verify_ok ? 'verified' : 'completed; verification failed'}${target}`;
    if (clean(backupReceipt.action)) return `Backup ${clean(backupReceipt.action)} recorded${target}`;
    if (state) return `Backup ${state}${target}`;
    if (n) return `${n} backup records returned${target}`;
    const bytes = number(receipt, 'bytes', 'byte_count'); if (bytes !== null) return `Backup recorded · ${bytes} bytes${target}`;
  }
  if (area === 'maintenance') {
    const audit = obj(payload.audit);
    const findings = number(audit, 'finding_count', 'findings_count') ?? (Array.isArray(audit?.authority_findings) ? audit.authority_findings.length : null);
    if (action === 'audit' && findings !== null) return `Maintenance audit returned ${countLabel(findings, 'finding')}${target}`;
    if (state) return `Maintenance ${state}${target}`;
  }
  const genericCount = count(['items', 'results', 'rows', 'hits', 'memories', 'citations', 'entries', 'paths', 'edges', 'records']);
  if (genericCount) return `${genericCount} returned${target}`;
  if (state) return `${state}${target}`;
  return '';
}

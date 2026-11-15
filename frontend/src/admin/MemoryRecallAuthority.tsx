// Authority bundles are untrusted wire data. Render only recognized facts;
// React escapes their text and malformed or missing values remain unknown.
const object = (value: unknown): Record<string, unknown> | null =>
  value !== null && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : null;
const list = (value: unknown): unknown[] => Array.isArray(value) ? value : [];
const text = (value: unknown): string => typeof value === 'string' && value ? value : 'unknown';
const node = (value: unknown): string => {
  const ref = object(value);
  return ref ? `${text(ref.namespace)} / ${text(ref.kind)} / ${text(ref.stable_id)}` : 'unknown memory';
};

function branches(value: unknown, label: string) {
  const rows = list(value);
  if (!rows.length) return null;
  return <div><strong>{label}</strong>{rows.map((value, index) => {
    const branch = object(value);
    return <ol key={index}>{list(branch?.hops).map((value, hopIndex) => {
      const hop = object(value), claim = object(hop?.claim), provenance = object(claim?.provenance);
      const evidence = list(claim?.evidence).filter((entry): entry is string => typeof entry === 'string');
      return <li key={hopIndex}>{node(hop?.from)} → {node(hop?.to)} ({text(hop?.direction)}).
        {' '}Claim: {node(claim?.from)} {text(claim?.relation_type)} {node(claim?.to)}; by {text(provenance?.actor)} ({text(provenance?.source)}), recorded {text(provenance?.created_at)}
        {typeof claim?.confidence === 'number' && <>; confidence {claim.confidence}</>}
        {claim?.clamped === true && typeof claim.stored_strength === 'number' && <>; original stored strength {claim.stored_strength} (clamped)</>}
        {evidence.length > 0 && <>; evidence: {evidence.join(', ')}</>}.</li>;
    })}</ol>;
  })}</div>;
}

export function MemoryRecallAuthority({ value }: { readonly value: unknown }) {
  const authority = object(value);
  if (!authority) return null;
  const lineage = object(authority.lineage), heads = list(authority.heads), amendments = list(authority.amendments);
  const conflicts = list(authority.conflicts), receipts = list(authority.receipts);
  return <details className="memoryRecall__authority"><summary>Authority evidence</summary>
    <div>View: {text(authority.intent)}.</div>
    {heads.length > 0 && <div>Current heads: {heads.map(node).join('; ')}.</div>}
    {amendments.length > 0 && <div>Amendments: {amendments.map(node).join('; ')}.</div>}
    {conflicts.length > 0 && <div>Contradictions: {conflicts.map((value) => list(object(value)?.sides).map(node).join(' ↔ ')).join('; ')}.</div>}
    {lineage && <div>Lineage for {node(lineage.origin)}{branches(lineage.predecessors, 'Predecessors')}{branches(lineage.successors, 'Successors')}</div>}
    {receipts.length > 0 && <ul>{receipts.map((value, index) => {
      const receipt = object(value);
      return <li key={index}>{text(receipt?.action)}: {text(receipt?.decision)} — {text(receipt?.reason)}</li>;
    })}</ul>}
  </details>;
}

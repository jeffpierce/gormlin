import { useState } from 'react';

interface Props {
  readonly hosts: readonly string[];
  readonly disabled: boolean;
  readonly onSave: (hosts: readonly string[]) => void;
}

const hostsOf = (text: string): readonly string[] => text.split(/\r?\n/).map((line) => line.trim()).filter((line) => line !== '');

/** Edits one allowlist row's hosts in place; a host is a bare name or address, or host:port. */
export function SecurityAllowlist({ hosts, disabled, onSave }: Props) {
  const [text, setText] = useState(hosts.join('\n'));
  const [problem, setProblem] = useState<string | null>(null);
  const save = () => {
    const next = hostsOf(text);
    const bad = next.find((host) => /[\/\s]/.test(host));
    if (next.length === 0) { setProblem('An allowlist needs at least one host; remove the row to stop filtering.'); return; }
    if (bad !== undefined) { setProblem(`${bad} must be a bare host or host:port.`); return; }
    setProblem(null); onSave(next);
  };
  const changed = hostsOf(text).join('\n') !== hosts.join('\n');
  return <div className="securityPanel__allowlist">
    <label className="adminRuntime__field">Allowed hosts, one per line<textarea rows={Math.max(2, Math.min(8, hosts.length + 1))} disabled={disabled} value={text} onChange={(event) => setText(event.target.value)} /></label>
    <button type="button" disabled={disabled || !changed} onClick={save}>Save hosts</button>
    {problem && <p role="alert" className="adminRuntime__status">{problem}</p>}
  </div>;
}

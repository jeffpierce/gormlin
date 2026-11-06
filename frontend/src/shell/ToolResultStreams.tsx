import './ToolResultStreams.css';

/** A command-style result carries its terminal output as stdout and stderr strings inside the structured data. */
function streamsOf(text: string): { readonly stdout: string; readonly stderr: string } | null {
  try {
    const parsed: unknown = JSON.parse(text);
    if (typeof parsed !== 'object' || parsed === null || Array.isArray(parsed)) return null;
    const row = parsed as Record<string, unknown>;
    const stdout = typeof row.stdout === 'string' ? row.stdout : '';
    const stderr = typeof row.stderr === 'string' ? row.stderr : '';
    return stdout === '' && stderr === '' ? null : { stdout, stderr };
  } catch { return null; }
}

/** The structured data with its real line breaks and indentation, so \n inside strings is not the only way to read output. */
export function prettyJSON(text: string): string {
  try { return JSON.stringify(JSON.parse(text), null, 2); } catch { return text; }
}

/** Terminal output as readable text, each stream labelled and scrolling on its own. Renders nothing for other results. */
export function ToolResultStreams({ text }: { readonly text: string }) {
  const streams = streamsOf(text);
  if (streams === null) return null;
  return <div className="toolResultStreams">
    {streams.stdout !== '' && <section><h4>Output</h4><pre tabIndex={0} aria-label="Command output">{streams.stdout}</pre></section>}
    {streams.stderr !== '' && <section><h4>Error output</h4><pre tabIndex={0} aria-label="Command error output">{streams.stderr}</pre></section>}
  </div>;
}

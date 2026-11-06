import './toolRegistry.css';

/** The first sentence of a tool description and whatever follows it. Descriptions are long prose; the list shows the lead and folds the rest. */
export function splitDescription(text: string): { readonly lead: string; readonly rest: string } {
  const trimmed = text.trim();
  const match = /^[\s\S]*?[.!?](?=\s|$)/.exec(trimmed);
  const lead = match ? match[0] : trimmed;
  return { lead, rest: trimmed.slice(lead.length).trim() };
}

export function ToolRegistryList({ tools }: { readonly tools: readonly { readonly name: string; readonly description?: string }[] }) {
  return <ul className="toolRegistry">{tools.map((tool) => {
    const { lead, rest } = splitDescription(tool.description || 'No description supplied.');
    return <li key={tool.name} className="toolRegistry__tool">
      <strong>{tool.name}</strong>
      <div className="toolRegistry__text">
        <p>{lead}</p>
        {rest !== '' && <details><summary>More</summary><p className="toolRegistry__rest">{rest}</p></details>}
      </div>
    </li>;
  })}</ul>;
}

const known: Readonly<Record<string, string>> = { anthropic: 'Anthropic', openai: 'OpenAI', gemini: 'Google Gemini', google: 'Google', ollama: 'Ollama', mistralai: 'Mistral AI', 'meta-llama': 'Meta', thinkingmachines: 'Thinking Machines', inclusionai: 'inclusionAI' };

/** A vendor's display name. The host's label can be its raw id (VENDOR-ANTHROPIC); show the vendor's own name instead. */
export function vendorName(label: string | undefined, fallback: string): string {
  if (!label) return fallback;
  const bare = label.replace(/^vendor[-_]/i, '');
  const key = bare.toLowerCase();
  if (known[key]) return known[key];
  if (bare === label && label !== label.toUpperCase()) return label;
  return bare.split(/[-_\s]+/).map((word) => word.charAt(0).toUpperCase() + word.slice(1).toLowerCase()).join(' ');
}

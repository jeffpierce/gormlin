const known: Readonly<Record<string, string>> = { anthropic: 'Anthropic', openai: 'OpenAI', gemini: 'Google Gemini', google: 'Google', ollama: 'Ollama' };

/** A vendor's display name. The host's label can be its raw id (VENDOR-ANTHROPIC); show the vendor's own name instead. */
export function vendorName(label: string | undefined, fallback: string): string {
  if (!label) return fallback;
  const bare = label.replace(/^vendor[-_]/i, '');
  if (bare === label && label !== label.toUpperCase()) return label;
  const key = bare.toLowerCase();
  return known[key] ?? bare.split(/[-_\s]+/).map((word) => word.charAt(0).toUpperCase() + word.slice(1).toLowerCase()).join(' ');
}

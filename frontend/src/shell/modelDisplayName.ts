/**
 * The name an operator reads for a model id. The host's turn record carries only the vendor id, so this
 * reads the one family whose id is a plain spelling of its name (claude-haiku-5-5 -> Claude Haiku 5.5);
 * any other id is shown exactly as recorded rather than guessed at.
 */
export function modelDisplayName(modelId: string): string {
  const match = /^claude-(opus|sonnet|haiku|fable)-(\d+)(?:-(\d{1,2}))?$/i.exec(modelId.trim());
  if (!match) return modelId;
  const family = match[1][0].toUpperCase() + match[1].slice(1).toLowerCase();
  return `Claude ${family} ${match[2]}${match[3] !== undefined ? `.${match[3]}` : ''}`;
}

/** The host's route label ("Auto -> claude-haiku-5-5, low") in words and a real arrow: "Auto → Claude Haiku 5.5 · low effort". */
export function routeChoiceText(message: string): string {
  const match = /^(.+?) -> (\S+), (.+)$/.exec(message);
  if (!match) return message;
  const effort = /\beffort\b/i.test(match[3]) ? match[3] : `${match[3]} effort`;
  return `${match[1]} → ${modelDisplayName(match[2])} · ${effort}`;
}

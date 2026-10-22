interface Props {
  readonly historical: boolean;
  readonly busy: boolean;
  readonly saving: boolean;
  readonly sourceLoaded: boolean;
  readonly dirty: boolean;
  readonly pending: boolean;
}

export function AgentDefinitionSubmit({ historical, busy, saving, sourceLoaded, dirty, pending }: Props) {
  if (historical) return null;
  return <button type="submit" disabled={busy || saving}>
    {pending ? 'Check save status' : sourceLoaded && !dirty ? 'Elect this version' : 'Save in Palace and elect'}
  </button>;
}

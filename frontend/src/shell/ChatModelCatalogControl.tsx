import './ChatModelCatalogControl.css';

export function ChatModelCatalogControl({ refresh, busy, error, revision, setup }: {
  readonly refresh: () => Promise<unknown>; readonly busy: boolean; readonly error: string | null; readonly revision: number | null;
  readonly setup?: { readonly noBindings: boolean; readonly needsSelection: boolean; readonly openAdmin: () => void };
}) {
  const catalogStatus = busy
    ? revision !== null ? `Reading active models… Last observed configuration ${revision}.` : 'Reading active models…'
    : revision !== null ? `Catalog observed at configuration ${revision}.` : setup === undefined ? 'Waiting for the host model list.' : 'Provider models are read when Chat opens and when a provider account or route changes; use Refresh chat models to read them now.';
  const stateWord = busy ? 'checking' : error ? 'attention' : revision === null ? 'not checked' : 'observed';
  return <details className="chatModelCatalog">
    <summary className="target-size"><span>Model catalog</span><span className="chatModelCatalog__state" role="status">{stateWord}</span></summary>
    <div className="chatModelCatalog__body">
      {setup?.noBindings && <p role="status">No models are listed for Chat. <button type="button" onClick={setup.openAdmin}>Set up a provider in Admin</button></p>}
      {setup?.needsSelection && !setup.noBindings && <p role="status">Choose a model below before sending. Adding a provider does not select a model for this conversation.</p>}
      <div className="chatModelCatalog__actions"><button type="button" disabled={busy} onClick={() => { void refresh().catch(() => undefined); }}>Refresh chat models</button><span role="status">{catalogStatus}</span></div>
      {error && <p role="alert">{error} The earlier catalog is retained. Nothing reads it again on its own: press Refresh chat models, or change a provider account or route, to read it again.</p>}
    </div>
  </details>;
}

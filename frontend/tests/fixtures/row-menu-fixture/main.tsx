// The application's own token entry point and component stylesheets, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import { StrictMode, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { BoardSurface } from '../../../src/control-plane/BoardSurface';
import { DAGJobsSurface } from '../../../src/control-plane/DAGJobsSurface';
import { JobsPanel } from '../../../src/jobs/JobsPanel';
import { Announcer } from '../../../src/shell/Announcer';
import { ShellClipboardEffect } from '../../../src/shell/ShellClipboardEffect';
import { installShellContextMenuSurface } from '../../../src/shell/contextMenuSurface';
import { createUIEventReporter } from '../../../src/diagnostic/uiEvent';
import { createFakeClient, fakeArtifacts, fakeDismissal, fakeTaskActions, useFakePlane, OPERATIONS, type Log } from './fakeHost';
import { HOLDS } from './fakeData';
import './row-menu-fixture.css';

type Stage = 'board' | 'jobs' | 'commands';
const STAGES: readonly (readonly [Stage, string])[] = [['board', 'Board'], ['jobs', 'Jobs'], ['commands', 'Command jobs (Admin)']];

/**
 * The real Board, Jobs and command-job views over a host in memory. Right-click a row, or focus a control in it
 * and press Shift+F10 or the context-menu key. The log lists what the app reports (row_menu.opened / chosen), which
 * handler each chosen item called, what the host received, and what the shell's content menu was asked for.
 */
function RowMenuFixture() {
  const [lines, setLines] = useState<readonly string[]>([]);
  const log = useCallback<Log>((who, text) => setLines((current) => [`${new Date().toLocaleTimeString()}  ${who.padEnd(12)} ${text}`, ...current].slice(0, 60)), []);
  const [stage, setStage] = useState<Stage>('board');
  const [narrow, setNarrow] = useState(false);
  const [openFails, setOpenFails] = useState(false);
  const [copyFails, setCopyFails] = useState(false);
  const failures = useRef({ openFails, copyFails });
  failures.current = { openFails, copyFails };
  const host = useMemo(() => createFakeClient(log), [log]);
  const plane = useFakePlane(log);
  const taskActions = useMemo(() => fakeTaskActions(log), [log]);
  const dismissal = useMemo(() => fakeDismissal(log), [log]);
  const artifacts = useMemo(() => fakeArtifacts(log), [log]);

  useEffect(() => {
    // The app's UI-event receipts, as the host would receive them.
    const reporter = createUIEventReporter(async (event) => { log('app', `${event.level} ${event.event} ${JSON.stringify(event.fields ?? {})}`); return { accepted: true }; });
    // The shell's content menu; the engine's native menu is not in a plain browser, so its request is logged instead.
    let asked: readonly string[] = [];
    window.__gormlinNativeMenuSurface = (_token, labels) => { asked = labels; };
    const removeSurface = installShellContextMenuSurface();
    const after = (event: MouseEvent) => log('content-menu', event.defaultPrevented ? 'a row menu took this right-click; the engine menu stays shut'
      : `the engine menu opens with the app's items: [${asked.join(', ') || 'none'}]`);
    window.addEventListener('contextmenu', after);
    // The fixture's clipboard: it records what a Copy item wrote, or refuses as a browser can.
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (text: string) => {
      if (failures.current.copyFails) throw new DOMException('Write permission denied.', 'NotAllowedError');
      log('handler', `clipboard written: ${text}`);
    } } });
    return () => { reporter.dispose(); removeSurface(); window.removeEventListener('contextmenu', after); };
  }, [log]);

  const onOpenConversation = useCallback(async (id: string) => {
    log('handler', `onOpenConversation(${id})`);
    if (failures.current.openFails) throw new Error('The conversation is not loaded in this fixture.');
  }, [log]);
  const rulings = { observedHolds: HOLDS, asOf: null, holds: HOLDS, count: HOLDS.length, observed: true, pageBound: false, loading: false, stale: false, onRule: () => log('handler', 'ruling banner onRule()') };

  return <div className="rowMenuFixture">
    <Announcer />
    <header className="rowMenuFixture__bar">
      <strong>Row menus</strong>
      <div role="tablist" aria-label="Stage">{STAGES.map(([id, label]) => <button key={id} type="button" role="tab" aria-selected={stage === id} onClick={() => setStage(id)}>{label}</button>)}</div>
      <label><input type="checkbox" checked={narrow} onChange={(event) => setNarrow(event.target.checked)} /> Narrow shell</label>
      <label><input type="checkbox" checked={openFails} onChange={(event) => setOpenFails(event.target.checked)} /> Opening a conversation fails</label>
      <label><input type="checkbox" checked={copyFails} onChange={(event) => setCopyFails(event.target.checked)} /> The clipboard refuses</label>
      <button type="button" onClick={() => setLines([])}>Clear log</button>
    </header>
    <ShellClipboardEffect client={host.client} />
    <main className={`rowMenuFixture__body${narrow ? ' rowMenuFixture__body--narrow' : ''}`}>
      <section className="rowMenuFixture__stage" aria-label="Stage content">
        {stage === 'board' && <div className="rowMenuFixture__board"><BoardSurface active plane={plane} client={host.client} onOpenConversation={onOpenConversation}
          onOpenJobs={() => { log('handler', 'onOpenJobs()'); setStage('jobs'); }} dismissal={dismissal} taskActions={taskActions} rulingBannerState={rulings}
          waitingCount={3} operations={OPERATIONS} catalog={[]} /></div>}
        {stage === 'jobs' && <DAGJobsSurface plane={plane} client={host.client} taskActions={taskActions} artifacts={artifacts} onOpenConversation={onOpenConversation}
          onOpenBoard={() => { log('handler', 'onOpenBoard()'); setStage('board'); }} />}
        {stage === 'commands' && <JobsPanel client={host.client} />}
      </section>
      <aside className="rowMenuFixture__log" aria-label="Log">
        <h2>What the app would report, and which handler ran</h2>
        <ol>{lines.map((line, index) => <li key={`${index}:${line}`}>{line}</li>)}</ol>
        <p className="rowMenuFixture__unserved">Reads this fixture leaves pending: {host.unserved().join(', ') || 'none yet'}</p>
      </aside>
    </main>
  </div>;
}

createRoot(document.getElementById('root')!).render(<StrictMode><RowMenuFixture /></StrictMode>);

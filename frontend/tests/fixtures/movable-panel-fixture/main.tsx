// The application's own token entry point and the Goals panel's stylesheet, so the page paints what the app paints.
import '../../../src/tokens/index.css';
import '../../../src/goals/GoalsPanel.css';
import { StrictMode, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { useMovablePanel } from '../../../src/primitives/drag/useMovablePanel';

/** The Goals panel's frame and header over placeholder content: drag the header, press Move, or use the arrow keys on Move. */
function Fixture() {
  const panel = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(true);
  const movable = useMovablePanel(panel, 'gormlin.goals.panel.position', open);
  return <div style={{ padding: 16 }}>
    <p><strong>Movable Goals panel</strong> <button type="button" onClick={() => setOpen((value) => !value)}>{open ? 'Close' : 'Open'} panel</button>{' '}
      <span id="where">{movable.moved ? 'moved' : 'anchored'}</span></p>
    {open && <div className="goals__scrimless" ref={panel} id="goals-panel" role="dialog" aria-label="Persistent goals" style={movable.style} data-moved={movable.moved || undefined}>
      <header className="goals__header goals__header--movable" {...movable.dragProps}><h2>Goals</h2>
        <button className="goals__button goals__move" type="button" aria-label="Move the Goals panel" onClick={movable.toOtherSide} {...movable.keyProps}>Move</button>
        <button className="goals__button" type="button" onClick={() => setOpen(false)}>Close</button></header>
      {Array.from({ length: 14 }, (_, index) => <p key={index}>Saved goal {index + 1}: a line of placeholder text long enough to wrap in the panel.</p>)}
    </div>}
  </div>;
}

createRoot(document.getElementById('root')!).render(<StrictMode><Fixture /></StrictMode>);

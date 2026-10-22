import type { Density, PanePosition } from './useShellState';
import '../primitives/target-size/target-size.css';
import './ShellLayoutControls.css';

export interface ShellLayoutControlsProps {
  readonly density: Density; readonly panePosition: PanePosition;
  readonly onDensity: (value: Density) => void; readonly onPanePosition: (value: PanePosition) => void;
}

export function ShellLayoutControls({ density, panePosition, onDensity, onPanePosition }: ShellLayoutControlsProps) {
  return <section className="generalPanel__section shellLayoutControls" aria-labelledby="general-layout-heading">
    <div className="generalPanel__sectionHead"><h3 id="general-layout-heading">Layout</h3></div>
    <div className="generalPanel__grid">
      <fieldset><legend>Density</legend><button type="button" className="target-size" aria-pressed={density === 'aaa'} onClick={() => onDensity('aaa')}>AAA</button><button type="button" className="target-size" aria-pressed={density === 'compact'} onClick={() => onDensity('compact')}>Compact</button></fieldset>
      <fieldset><legend>Chat position</legend><button type="button" className="target-size" aria-pressed={panePosition === 'left'} onClick={() => onPanePosition('left')}>Left</button><button type="button" className="target-size" aria-pressed={panePosition === 'right'} onClick={() => onPanePosition('right')}>Right</button></fieldset>
    </div>
  </section>;
}

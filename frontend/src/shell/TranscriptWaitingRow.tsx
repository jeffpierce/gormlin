import { ThinkingGlyph } from './ThinkingDisclosure';

export function TranscriptWaitingRow({ assistantLabel, modelName, parkId, onOpenPolicyPark, announce }: {
  readonly assistantLabel: string;
  readonly modelName: string;
  readonly parkId?: string;
  readonly onOpenPolicyPark?: (parkId: string) => void;
  readonly announce: boolean;
}) {
  const label = assistantLabel.startsWith('agent:') ? assistantLabel.split(':')[1] || assistantLabel : assistantLabel;
  return <article className="gormlinTranscript__message" data-role="assistant" aria-label={`${label} message`}>
    <div className="gormlinTranscript__heading"><span className="gormlinTranscript__roleLabel">{label}</span></div>
    <div className="gormlinTranscript__segments">
      <div className="toolCallRowGroup" data-row-kind="thinking">
        <div className="toolCallRow__toggle gormlinTranscript__waitingRow" aria-live="off">
          <span className="toolCallRow__status"><ThinkingGlyph pulse /></span>
          <span className="toolCallRow__name">thinking</span>
          <span className="toolCallRow__summary">{parkId ? 'Waiting for your ruling: a policy ceiling was reached.' : `Waiting for ${modelName}…`}</span>
          {parkId && onOpenPolicyPark && <button type="button" onClick={() => onOpenPolicyPark(parkId)}>Open the ruling</button>}
        </div>
        {announce && <span className="gormlinTranscript__waitingAnnouncement" role="status" aria-live="polite" aria-atomic="true">Sent. Waiting for reply.</span>}
      </div>
    </div>
  </article>;
}

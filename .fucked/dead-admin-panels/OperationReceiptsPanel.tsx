import type { ComposerBinding, ComposerOperation } from '../shell/composerTypes';
import type { RouteModelChoice } from '../shell/routeModelChoice';
import { operationStateLabel } from '../shell/composerOperationLabel';
import './OperationReceiptsPanel.css';

export interface OperationReceiptsPanelProps {
  readonly operations: readonly ComposerOperation[];
  readonly selectedBinding?: ComposerBinding;
  readonly selectedRouteModel?: RouteModelChoice | null;
  readonly conversationId?: string;
}

/**
 * Shows the shell's retained operation observations for the selected
 * conversation. These rows are a UI observation, not a complete durable
 * audit history and contain no timing, effect, or provider details.
 */
export function OperationReceiptsPanel({ operations, selectedBinding, selectedRouteModel, conversationId }: OperationReceiptsPanelProps) {
  return (
    <details className="operationReceipts">
      <summary className="operationReceipts__summary target-size">Receipts</summary>
      <div className="operationReceipts__body">
        <p className="operationReceipts__note">
          Retained UI operation observations for the selected conversation. This is not the full durable audit history. Some retained frames may use an operation identity when the original request identity was unavailable.
        </p>
        {conversationId !== undefined && conversationId !== '' ? (
          <p className="operationReceipts__scope">Conversation ID <code>{conversationId}</code></p>
        ) : (
          <p className="operationReceipts__scope">No conversation is selected.</p>
        )}

        <section className="operationReceipts__section" aria-labelledby="operationReceiptsOperations">
          <h2 id="operationReceiptsOperations">Operations</h2>
          {operations.length === 0 ? (
            <p className="operationReceipts__empty">No retained operation observations for this conversation.</p>
          ) : (
            <div className="operationReceipts__rows">
              {operations.map((operation) => <OperationRow key={operation.requestId} operation={operation} />)}
            </div>
          )}
        </section>

        <section className="operationReceipts__section" aria-labelledby="operationReceiptsBinding">
          <h2 id="operationReceiptsBinding">Current model route</h2>
          {selectedRouteModel ? <>
            <p className="operationReceipts__bindingSummary">Model <code>{selectedRouteModel.vendor_model_id}</code> · Mode <code>{selectedRouteModel.execution_mode}</code></p>
            <p className="operationReceipts__empty">Current selection; earlier operations may have used another model route.</p>
            <details className="operationReceipts__coordinates"><summary className="target-size">Show exact route coordinates</summary><dl>
              <div><dt>Account ID</dt><dd><code>{selectedRouteModel.account_id}</code></dd></div>
              <div><dt>Route ID</dt><dd><code>{selectedRouteModel.route_instance_id}</code></dd></div>
              <div><dt>Billing lane ID</dt><dd><code>{selectedRouteModel.billing_lane_id}</code></dd></div>
            </dl></details>
          </> : selectedBinding === undefined ? (
            <p className="operationReceipts__empty">No model route is selected.</p>
          ) : (
            <>
              <p className="operationReceipts__bindingSummary">
                Model <code>{selectedBinding.vendor_model_id ?? 'unavailable'}</code> · Mode <code>{selectedBinding.execution_mode}</code> · Account <code>{selectedBinding.account_id}</code>
              </p>
              <p className="operationReceipts__empty">Legacy binding selection; earlier operations may have used another route.</p>
              <details className="operationReceipts__coordinates">
                <summary className="target-size">Show exact binding coordinates</summary>
                <dl>
                  <div><dt>Account ID</dt><dd><code>{selectedBinding.account_id}</code></dd></div>
                  <div><dt>Route type</dt><dd><code>{selectedBinding.route_type_id}</code></dd></div>
                  <div><dt>Model binding ID</dt><dd><code>{selectedBinding.model_binding_id}</code></dd></div>
                </dl>
              </details>
            </>
          )}
        </section>
      </div>
    </details>
  );
}

function OperationRow({ operation }: { readonly operation: ComposerOperation }) {
  return (
    <div className="operationReceipts__row">
      <strong>{operation.label}</strong>
      <dl>
        <div><dt>State</dt><dd>{operationStateLabel(operation.state)}</dd></div>
        <div><dt>Request / observation ID</dt><dd><code>{operation.requestId}</code></dd></div>
        <div><dt>Accepted operation ID</dt><dd><code>{operation.operationId ?? 'Not assigned yet'}</code></dd></div>
      </dl>
    </div>
  );
}

export default OperationReceiptsPanel;

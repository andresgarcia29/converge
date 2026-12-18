import { Inbox, ArrowRight } from 'lucide-react';
import type { ActionInboxItem } from '../gen/converge/v1/studio_pb.js';
import { formatTimestamp } from '../api/client.js';

export interface ActionInboxViewProps {
  items: ActionInboxItem[];
  loading: boolean;
  onSelectRun: (workflowId: string) => void;
  onRefresh: () => void;
}

export function ActionInboxView({ items, loading, onSelectRun, onRefresh }: ActionInboxViewProps) {
  return (
    <section aria-labelledby="inbox-heading" className="card">
      <div className="filters-row">
        <div>
          <h1 id="inbox-heading" className="page-heading">
            <Inbox size={20} aria-hidden="true" /> Action Inbox
          </h1>
          <p className="field-hint">Runs awaiting human review, plan approval, or escalation intervention.</p>
        </div>
        <button type="button" className="btn" onClick={onRefresh} disabled={loading}>
          Refresh Inbox
        </button>
      </div>

      {items.length === 0 ? (
        <p className="field-hint">No runs are currently waiting on human action in your scope.</p>
      ) : (
        <div tabIndex={0} role="region" aria-labelledby="inbox-caption" className="table-wrapper">
          <table className="studio-table runs-table">
            <caption id="inbox-caption">Pending human action items</caption>
            <thead>
              <tr>
                <th scope="col">Workflow</th>
                <th scope="col">State</th>
                <th scope="col">Repo</th>
                <th scope="col">Waiting On</th>
                <th scope="col">Required Action</th>
                <th scope="col">Since</th>
                <th scope="col">Inspect</th>
              </tr>
            </thead>
            <tbody>
              {items.map((item) => {
                const run = item.run;
                if (!run) {
                  return null;
                }
                return (
                  <tr key={run.workflowId}>
                    <th scope="row">{run.workflowId}</th>
                    <td>
                      <span className="pill" data-tone={run.state === 'ESCALATED' ? 'danger' : 'warn'}>
                        {run.state || 'UNKNOWN'}
                      </span>
                    </td>
                    <td>{run.repoPath}</td>
                    <td>{item.waitingOn || run.waitingOn || 'reviewer'}</td>
                    <td>{item.requiredAction || 'review'}</td>
                    <td>{formatTimestamp(item.since ?? run.updatedAt)}</td>
                    <td>
                      <button
                        type="button"
                        className="btn btn-primary"
                        onClick={() => onSelectRun(run.workflowId)}
                      >
                        Open Workbench <ArrowRight size={16} aria-hidden="true" />
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

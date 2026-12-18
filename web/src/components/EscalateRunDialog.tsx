import { useEffect, useId, useRef, useState, type FormEvent } from 'react';

export interface EscalateRunInput {
  workflowId: string;
  targetRungId: string;
  budgetTopUpCentsUsd: number;
  reason: string;
}

export interface EscalateRunDialogProps {
  open: boolean;
  workflowId: string;
  loading: boolean;
  onSubmit: (input: EscalateRunInput) => Promise<void>;
  onCancel: () => void;
}

const DEFAULT_RUNGS = [
  { id: '', label: 'Auto (Next Higher Rung)' },
  { id: 'flash', label: 'flash — Fast Tier Model (gemini-2.5-flash)' },
  { id: 'pro', label: 'pro — Reasoning Tier Model (gemini-2.5-pro)' },
  { id: 'claude', label: 'claude — Frontier Model (claude-sonnet-4)' },
] as const;

export function EscalateRunDialog({
  open,
  workflowId,
  loading,
  onSubmit,
  onCancel,
}: EscalateRunDialogProps) {
  const dlgRef = useRef<HTMLDialogElement>(null);
  const [targetRungId, setTargetRungId] = useState('');
  const [budgetTopUp, setBudgetTopUp] = useState('250');
  const [reason, setReason] = useState('');

  const ids = {
    titleId: useId(),
    rung: useId(),
    budget: useId(),
    reason: useId(),
  };

  useEffect(() => {
    const dlg = dlgRef.current;
    if (!dlg) return;
    if (open && !dlg.open && typeof dlg.showModal === 'function') {
      dlg.showModal();
    } else if (!open && dlg.open && typeof dlg.close === 'function') {
      dlg.close();
    }
  }, [open]);

  async function handleSubmit(e: FormEvent) {
    e.preventDefault();
    const parsedTopUp = Number.parseInt(budgetTopUp, 10);
    await onSubmit({
      workflowId,
      targetRungId,
      budgetTopUpCentsUsd: Number.isFinite(parsedTopUp) && parsedTopUp > 0 ? parsedTopUp : 0,
      reason: reason.trim(),
    });
    setReason('');
  }

  return (
    <dialog
      ref={dlgRef}
      aria-labelledby={ids.titleId}
      onCancel={(e) => {
        e.preventDefault();
        onCancel();
      }}
    >
      <h1 id={ids.titleId} className="dialog-title">
        Escalate Model / Driver
      </h1>
      <p className="field-hint">
        Single-track forward-only escalation for <code>{workflowId}</code> across codemod → flash → pro → claude.
      </p>
      <form method="dialog" onSubmit={(e) => void handleSubmit(e)}>
        <div className="form-grid">
          <div className="field">
            <label htmlFor={ids.rung}>Target Escalation Rung</label>
            <select
              id={ids.rung}
              value={targetRungId}
              onChange={(e) => setTargetRungId(e.target.value)}
            >
              {DEFAULT_RUNGS.map((r) => (
                <option key={r.id} value={r.id}>
                  {r.label}
                </option>
              ))}
            </select>
          </div>
          <div className="field">
            <label htmlFor={ids.budget}>Budget Top-Up (cents USD)</label>
            <input
              id={ids.budget}
              type="number"
              min={0}
              value={budgetTopUp}
              onChange={(e) => setBudgetTopUp(e.target.value)}
            />
          </div>
        </div>
        <div className="field" style={{ marginBlockStart: '0.75rem' }}>
          <label htmlFor={ids.reason}>Escalation Reason</label>
          <input
            id={ids.reason}
            type="text"
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            required
          />
        </div>
        <div className="dialog-actions">
          <button type="button" className="btn" onClick={onCancel}>
            Cancel
          </button>
          <button type="submit" className="btn btn-primary" disabled={loading}>
            Launch Escalated Run
          </button>
        </div>
      </form>
    </dialog>
  );
}

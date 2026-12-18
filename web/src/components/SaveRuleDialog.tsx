import { useEffect, useId, useRef, useState, type FormEvent } from 'react';

export interface SaveRuleInput {
  missionId: string;
  workflowId: string;
  title: string;
  category: string;
  targetRepo: string;
  ruleMarkdown: string;
  rationale: string;
}

export interface SaveRuleDialogProps {
  open: boolean;
  missionId?: string;
  workflowId?: string;
  defaultRepo?: string;
  loading: boolean;
  onSubmit: (input: SaveRuleInput) => Promise<void>;
  onCancel: () => void;
}

export function SaveRuleDialog({
  open,
  missionId = '',
  workflowId = '',
  defaultRepo = '',
  loading,
  onSubmit,
  onCancel,
}: SaveRuleDialogProps) {
  const dlgRef = useRef<HTMLDialogElement>(null);
  const [title, setTitle] = useState('');
  const [category, setCategory] = useState('convention');
  const [targetRepo, setTargetRepo] = useState(defaultRepo);
  const [ruleMarkdown, setRuleMarkdown] = useState('');
  const [rationale, setRationale] = useState('');

  const ids = {
    titleId: useId(),
    ruleTitle: useId(),
    category: useId(),
    repo: useId(),
    markdown: useId(),
    rationale: useId(),
  };

  useEffect(() => {
    setTargetRepo(defaultRepo);
  }, [defaultRepo]);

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
    if (!title.trim() || !ruleMarkdown.trim()) return;
    await onSubmit({
      missionId,
      workflowId,
      title: title.trim(),
      category,
      targetRepo: targetRepo.trim(),
      ruleMarkdown: ruleMarkdown.trim(),
      rationale: rationale.trim(),
    });
    setTitle('');
    setRuleMarkdown('');
    setRationale('');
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
        Save as Factory Rule
      </h1>
      <p className="field-hint">
        Propose a durable repository governance rule change request (DLP-scanned before VCS creation).
      </p>
      <form method="dialog" onSubmit={(e) => void handleSubmit(e)}>
        <div className="form-grid">
          <div className="field">
            <label htmlFor={ids.ruleTitle}>Rule Title</label>
            <input
              id={ids.ruleTitle}
              type="text"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
              required
            />
          </div>
          <div className="field">
            <label htmlFor={ids.category}>Category</label>
            <select
              id={ids.category}
              value={category}
              onChange={(e) => setCategory(e.target.value)}
            >
              <option value="convention">convention</option>
              <option value="security">security</option>
              <option value="testing">testing</option>
              <option value="residency">residency</option>
            </select>
          </div>
          <div className="field">
            <label htmlFor={ids.repo}>Target Repository</label>
            <input
              id={ids.repo}
              type="text"
              value={targetRepo}
              onChange={(e) => setTargetRepo(e.target.value)}
              placeholder="github.com/org/api"
            />
          </div>
          <div className="field">
            <label htmlFor={ids.rationale}>Rationale</label>
            <input
              id={ids.rationale}
              type="text"
              value={rationale}
              onChange={(e) => setRationale(e.target.value)}
            />
          </div>
        </div>
        <div className="field" style={{ marginBlockStart: '0.75rem' }}>
          <label htmlFor={ids.markdown}>Rule Markdown</label>
          <textarea
            id={ids.markdown}
            rows={4}
            value={ruleMarkdown}
            onChange={(e) => setRuleMarkdown(e.target.value)}
            required
          />
        </div>
        <div className="dialog-actions">
          <button type="button" className="btn" onClick={onCancel}>
            Cancel
          </button>
          <button type="submit" className="btn btn-primary" disabled={loading}>
            Propose Rule MR
          </button>
        </div>
      </form>
    </dialog>
  );
}

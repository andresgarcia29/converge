import { useEffect, useId, useRef, useState, type FormEvent, type KeyboardEvent } from 'react';
import {
  BookPlus,
  CheckCircle2,
  ExternalLink,
  GitMerge,
  MessageSquare,
  Paperclip,
  Play,
  RefreshCw,
  ShieldCheck,
  X,
} from 'lucide-react';
import type { Capabilities } from '../gen/converge/v1/auth_pb.js';
import {
  MissionState,
  type ApproveAndMergeResponse,
  type ClarificationQuestion,
  type MissionDetail,
  type PreviewWorkOrderResponse,
  type ProposeFactoryRuleResponse,
} from '../gen/converge/v1/mission_pb.js';
import { formatTimestamp, isSafeHttpUrl } from '../api/client.js';
import { ConfirmDialog } from './ConfirmDialog.js';
import { missionLaneLabel, missionStateLabel, missionTierLabel } from './MissionsView.js';
import { SaveRuleDialog, type SaveRuleInput } from './SaveRuleDialog.js';

export interface AttachSourceInput {
  kind: string;
  url: string;
  title: string;
  content: string;
  classification: string;
}

export interface CreateReviewThreadInput {
  workflowId: string;
  anchorKind: string;
  anchorRef: string;
  body: string;
}

export interface SteerTaskInput {
  workflowId: string;
  expectedHeadSha: string;
  instructions: string;
}

export interface MissionWorkspaceProps {
  detail?: MissionDetail;
  preview?: PreviewWorkOrderResponse;
  mergeResult?: ApproveAndMergeResponse;
  ruleResult?: ProposeFactoryRuleResponse;
  streaming: boolean;
  capabilities?: Capabilities;
  loading: boolean;
  onClose: () => void;
  onWatchMission: (missionId: string, afterSeq: bigint) => void;
  onSendChat: (missionId: string, bodyMarkdown: string) => Promise<void>;
  onAnswerClarification: (
    missionId: string,
    questionId: string,
    selectedOptionId: string,
    freeTextAnswer: string,
  ) => Promise<void>;
  onAttachSource: (missionId: string, input: AttachSourceInput) => Promise<void>;
  onMarkReady: (missionId: string) => Promise<void>;
  onApprovePlan: (missionId: string, expectedSpecSha256: string, comment: string) => Promise<void>;
  onRevisePlan: (missionId: string, feedback: string) => Promise<void>;
  onPreviewWorkOrder: (missionId: string) => Promise<void>;
  onCreateReviewThread: (missionId: string, input: CreateReviewThreadInput) => Promise<void>;
  onSteerTask: (missionId: string, input: SteerTaskInput) => Promise<void>;
  onControlRollout: (missionId: string, workflowId: string, action: string, reason: string) => Promise<void>;
  onApproveAndMerge: (
    missionId: string,
    workflowId: string,
    repoPath: string,
    expectedHeadSha: string,
  ) => Promise<void>;
  onProposeRule?: (input: SaveRuleInput) => Promise<void>;
}

const WORKSPACE_TABS = [
  { id: 'chat', label: 'Spec Chat' },
  { id: 'sources', label: 'Sources' },
  { id: 'plan', label: 'Plan & Flight Check' },
  { id: 'review', label: 'Review & Steering' },
] as const;

type WorkspaceTabId = (typeof WORKSPACE_TABS)[number]['id'];

const SOURCE_KINDS = [
  { value: 'issue_tracker', label: 'Issue Tracker' },
  { value: 'wiki_doc', label: 'Wiki Doc' },
  { value: 'design_spec', label: 'Design Spec' },
  { value: 'vcs_change', label: 'VCS Change' },
  { value: 'incident_alert', label: 'Incident Alert' },
  { value: 'api_contract', label: 'API Contract' },
  { value: 'upload', label: 'Manual Upload' },
] as const;

export function MissionWorkspace({
  detail,
  preview,
  mergeResult,
  ruleResult,
  streaming,
  capabilities,
  loading,
  onClose,
  onWatchMission,
  onSendChat,
  onAnswerClarification,
  onAttachSource,
  onMarkReady,
  onApprovePlan,
  onRevisePlan,
  onPreviewWorkOrder,
  onCreateReviewThread,
  onSteerTask,
  onControlRollout,
  onApproveAndMerge,
  onProposeRule,
}: MissionWorkspaceProps) {
  const [activeTab, setActiveTab] = useState<WorkspaceTabId>('chat');
  const [chatInput, setChatInput] = useState('');
  const [clarifyOption, setClarifyOption] = useState<Record<string, string>>({});
  const [clarifyFreeText, setClarifyFreeText] = useState<Record<string, string>>({});

  const [sourceKind, setSourceKind] = useState('design_spec');
  const [sourceClass, setSourceClass] = useState('tier_1_zero_phi');
  const [sourceUrl, setSourceUrl] = useState('');
  const [sourceTitle, setSourceTitle] = useState('');
  const [sourceContent, setSourceContent] = useState('');

  const [approveOpen, setApproveOpen] = useState(false);
  const [approveComment, setApproveComment] = useState('Verified spec and execution plan');
  const [reviseOpen, setReviseOpen] = useState(false);
  const [reviseFeedback, setReviseFeedback] = useState('');
  const [ruleOpen, setRuleOpen] = useState(false);

  const [anchorKind, setAnchorKind] = useState('diff');
  const [anchorRef, setAnchorRef] = useState('');
  const [threadWfId, setThreadWfId] = useState('');
  const [threadBody, setThreadBody] = useState('');

  const [steerWfId, setSteerWfId] = useState('');
  const [steerHeadSha, setSteerHeadSha] = useState('');
  const [steerInstructions, setSteerInstructions] = useState('');
  const [rolloutReason, setRolloutReason] = useState('Operator intervention');

  const tabRefs = useRef<Record<string, HTMLButtonElement | null>>({});
  const reviseDlgRef = useRef<HTMLDialogElement>(null);

  const baseId = useId();
  const ids = {
    chatMsg: useId(),
    srcKind: useId(),
    srcClass: useId(),
    srcUrl: useId(),
    srcTitle: useId(),
    srcContent: useId(),
    srcCaption: useId(),
    planCaption: useId(),
    reviseTitle: useId(),
    reviseField: useId(),
    anchorKind: useId(),
    anchorRef: useId(),
    threadWf: useId(),
    threadBody: useId(),
    steerWf: useId(),
    steerSha: useId(),
    steerInstr: useId(),
    rolloutReason: useId(),
    approveHint: useId(),
    mergeHint: useId(),
    chatHint: useId(),
    steerHint: useId(),
    ruleHint: useId(),
  };

  const summary = detail?.summary;
  const missionId = summary?.missionId ?? '';

  useEffect(() => {
    if (!missionId || activeTab !== 'chat') {
      return;
    }
    const msgs = detail?.messages ?? [];
    const lastSeq = msgs.length > 0 ? msgs[msgs.length - 1].seq : 0n;
    onWatchMission(missionId, lastSeq);
  }, [missionId, activeTab]);

  useEffect(() => {
    const dlg = reviseDlgRef.current;
    if (!dlg) return;
    if (reviseOpen && !dlg.open && typeof dlg.showModal === 'function') {
      dlg.showModal();
    } else if (!reviseOpen && dlg.open && typeof dlg.close === 'function') {
      dlg.close();
    }
  }, [reviseOpen]);

  if (!detail || !summary) {
    return null;
  }

  const latestSpec = detail.specVersions.length > 0 ? detail.specVersions[detail.specVersions.length - 1] : undefined;
  const activeSha = summary.activeSpecSha256 || latestSpec?.specSha256 || '';
  const canChat = capabilities?.canChat !== false;
  const canApprovePlan = Boolean(capabilities?.canApprovePlan);
  const canMergeChange = Boolean(capabilities?.canMergeChange);
  const canSteer = Boolean(capabilities?.canSteerTask);
  const canControlRollout = Boolean(capabilities?.canFleetRollout);
  const canProposeRule = Boolean(capabilities?.canProposeRule);
  const approveHint = capabilities?.elevationHints?.['plan:approve'] ?? '';
  const mergeHint = capabilities?.elevationHints?.['change:merge'] ?? '';
  const chatHint = capabilities?.elevationHints?.['mission:chat'] ?? '';
  const steerHint = capabilities?.elevationHints?.['task:steer'] ?? '';
  const ruleHint = capabilities?.elevationHints?.['rule:propose'] ?? '';

  const isTerminal =
    summary.state === MissionState.CONVERGED || summary.state === MissionState.ABORTED;

  const activeRun = detail.runs[0];
  const defaultWfId = activeRun?.workflowId || summary.workflowId || '';
  const defaultRepo = activeRun?.repoPath || summary.targetRepos[0] || '';
  const defaultHeadSha = activeRun?.headSha || '';

  function handleTabKeyDown(e: KeyboardEvent<HTMLButtonElement>, idx: number) {
    let nextIdx = idx;
    if (e.key === 'ArrowRight') nextIdx = (idx + 1) % WORKSPACE_TABS.length;
    else if (e.key === 'ArrowLeft') nextIdx = (idx - 1 + WORKSPACE_TABS.length) % WORKSPACE_TABS.length;
    else if (e.key === 'Home') nextIdx = 0;
    else if (e.key === 'End') nextIdx = WORKSPACE_TABS.length - 1;
    else return;

    e.preventDefault();
    const target = WORKSPACE_TABS[nextIdx];
    setActiveTab(target.id);
    tabRefs.current[target.id]?.focus();
  }

  async function submitChat(e: FormEvent) {
    e.preventDefault();
    if (!chatInput.trim()) return;
    await onSendChat(missionId, chatInput.trim());
    setChatInput('');
  }

  async function submitClarification(q: ClarificationQuestion) {
    const selected = clarifyOption[q.id] ?? q.selectedOptionId ?? '';
    const freeText = clarifyFreeText[q.id] ?? q.freeTextAnswer ?? '';
    await onAnswerClarification(missionId, q.id, selected, freeText);
  }

  async function submitAttachSource(e: FormEvent) {
    e.preventDefault();
    await onAttachSource(missionId, {
      kind: sourceKind,
      url: sourceUrl.trim(),
      title: sourceTitle.trim(),
      content: sourceContent,
      classification: sourceClass,
    });
    setSourceUrl('');
    setSourceTitle('');
    setSourceContent('');
  }

  async function submitRevisePlan(e: FormEvent) {
    e.preventDefault();
    if (!reviseFeedback.trim()) return;
    await onRevisePlan(missionId, reviseFeedback.trim());
    setReviseOpen(false);
    setReviseFeedback('');
  }

  async function submitReviewThread(e: FormEvent) {
    e.preventDefault();
    if (!threadBody.trim()) return;
    await onCreateReviewThread(missionId, {
      workflowId: threadWfId.trim() || defaultWfId,
      anchorKind,
      anchorRef: anchorRef.trim(),
      body: threadBody.trim(),
    });
    setAnchorRef('');
    setThreadBody('');
  }

  async function submitSteerTask(e: FormEvent) {
    e.preventDefault();
    if (!steerInstructions.trim()) return;
    await onSteerTask(missionId, {
      workflowId: steerWfId.trim() || defaultWfId,
      expectedHeadSha: steerHeadSha.trim() || defaultHeadSha,
      instructions: steerInstructions.trim(),
    });
    setSteerInstructions('');
  }

  const totalEstimatedSpend = preview?.factorySpec?.plan
    ? latestSpec?.plan?.estimatedSpendCentsUsd ?? 0
    : latestSpec?.plan?.estimatedSpendCentsUsd ?? 0;

  return (
    <section aria-label={`Mission workspace ${summary.title}`} className="card">
      <div className="filters-row">
        <div>
          <h2 className="section-heading">{summary.title}</h2>
          <p className="field-hint">
            ID: <code>{summary.missionId}</code> · Spec v{summary.activeSpecVersion}{' '}
            {activeSha ? (
              <span>
                (<code>{activeSha.slice(0, 12)}</code>)
              </span>
            ) : null}{' '}
            · Spend: Plan {summary.planningSpendCents}¢ / Exec {summary.executionSpendCents}¢
          </p>
        </div>
        <button type="button" className="btn" onClick={onClose} aria-label="Close Mission Workspace">
          <X size={16} aria-hidden="true" /> Close
        </button>
      </div>

      <div className="action-row" style={{ marginBlockEnd: '0.75rem' }}>
        <span className="pill" data-tone={summary.state === MissionState.CONVERGED ? 'ok' : summary.state === MissionState.ABORTED ? 'danger' : 'warn'}>
          {missionStateLabel(summary.state)}
        </span>
        <span className="pill">{missionLaneLabel(summary.lane)}</span>
        <span className="pill">{missionTierLabel(summary.tier)}</span>
        <span className="pill">Region: {summary.dataRegion || 'local'}</span>
        <span className="pill">Visibility: {summary.visibility || 'team_scoped'}</span>
        {summary.waitingOn ? <span className="pill">Waiting: {summary.waitingOn}</span> : null}
      </div>

      <div className="action-row" style={{ marginBlockEnd: '0.75rem' }}>
        <button
          type="button"
          className="btn"
          disabled={!canChat || loading || isTerminal}
          aria-describedby={!canChat && chatHint ? ids.chatHint : undefined}
          onClick={() => void onMarkReady(missionId)}
        >
          <CheckCircle2 size={16} aria-hidden="true" /> Mark Ready
        </button>
        <button
          type="button"
          className="btn"
          disabled={!canChat || loading || isTerminal}
          onClick={() => setReviseOpen(true)}
        >
          Revise Plan
        </button>
        <button
          type="button"
          className="btn btn-primary"
          disabled={!canApprovePlan || loading || isTerminal}
          aria-describedby={!canApprovePlan && approveHint ? ids.approveHint : undefined}
          onClick={() => setApproveOpen(true)}
        >
          <ShieldCheck size={16} aria-hidden="true" /> Approve Plan
        </button>
        <button
          type="button"
          className="btn btn-primary"
          disabled={!canMergeChange || loading || isTerminal}
          aria-describedby={!canMergeChange && mergeHint ? ids.mergeHint : undefined}
          onClick={() => void onApproveAndMerge(missionId, defaultWfId, defaultRepo, defaultHeadSha)}
        >
          <GitMerge size={16} aria-hidden="true" /> Approve &amp; Merge
        </button>
        {onProposeRule ? (
          <button
            type="button"
            className="btn"
            disabled={!canProposeRule || loading}
            aria-describedby={!canProposeRule && ruleHint ? ids.ruleHint : undefined}
            onClick={() => setRuleOpen(true)}
          >
            <BookPlus size={16} aria-hidden="true" /> Save as Factory Rule
          </button>
        ) : null}
      </div>

      {!canChat && chatHint ? (
        <p id={ids.chatHint} className="field-hint">
          {chatHint}
        </p>
      ) : null}
      {!canApprovePlan && approveHint ? (
        <p id={ids.approveHint} className="field-hint">
          {approveHint}
        </p>
      ) : null}
      {!canMergeChange && mergeHint ? (
        <p id={ids.mergeHint} className="field-hint">
          {mergeHint}
        </p>
      ) : null}
      {onProposeRule && !canProposeRule && ruleHint ? (
        <p id={ids.ruleHint} className="field-hint">
          {ruleHint}
        </p>
      ) : null}

      {ruleResult ? (
        <div role="status" className="card" style={{ marginBlockEnd: '0.75rem', borderColor: 'var(--ok)' }}>
          <p style={{ margin: 0 }}>
            <strong>Rule MR Proposed:</strong> <code>{ruleResult.rulePath}</code>{' '}
            {isSafeHttpUrl(ruleResult.changeUrl) ? (
              <a href={ruleResult.changeUrl} target="_blank" rel="noopener noreferrer">
                Open Governance MR ↗ <ExternalLink size={14} aria-hidden="true" />
              </a>
            ) : null}
          </p>
        </div>
      ) : null}

      {mergeResult ? (
        <div
          role="status"
          className="card"
          style={{ marginBlockEnd: '0.75rem', borderColor: 'var(--warn)' }}
        >
          <p style={{ margin: 0 }}>
            <strong>{mergeResult.merged ? 'Merged:' : 'Manual Forge Merge Required:'}</strong>{' '}
            {mergeResult.message || 'Review change request directly on your Git forge.'}{' '}
            {isSafeHttpUrl(mergeResult.changeUrl) ? (
              <a href={mergeResult.changeUrl} target="_blank" rel="noopener noreferrer">
                Open MR ↗ <ExternalLink size={14} aria-hidden="true" />
              </a>
            ) : null}
          </p>
        </div>
      ) : null}

      <div role="tablist" aria-label="Mission Workspace sections" className="workbench-tablist">
        {WORKSPACE_TABS.map((tab, idx) => {
          const selected = activeTab === tab.id;
          return (
            <button
              key={tab.id}
              ref={(el) => {
                tabRefs.current[tab.id] = el;
              }}
              id={`${baseId}-tab-${tab.id}`}
              type="button"
              role="tab"
              aria-selected={selected}
              aria-controls={`${baseId}-panel-${tab.id}`}
              tabIndex={selected ? 0 : -1}
              onClick={() => setActiveTab(tab.id)}
              onKeyDown={(e) => handleTabKeyDown(e, idx)}
            >
              {tab.label}
            </button>
          );
        })}
      </div>

      {activeTab === 'chat' ? (
        <div
          id={`${baseId}-panel-chat`}
          role="tabpanel"
          aria-labelledby={`${baseId}-tab-chat`}
        >
          <div className="filters-row">
            <span className="pill" data-tone={streaming ? 'ok' : 'neutral'}>
              {streaming ? 'WatchMission Streaming' : 'Stream Idle'}
            </span>
            <button
              type="button"
              className="btn"
              onClick={() => {
                const msgs = detail.messages;
                const lastSeq = msgs.length > 0 ? msgs[msgs.length - 1].seq : 0n;
                onWatchMission(missionId, lastSeq);
              }}
            >
              <RefreshCw size={14} aria-hidden="true" /> Reconnect Stream
            </button>
          </div>

          <div style={{ display: 'flex', flexDirection: 'column', gap: '0.75rem', marginBlockEnd: '1rem' }}>
            {detail.messages.map((msg) => (
              <article key={`${msg.id}-${String(msg.seq)}`} className="card">
                <p className="field-hint" style={{ marginBlockStart: 0 }}>
                  #{String(msg.seq)} · <strong>{msg.role}</strong> ({msg.actor}) ·{' '}
                  {formatTimestamp(msg.createdAt)}
                </p>
                <p style={{ marginBlockEnd: msg.clarifications.length > 0 ? '0.75rem' : 0, whiteSpace: 'pre-wrap' }}>
                  {msg.bodyMarkdown}
                </p>
                {msg.clarifications.map((q) => {
                  const chosen = clarifyOption[q.id] ?? q.selectedOptionId ?? '';
                  const freeText = clarifyFreeText[q.id] ?? q.freeTextAnswer ?? '';
                  return (
                    <div key={q.id} className="card" style={{ background: 'var(--surface-subtle)' }}>
                      <fieldset style={{ border: 0, padding: 0, margin: 0 }}>
                        <legend style={{ fontWeight: 600, marginBlockEnd: '0.5rem' }}>
                          {q.prompt} {q.answered ? '(Answered)' : ''}
                        </legend>
                        <div style={{ display: 'flex', flexDirection: 'column', gap: '0.35rem' }}>
                          {q.options.map((opt) => {
                            const optId = `${baseId}-q-${q.id}-${opt.id}`;
                            return (
                              <label key={opt.id} htmlFor={optId} className="checkbox-field">
                                <input
                                  id={optId}
                                  type="radio"
                                  name={`clarify-${q.id}`}
                                  value={opt.id}
                                  checked={chosen === opt.id}
                                  onChange={() =>
                                    setClarifyOption((prev) => ({ ...prev, [q.id]: opt.id }))
                                  }
                                />
                                <span>
                                  <strong>{opt.label}</strong>
                                  {opt.recommended ? ' (Recommended)' : ''}
                                  {opt.description ? ` — ${opt.description}` : ''}
                                </span>
                              </label>
                            );
                          })}
                        </div>
                      </fieldset>
                      <div className="action-row" style={{ marginBlockStart: '0.5rem' }}>
                        <label htmlFor={`${baseId}-ft-${q.id}`} className="visually-hidden">
                          Freeform clarification answer
                        </label>
                        <input
                          id={`${baseId}-ft-${q.id}`}
                          type="text"
                          placeholder="Optional freeform clarification..."
                          value={freeText}
                          onChange={(e) =>
                            setClarifyFreeText((prev) => ({ ...prev, [q.id]: e.target.value }))
                          }
                        />
                        <button
                          type="button"
                          className="btn btn-primary"
                          disabled={loading || (!chosen && !freeText.trim())}
                          onClick={() => void submitClarification(q)}
                        >
                          Submit Answer
                        </button>
                      </div>
                    </div>
                  );
                })}
              </article>
            ))}
          </div>

          <form onSubmit={(e) => void submitChat(e)} className="card">
            <div className="field">
              <label htmlFor={ids.chatMsg}>Send Specification Message</label>
              <textarea
                id={ids.chatMsg}
                rows={3}
                value={chatInput}
                onChange={(e) => setChatInput(e.target.value)}
                placeholder="Refine requirements, constraints, or rollout expectations..."
                required
              />
            </div>
            <div className="action-row" style={{ marginBlockStart: '0.75rem' }}>
              <button type="submit" className="btn btn-primary" disabled={!canChat || loading}>
                <MessageSquare size={16} aria-hidden="true" /> Send Chat
              </button>
            </div>
          </form>
        </div>
      ) : null}

      {activeTab === 'sources' ? (
        <div
          id={`${baseId}-panel-sources`}
          role="tabpanel"
          aria-labelledby={`${baseId}-tab-sources`}
        >
          <form onSubmit={(e) => void submitAttachSource(e)} className="card" style={{ marginBlockEnd: '1rem' }}>
            <h3 className="section-heading">Attach External Context Source</h3>
            <div className="form-grid">
              <div className="field">
                <label htmlFor={ids.srcKind}>Source Kind</label>
                <select
                  id={ids.srcKind}
                  value={sourceKind}
                  onChange={(e) => setSourceKind(e.target.value)}
                >
                  {SOURCE_KINDS.map((k) => (
                    <option key={k.value} value={k.value}>
                      {k.label}
                    </option>
                  ))}
                </select>
              </div>
              <div className="field">
                <label htmlFor={ids.srcClass}>Data Classification</label>
                <select
                  id={ids.srcClass}
                  value={sourceClass}
                  onChange={(e) => setSourceClass(e.target.value)}
                >
                  <option value="tier_1_zero_phi">Tier 1 — Zero PHI / PII</option>
                  <option value="tier_2_pre_deid_staging">Tier 2 — Pre-DeID Staging</option>
                  <option value="tier_3_raw_phi">Tier 3 — Raw PHI (Blocked)</option>
                </select>
              </div>
              <div className="field">
                <label htmlFor={ids.srcUrl}>Source URI / URL</label>
                <input
                  id={ids.srcUrl}
                  type="text"
                  value={sourceUrl}
                  onChange={(e) => setSourceUrl(e.target.value)}
                  placeholder="https://docs.example.com/rfc/42"
                />
              </div>
              <div className="field">
                <label htmlFor={ids.srcTitle}>Source Title</label>
                <input
                  id={ids.srcTitle}
                  type="text"
                  value={sourceTitle}
                  onChange={(e) => setSourceTitle(e.target.value)}
                  required
                />
              </div>
            </div>
            <div className="field" style={{ marginBlockStart: '0.75rem' }}>
              <label htmlFor={ids.srcContent}>Manual Upload / Inline Context</label>
              <textarea
                id={ids.srcContent}
                rows={3}
                value={sourceContent}
                onChange={(e) => setSourceContent(e.target.value)}
                placeholder="Sanitized specification notes (DLP enforced fail-closed)..."
              />
            </div>
            <div className="action-row" style={{ marginBlockStart: '0.75rem' }}>
              <button type="submit" className="btn btn-primary" disabled={loading}>
                <Paperclip size={16} aria-hidden="true" /> Attach Source
              </button>
            </div>
          </form>

          {detail.sources.length === 0 ? (
            <p className="field-hint">No external context sources attached yet.</p>
          ) : (
            <div tabIndex={0} role="region" aria-labelledby={ids.srcCaption} className="table-wrapper">
              <table className="studio-table">
                <caption id={ids.srcCaption}>Pinned external context snapshots</caption>
                <thead>
                  <tr>
                    <th scope="col">Title</th>
                    <th scope="col">Kind</th>
                    <th scope="col">Revision</th>
                    <th scope="col">Content SHA-256</th>
                    <th scope="col">Sanitized Summary</th>
                    <th scope="col">Status</th>
                  </tr>
                </thead>
                <tbody>
                  {detail.sources.map((src) => (
                    <tr key={src.id}>
                      <th scope="row">{src.title}</th>
                      <td>{src.kind}</td>
                      <td>{src.externalRevision || '—'}</td>
                      <td>
                        <code>{src.contentSha256.slice(0, 12)}</code>
                      </td>
                      <td>{src.sanitizedSummary}</td>
                      <td>
                        {src.driftDetected ? (
                          <span className="pill" data-tone="danger">
                            Drift detected
                          </span>
                        ) : (
                          <span className="pill" data-tone="ok">
                            Pinned
                          </span>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      ) : null}

      {activeTab === 'plan' ? (
        <div
          id={`${baseId}-panel-plan`}
          role="tabpanel"
          aria-labelledby={`${baseId}-tab-plan`}
        >
          <div className="filters-row">
            <h3 className="section-heading">Specification Draft &amp; Execution DAG</h3>
            <button
              type="button"
              className="btn btn-primary"
              disabled={loading || !latestSpec}
              onClick={() => void onPreviewWorkOrder(missionId)}
            >
              <Play size={16} aria-hidden="true" /> Run Flight Check
            </button>
          </div>

          {latestSpec?.draft ? (
            <div className="card" style={{ marginBlockEnd: '0.75rem' }}>
              <p>
                <strong>Problem Statement:</strong> {latestSpec.draft.problemStatement}
              </p>
              <p>
                <strong>Target Repos:</strong>{' '}
                {latestSpec.draft.targetRepos.join(', ') || summary.targetRepos.join(', ') || '—'}
              </p>
              {latestSpec.draft.nonGoals.length > 0 ? (
                <p>
                  <strong>Non-Goals:</strong> {latestSpec.draft.nonGoals.join('; ')}
                </p>
              ) : null}
              {latestSpec.draft.constraints.length > 0 ? (
                <p>
                  <strong>Constraints:</strong> {latestSpec.draft.constraints.join('; ')}
                </p>
              ) : null}
            </div>
          ) : (
            <p className="field-hint">Send a chat turn or Mark Ready to generate SpecDraft v1.</p>
          )}

          {latestSpec?.plan ? (
            <div tabIndex={0} role="region" aria-labelledby={ids.planCaption} className="table-wrapper" style={{ marginBlockEnd: '0.75rem' }}>
              <table className="studio-table">
                <caption id={ids.planCaption}>
                  Execution plan steps ({missionTierLabel(latestSpec.plan.effectiveTier)}, human plan ack{' '}
                  {latestSpec.plan.requiresHumanPlanAck ? 'required' : 'optional'})
                </caption>
                <thead>
                  <tr>
                    <th scope="col">Step</th>
                    <th scope="col">Repository</th>
                    <th scope="col">Depends On</th>
                    <th scope="col">Required Proofs</th>
                    <th scope="col">Summary</th>
                  </tr>
                </thead>
                <tbody>
                  {latestSpec.plan.steps.map((st) => (
                    <tr key={st.stepId}>
                      <th scope="row">{st.stepId}</th>
                      <td>{st.repoPath}</td>
                      <td>{st.dependsOn.join(', ') || 'root'}</td>
                      <td>{st.requiredProofKinds.join(', ') || 'test'}</td>
                      <td>{st.summary || '—'}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          ) : null}

          {preview?.factorySpec ? (
            <div className="card" style={{ borderColor: 'var(--accent)' }}>
              <h4 className="section-heading">Flight Check Preview (Spec SHA: {preview.specSha256.slice(0, 12)})</h4>
              <p>
                WorkOrder Run ID: <code>{preview.factorySpec.order?.runId}</code> · Concurrency:{' '}
                {preview.factorySpec.concurrency} · Estimated Spend: {totalEstimatedSpend}¢
              </p>
              <p>
                Warnings:{' '}
                {(preview.factorySpec.plan?.dag.length ?? 0) === 0
                  ? 'No target repos / DAG steps configured.'
                  : preview.factorySpec.plan?.requiresHumanPlanAck
                    ? 'Interactive WEB_INTERACTIVE human approval required before launch.'
                    : 'Ready for dispatch.'}
              </p>
            </div>
          ) : null}
        </div>
      ) : null}

      {activeTab === 'review' ? (
        <div
          id={`${baseId}-panel-review`}
          role="tabpanel"
          aria-labelledby={`${baseId}-tab-review`}
        >
          <div className="card" style={{ marginBlockEnd: '1rem' }}>
            <h3 className="section-heading">Anchored Review Threads</h3>
            {detail.reviewThreads.length === 0 ? (
              <p className="field-hint">No review threads yet.</p>
            ) : (
              <ul>
                {detail.reviewThreads.map((th) => (
                  <li key={th.id}>
                    <strong>[{th.anchorKind}]</strong> <code>{th.anchorRef}</code> — {th.body} (
                    {th.authorActor}, {th.status})
                  </li>
                ))}
              </ul>
            )}

            <form onSubmit={(e) => void submitReviewThread(e)} className="form-grid" style={{ marginBlockStart: '0.75rem' }}>
              <div className="field">
                <label htmlFor={ids.anchorKind}>Anchor Kind</label>
                <select
                  id={ids.anchorKind}
                  value={anchorKind}
                  onChange={(e) => setAnchorKind(e.target.value)}
                >
                  <option value="spec">spec</option>
                  <option value="diff">diff</option>
                  <option value="screenshot">screenshot</option>
                  <option value="criterion">criterion</option>
                </select>
              </div>
              <div className="field">
                <label htmlFor={ids.anchorRef}>Anchor Ref</label>
                <input
                  id={ids.anchorRef}
                  type="text"
                  value={anchorRef}
                  onChange={(e) => setAnchorRef(e.target.value)}
                  placeholder="pkg/api/mission.go:42"
                  required
                />
              </div>
              <div className="field">
                <label htmlFor={ids.threadWf}>Workflow ID (optional)</label>
                <input
                  id={ids.threadWf}
                  type="text"
                  value={threadWfId}
                  onChange={(e) => setThreadWfId(e.target.value)}
                  placeholder={defaultWfId}
                />
              </div>
              <div className="field">
                <label htmlFor={ids.threadBody}>Comment</label>
                <input
                  id={ids.threadBody}
                  type="text"
                  value={threadBody}
                  onChange={(e) => setThreadBody(e.target.value)}
                  required
                />
              </div>
              <div>
                <button type="submit" className="btn btn-primary" disabled={loading}>
                  Add Review Thread
                </button>
              </div>
            </form>
          </div>

          <div className="card" style={{ marginBlockEnd: '1rem' }}>
            <h3 className="section-heading">Steer Running Task</h3>
            <form onSubmit={(e) => void submitSteerTask(e)} className="form-grid">
              <div className="field">
                <label htmlFor={ids.steerWf}>Target Workflow ID</label>
                <input
                  id={ids.steerWf}
                  type="text"
                  value={steerWfId}
                  onChange={(e) => setSteerWfId(e.target.value)}
                  placeholder={defaultWfId}
                />
              </div>
              <div className="field">
                <label htmlFor={ids.steerSha}>Expected Head SHA</label>
                <input
                  id={ids.steerSha}
                  type="text"
                  value={steerHeadSha}
                  onChange={(e) => setSteerHeadSha(e.target.value)}
                  placeholder={defaultHeadSha}
                />
              </div>
              <div className="field">
                <label htmlFor={ids.steerInstr}>Fix Instructions</label>
                <input
                  id={ids.steerInstr}
                  type="text"
                  value={steerInstructions}
                  onChange={(e) => setSteerInstructions(e.target.value)}
                  required
                />
              </div>
              <div>
                <button
                  type="submit"
                  className="btn btn-primary"
                  disabled={!canSteer || loading}
                  aria-describedby={!canSteer && steerHint ? ids.steerHint : undefined}
                >
                  Send Steer Instructions
                </button>
              </div>
            </form>
            {!canSteer && steerHint ? (
              <p id={ids.steerHint} className="field-hint">
                {steerHint}
              </p>
            ) : null}
          </div>

          <div className="card">
            <h3 className="section-heading">Rollout Wave Controls</h3>
            <div className="filters-row">
              <div className="field">
                <label htmlFor={ids.rolloutReason}>Control Reason</label>
                <input
                  id={ids.rolloutReason}
                  type="text"
                  value={rolloutReason}
                  onChange={(e) => setRolloutReason(e.target.value)}
                />
              </div>
              <div className="action-row">
                <button
                  type="button"
                  className="btn"
                  disabled={!canControlRollout || loading}
                  onClick={() => void onControlRollout(missionId, defaultWfId, 'pause', rolloutReason)}
                >
                  Pause Wave
                </button>
                <button
                  type="button"
                  className="btn"
                  disabled={!canControlRollout || loading}
                  onClick={() => void onControlRollout(missionId, defaultWfId, 'resume', rolloutReason)}
                >
                  Resume Wave
                </button>
                <button
                  type="button"
                  className="btn btn-danger"
                  disabled={!canControlRollout || loading}
                  onClick={() => void onControlRollout(missionId, defaultWfId, 'abort', rolloutReason)}
                >
                  Abort Mission
                </button>
              </div>
            </div>
          </div>
        </div>
      ) : null}

      <ConfirmDialog
        open={approveOpen}
        title="Approve Mission Execution Plan"
        description={`Confirm launching execution for "${summary.title}" at Spec v${summary.activeSpecVersion} (${activeSha ? activeSha.slice(0, 12) : 'unpinned'})?`}
        confirmLabel="Confirm Approve Plan"
        destructive={false}
        requireReason
        reasonLabel="Approval Comment"
        reasonValue={approveComment}
        onReasonChange={setApproveComment}
        onConfirm={() => {
          setApproveOpen(false);
          void onApprovePlan(missionId, activeSha, approveComment);
        }}
        onCancel={() => setApproveOpen(false)}
      />

      <dialog
        ref={reviseDlgRef}
        aria-labelledby={ids.reviseTitle}
        onCancel={(e) => {
          e.preventDefault();
          setReviseOpen(false);
        }}
      >
        <h1 id={ids.reviseTitle} className="dialog-title">
          Revise Mission Plan
        </h1>
        <form method="dialog" onSubmit={(e) => void submitRevisePlan(e)}>
          <div className="field">
            <label htmlFor={ids.reviseField}>Revision Feedback</label>
            <textarea
              id={ids.reviseField}
              rows={3}
              value={reviseFeedback}
              onChange={(e) => setReviseFeedback(e.target.value)}
              required
            />
          </div>
          <div className="dialog-actions">
            <button type="button" className="btn" onClick={() => setReviseOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={loading}>
              Submit Revision
            </button>
          </div>
        </form>
      </dialog>

      {onProposeRule ? (
        <SaveRuleDialog
          open={ruleOpen}
          missionId={missionId}
          workflowId={defaultWfId}
          defaultRepo={defaultRepo}
          loading={loading}
          onSubmit={async (input) => {
            setRuleOpen(false);
            await onProposeRule(input);
          }}
          onCancel={() => setRuleOpen(false)}
        />
      ) : null}
    </section>
  );
}

import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { BookmarkPlus, Compass, Plus, ArrowRight } from 'lucide-react';
import type { Capabilities } from '../gen/converge/v1/auth_pb.js';
import { AutonomyTier, Priority } from '../gen/converge/v1/converge_pb.js';
import {
  MissionLane,
  MissionState,
  type MissionSummary,
  type MissionTemplate,
} from '../gen/converge/v1/mission_pb.js';
import { formatTimestamp } from '../api/client.js';

export interface CreateMissionInput {
  title: string;
  lane: MissionLane;
  tier: AutonomyTier;
  priority: Priority;
  team: string;
  tenantId: string;
  dataRegion: string;
  targetRepos: string[];
  initialPrompt: string;
  templateId: string;
}

export interface SaveTemplateInput {
  name: string;
  description: string;
  lane: MissionLane;
  defaultTier: AutonomyTier;
  targetRepos: string[];
  promptTemplate: string;
}

export interface MissionsViewProps {
  missions: MissionSummary[];
  templates: MissionTemplate[];
  capabilities?: Capabilities;
  defaultRegion: string;
  loading: boolean;
  onRefresh: () => void;
  onSelectMission: (missionId: string) => void;
  onCreateMission: (input: CreateMissionInput) => Promise<void>;
  onSaveTemplate: (input: SaveTemplateInput) => Promise<void>;
}

export function missionLaneLabel(lane: MissionLane): string {
  switch (lane) {
    case MissionLane.FAST:
      return 'FAST';
    case MissionLane.HIGH_ASSURANCE:
      return 'HIGH_ASSURANCE';
    case MissionLane.SPEC:
      return 'SPEC';
    default:
      return 'SPEC';
  }
}

export function missionStateLabel(state: MissionState): string {
  switch (state) {
    case MissionState.DRAFT:
      return 'DRAFT';
    case MissionState.CLARIFYING:
      return 'CLARIFYING';
    case MissionState.READY_FOR_BUILD:
      return 'READY_FOR_BUILD';
    case MissionState.PLAN_REVIEW:
      return 'PLAN_REVIEW';
    case MissionState.EXECUTING:
      return 'EXECUTING';
    case MissionState.REVIEWING:
      return 'REVIEWING';
    case MissionState.CONVERGED:
      return 'CONVERGED';
    case MissionState.ABORTED:
      return 'ABORTED';
    default:
      return 'UNKNOWN';
  }
}

export function missionTierLabel(tier: AutonomyTier): string {
  switch (tier) {
    case AutonomyTier.AUTONOMY_TIER_0_AUTOMATED:
      return 'Tier 0';
    case AutonomyTier.AUTONOMY_TIER_1_SCOPED:
      return 'Tier 1';
    case AutonomyTier.AUTONOMY_TIER_2_MULTI_REPO:
      return 'Tier 2';
    case AutonomyTier.AUTONOMY_TIER_3_HIGH_ASSURANCE:
      return 'Tier 3';
    default:
      return 'Tier 1';
  }
}

function stateTone(state: MissionState): string {
  switch (state) {
    case MissionState.CONVERGED:
      return 'ok';
    case MissionState.ABORTED:
      return 'danger';
    case MissionState.PLAN_REVIEW:
    case MissionState.REVIEWING:
      return 'warn';
    default:
      return 'neutral';
  }
}

export function MissionsView({
  missions,
  templates,
  capabilities,
  defaultRegion,
  loading,
  onRefresh,
  onSelectMission,
  onCreateMission,
  onSaveTemplate,
}: MissionsViewProps) {
  const [createOpen, setCreateOpen] = useState(false);
  const [templateOpen, setTemplateOpen] = useState(false);

  const [templateId, setTemplateId] = useState('');
  const [title, setTitle] = useState('');
  const [lane, setLane] = useState<MissionLane>(MissionLane.SPEC);
  const [tier, setTier] = useState<AutonomyTier>(AutonomyTier.AUTONOMY_TIER_1_SCOPED);
  const [priority, setPriority] = useState<Priority>(Priority.P2_PRODUCT);
  const [team, setTeam] = useState(capabilities?.readableTeams?.[0] ?? 'platform');
  const [tenantId, setTenantId] = useState('');
  const [targetReposRaw, setTargetReposRaw] = useState('');
  const [initialPrompt, setInitialPrompt] = useState('');

  const [tplName, setTplName] = useState('');
  const [tplDesc, setTplDesc] = useState('');
  const [tplLane, setTplLane] = useState<MissionLane>(MissionLane.SPEC);
  const [tplTier, setTplTier] = useState<AutonomyTier>(AutonomyTier.AUTONOMY_TIER_1_SCOPED);
  const [tplReposRaw, setTplReposRaw] = useState('');
  const [tplPrompt, setTplPrompt] = useState('');

  const createDlgRef = useRef<HTMLDialogElement>(null);
  const tplDlgRef = useRef<HTMLDialogElement>(null);

  const ids = {
    caption: useId(),
    createHint: useId(),
    createTitle: useId(),
    tplSelect: useId(),
    mTitle: useId(),
    mLane: useId(),
    mTier: useId(),
    mPrio: useId(),
    mTeam: useId(),
    mTenant: useId(),
    mRepos: useId(),
    mPrompt: useId(),
    saveTplTitle: useId(),
    tName: useId(),
    tDesc: useId(),
    tLane: useId(),
    tTier: useId(),
    tRepos: useId(),
    tPrompt: useId(),
  };

  useEffect(() => {
    const dlg = createDlgRef.current;
    if (!dlg) return;
    if (createOpen && !dlg.open && typeof dlg.showModal === 'function') {
      dlg.showModal();
    } else if (!createOpen && dlg.open && typeof dlg.close === 'function') {
      dlg.close();
    }
  }, [createOpen]);

  useEffect(() => {
    const dlg = tplDlgRef.current;
    if (!dlg) return;
    if (templateOpen && !dlg.open && typeof dlg.showModal === 'function') {
      dlg.showModal();
    } else if (!templateOpen && dlg.open && typeof dlg.close === 'function') {
      dlg.close();
    }
  }, [templateOpen]);

  const canCreate = capabilities?.canCreateMission !== false;
  const createHint = capabilities?.elevationHints?.['mission:create'] ?? '';

  function handleApplyTemplate(nextId: string) {
    setTemplateId(nextId);
    const tpl = templates.find((t) => t.id === nextId);
    if (!tpl) {
      return;
    }
    if (tpl.lane !== MissionLane.UNSPECIFIED) {
      setLane(tpl.lane);
    }
    if (tpl.defaultTier !== AutonomyTier.AUTONOMY_TIER_UNSPECIFIED) {
      setTier(tpl.defaultTier);
    }
    if (tpl.targetRepos.length > 0) {
      setTargetReposRaw(tpl.targetRepos.join(', '));
    }
    if (tpl.promptTemplate) {
      setInitialPrompt(tpl.promptTemplate);
    }
    if (!title.trim()) {
      setTitle(tpl.name);
    }
  }

  async function submitNewMission(e: FormEvent) {
    e.preventDefault();
    const repos = targetReposRaw
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    await onCreateMission({
      title: title.trim(),
      lane,
      tier,
      priority,
      team: team.trim(),
      tenantId: tenantId.trim(),
      dataRegion: defaultRegion === 'single-cell' ? '' : defaultRegion,
      targetRepos: repos,
      initialPrompt: initialPrompt.trim(),
      templateId,
    });
    setCreateOpen(false);
    setTitle('');
    setTemplateId('');
    setInitialPrompt('');
  }

  async function submitNewTemplate(e: FormEvent) {
    e.preventDefault();
    const repos = tplReposRaw
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean);
    await onSaveTemplate({
      name: tplName.trim(),
      description: tplDesc.trim(),
      lane: tplLane,
      defaultTier: tplTier,
      targetRepos: repos,
      promptTemplate: tplPrompt.trim(),
    });
    setTemplateOpen(false);
    setTplName('');
    setTplDesc('');
    setTplReposRaw('');
    setTplPrompt('');
  }

  return (
    <section aria-labelledby="missions-heading" className="card">
      <div className="filters-row">
        <div>
          <h1 id="missions-heading" className="page-heading">
            <Compass size={20} aria-hidden="true" /> Missions
          </h1>
          <p className="field-hint">
            Specification planning, context attachment, human gates, and execution convergence.
          </p>
        </div>
        <div className="action-row">
          <button type="button" className="btn" onClick={onRefresh} disabled={loading}>
            Refresh Missions
          </button>
          <button
            type="button"
            className="btn"
            disabled={!canCreate || loading}
            aria-describedby={!canCreate && createHint ? ids.createHint : undefined}
            onClick={() => setTemplateOpen(true)}
          >
            <BookmarkPlus size={16} aria-hidden="true" /> Save as Template
          </button>
          <button
            type="button"
            className="btn btn-primary"
            disabled={!canCreate || loading}
            aria-describedby={!canCreate && createHint ? ids.createHint : undefined}
            onClick={() => setCreateOpen(true)}
          >
            <Plus size={16} aria-hidden="true" /> New Mission
          </button>
        </div>
      </div>

      {!canCreate && createHint ? (
        <p id={ids.createHint} className="field-hint">
          {createHint}
        </p>
      ) : null}

      {missions.length === 0 ? (
        <p className="field-hint">No missions found in your current cell or tenant scope.</p>
      ) : (
        <div tabIndex={0} role="region" aria-labelledby={ids.caption} className="table-wrapper">
          <table className="studio-table">
            <caption id={ids.caption}>Scoped engineering missions</caption>
            <thead>
              <tr>
                <th scope="col">Title</th>
                <th scope="col">Lane</th>
                <th scope="col">State</th>
                <th scope="col">Tier</th>
                <th scope="col">Team</th>
                <th scope="col">Region</th>
                <th scope="col">Spec</th>
                <th scope="col">Spend</th>
                <th scope="col">Waiting On</th>
                <th scope="col">Updated</th>
                <th scope="col">Action</th>
              </tr>
            </thead>
            <tbody>
              {missions.map((m) => {
                const totalSpend = m.planningSpendCents + m.executionSpendCents;
                return (
                  <tr key={m.missionId}>
                    <th scope="row">{m.title}</th>
                    <td>{missionLaneLabel(m.lane)}</td>
                    <td>
                      <span className="pill" data-tone={stateTone(m.state)}>
                        {missionStateLabel(m.state)}
                      </span>
                    </td>
                    <td>{missionTierLabel(m.tier)}</td>
                    <td>
                      {m.team}
                      {m.tenantId ? ` / ${m.tenantId}` : ''}
                    </td>
                    <td>{m.dataRegion || 'local'}</td>
                    <td>
                      v{m.activeSpecVersion}
                      {m.activeSpecSha256 ? ` (${m.activeSpecSha256.slice(0, 7)})` : ''}
                    </td>
                    <td>{totalSpend}¢</td>
                    <td>{m.waitingOn || '—'}</td>
                    <td>{formatTimestamp(m.updatedAt)}</td>
                    <td>
                      <button
                        type="button"
                        className="btn btn-primary"
                        onClick={() => onSelectMission(m.missionId)}
                      >
                        Open <ArrowRight size={14} aria-hidden="true" />
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      <dialog
        ref={createDlgRef}
        aria-labelledby={ids.createTitle}
        onCancel={(e) => {
          e.preventDefault();
          setCreateOpen(false);
        }}
      >
        <h1 id={ids.createTitle} className="dialog-title">
          New Mission
        </h1>
        <form method="dialog" onSubmit={(e) => void submitNewMission(e)}>
          <div className="form-grid">
            <div className="field">
              <label htmlFor={ids.tplSelect}>Apply Template</label>
              <select
                id={ids.tplSelect}
                value={templateId}
                onChange={(e) => handleApplyTemplate(e.target.value)}
              >
                <option value="">None (blank mission)</option>
                {templates.map((tpl) => (
                  <option key={tpl.id} value={tpl.id}>
                    {tpl.name} ({missionLaneLabel(tpl.lane)})
                  </option>
                ))}
              </select>
            </div>
            <div className="field">
              <label htmlFor={ids.mTitle}>Title</label>
              <input
                id={ids.mTitle}
                type="text"
                value={title}
                onChange={(e) => setTitle(e.target.value)}
                required
              />
            </div>
            <div className="field">
              <label htmlFor={ids.mLane}>Lane</label>
              <select
                id={ids.mLane}
                value={lane}
                onChange={(e) => setLane(Number(e.target.value) as MissionLane)}
              >
                <option value={MissionLane.FAST}>FAST</option>
                <option value={MissionLane.SPEC}>SPEC</option>
                <option value={MissionLane.HIGH_ASSURANCE}>HIGH_ASSURANCE</option>
              </select>
            </div>
            <div className="field">
              <label htmlFor={ids.mTier}>Autonomy Tier</label>
              <select
                id={ids.mTier}
                value={tier}
                onChange={(e) => setTier(Number(e.target.value) as AutonomyTier)}
              >
                <option value={AutonomyTier.AUTONOMY_TIER_0_AUTOMATED}>Tier 0 Automated</option>
                <option value={AutonomyTier.AUTONOMY_TIER_1_SCOPED}>Tier 1 Scoped</option>
                <option value={AutonomyTier.AUTONOMY_TIER_2_MULTI_REPO}>Tier 2 Multi-Repo</option>
                <option value={AutonomyTier.AUTONOMY_TIER_3_HIGH_ASSURANCE}>Tier 3 High Assurance</option>
              </select>
            </div>
            <div className="field">
              <label htmlFor={ids.mPrio}>Priority</label>
              <select
                id={ids.mPrio}
                value={priority}
                onChange={(e) => setPriority(Number(e.target.value) as Priority)}
              >
                <option value={Priority.P0_SECURITY}>P0 Security</option>
                <option value={Priority.P1_FLEET}>P1 Fleet</option>
                <option value={Priority.P2_PRODUCT}>P2 Product</option>
              </select>
            </div>
            <div className="field">
              <label htmlFor={ids.mTeam}>Team</label>
              <input
                id={ids.mTeam}
                type="text"
                value={team}
                onChange={(e) => setTeam(e.target.value)}
                required
              />
            </div>
            <div className="field">
              <label htmlFor={ids.mTenant}>Tenant ID</label>
              <input
                id={ids.mTenant}
                type="text"
                value={tenantId}
                onChange={(e) => setTenantId(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor={ids.mRepos}>Target Repos (comma-separated)</label>
              <input
                id={ids.mRepos}
                type="text"
                value={targetReposRaw}
                onChange={(e) => setTargetReposRaw(e.target.value)}
                placeholder="github.com/org/api"
              />
            </div>
          </div>
          <div className="field">
            <label htmlFor={ids.mPrompt}>Initial Problem Statement</label>
            <textarea
              id={ids.mPrompt}
              rows={3}
              value={initialPrompt}
              onChange={(e) => setInitialPrompt(e.target.value)}
            />
          </div>
          <div className="dialog-actions">
            <button type="button" className="btn" onClick={() => setCreateOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={loading}>
              Create Mission
            </button>
          </div>
        </form>
      </dialog>

      <dialog
        ref={tplDlgRef}
        aria-labelledby={ids.saveTplTitle}
        onCancel={(e) => {
          e.preventDefault();
          setTemplateOpen(false);
        }}
      >
        <h1 id={ids.saveTplTitle} className="dialog-title">
          Save Mission Template
        </h1>
        <form method="dialog" onSubmit={(e) => void submitNewTemplate(e)}>
          <div className="form-grid">
            <div className="field">
              <label htmlFor={ids.tName}>Template Name</label>
              <input
                id={ids.tName}
                type="text"
                value={tplName}
                onChange={(e) => setTplName(e.target.value)}
                required
              />
            </div>
            <div className="field">
              <label htmlFor={ids.tDesc}>Description</label>
              <input
                id={ids.tDesc}
                type="text"
                value={tplDesc}
                onChange={(e) => setTplDesc(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor={ids.tLane}>Lane</label>
              <select
                id={ids.tLane}
                value={tplLane}
                onChange={(e) => setTplLane(Number(e.target.value) as MissionLane)}
              >
                <option value={MissionLane.FAST}>FAST</option>
                <option value={MissionLane.SPEC}>SPEC</option>
                <option value={MissionLane.HIGH_ASSURANCE}>HIGH_ASSURANCE</option>
              </select>
            </div>
            <div className="field">
              <label htmlFor={ids.tTier}>Default Tier</label>
              <select
                id={ids.tTier}
                value={tplTier}
                onChange={(e) => setTplTier(Number(e.target.value) as AutonomyTier)}
              >
                <option value={AutonomyTier.AUTONOMY_TIER_0_AUTOMATED}>Tier 0 Automated</option>
                <option value={AutonomyTier.AUTONOMY_TIER_1_SCOPED}>Tier 1 Scoped</option>
                <option value={AutonomyTier.AUTONOMY_TIER_2_MULTI_REPO}>Tier 2 Multi-Repo</option>
                <option value={AutonomyTier.AUTONOMY_TIER_3_HIGH_ASSURANCE}>Tier 3 High Assurance</option>
              </select>
            </div>
            <div className="field">
              <label htmlFor={ids.tRepos}>Target Repos (comma-separated)</label>
              <input
                id={ids.tRepos}
                type="text"
                value={tplReposRaw}
                onChange={(e) => setTplReposRaw(e.target.value)}
              />
            </div>
          </div>
          <div className="field">
            <label htmlFor={ids.tPrompt}>Prompt Template</label>
            <textarea
              id={ids.tPrompt}
              rows={3}
              value={tplPrompt}
              onChange={(e) => setTplPrompt(e.target.value)}
              required
            />
          </div>
          <div className="dialog-actions">
            <button type="button" className="btn" onClick={() => setTemplateOpen(false)}>
              Cancel
            </button>
            <button type="submit" className="btn btn-primary" disabled={loading}>
              Save Template
            </button>
          </div>
        </form>
      </dialog>
    </section>
  );
}

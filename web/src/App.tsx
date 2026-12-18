import { useCallback, useEffect, useRef, useState } from 'react';
import { AlertTriangle, RefreshCw, Shield } from 'lucide-react';
import type { CallerIdentity, ExplainAuthzResponse } from './gen/converge/v1/auth_pb.js';
import {
  RepoTaskSpec,
  WorkOrder,
  WorkOrderKind,
} from './gen/converge/v1/converge_pb.js';
import type {
  ActionInboxItem,
  CatalogRepo,
  FactorySummary,
  LeaseInfo,
  RunArtifact,
  RunDetail,
  RunDiff,
  RunEvent,
  RunSummary,
  VerifyAuditChainResponse,
} from './gen/converge/v1/studio_pb.js';
import { convergeClient, isSafeHttpUrl, parseStudioError } from './api/client.js';
import { ActionInboxView } from './components/ActionInboxView.js';
import { CatalogLeasesView } from './components/CatalogLeasesView.js';
import { LiveFloorView, type RunFilterState } from './components/LiveFloorView.js';
import {
  OperationsAuditView,
  type ExplainInput,
  type SubmitWorkOrderInput,
} from './components/OperationsAuditView.js';
import { RunWorkbench } from './components/RunWorkbench.js';

type NavTab = 'inbox' | 'floor' | 'catalog' | 'ops';

const TAB_TITLES: Record<NavTab, string> = {
  inbox: 'Action Inbox | Converge Studio',
  floor: 'Live Floor | Converge Studio',
  catalog: 'Catalog & Leases | Converge Studio',
  ops: 'Operations & Audit | Converge Studio',
};

export function App() {
  const [navTab, setNavTab] = useState<NavTab>('inbox');
  const [identity, setIdentity] = useState<CallerIdentity | undefined>();
  const [summary, setSummary] = useState<FactorySummary | undefined>();
  const [inbox, setInbox] = useState<ActionInboxItem[]>([]);
  const [runs, setRuns] = useState<RunSummary[]>([]);
  const [repos, setRepos] = useState<CatalogRepo[]>([]);
  const [leases, setLeases] = useState<LeaseInfo[]>([]);
  const [filters, setFilters] = useState<RunFilterState>({
    state: '',
    team: '',
    repoPath: '',
    dataRegion: '',
  });

  const [selectedDetail, setSelectedDetail] = useState<RunDetail | undefined>();
  const [selectedDiff, setSelectedDiff] = useState<RunDiff | undefined>();
  const [selectedArtifact, setSelectedArtifact] = useState<RunArtifact | undefined>();
  const [artifactError, setArtifactError] = useState('');
  const [streamEvents, setStreamEvents] = useState<RunEvent[]>([]);
  const [streaming, setStreaming] = useState(false);

  const [auditResult, setAuditResult] = useState<VerifyAuditChainResponse | undefined>();
  const [explainResult, setExplainResult] = useState<ExplainAuthzResponse | undefined>();
  const [lastSubmittedWorkflowId, setLastSubmittedWorkflowId] = useState<string | undefined>();

  const [loading, setLoading] = useState(false);
  const [errorBanner, setErrorBanner] = useState('');
  const [liveStatus, setLiveStatus] = useState('');

  const streamAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    document.title = TAB_TITLES[navTab];
  }, [navTab]);

  useEffect(() => {
    return () => {
      streamAbortRef.current?.abort();
    };
  }, []);

  const reportError = useCallback((err: unknown) => {
    const parsed = parseStudioError(err);
    const suffix = parsed.confirmationUrl ? ` Confirm at: ${parsed.confirmationUrl}` : '';
    setErrorBanner(`${parsed.message}${suffix}`);
  }, []);

  const bootstrap = useCallback(async () => {
    setLoading(true);
    setErrorBanner('');
    try {
      const [idRes, sumRes, inboxRes, runsRes, catRes, leaseRes] = await Promise.all([
        convergeClient.getCallerIdentity({}),
        convergeClient.getFactorySummary({}),
        convergeClient.listActionInbox({ limit: 50 }),
        convergeClient.listRuns({ pageSize: 50 }),
        convergeClient.listCatalogRepos({}),
        convergeClient.listLeases({}),
      ]);
      setIdentity(idRes.identity);
      setSummary(sumRes.summary);
      setInbox(inboxRes.items);
      setRuns(runsRes.runs);
      setRepos(catRes.repos);
      setLeases(leaseRes.leases);
      setLiveStatus('Converge Studio loaded.');
    } catch (err) {
      reportError(err);
    } finally {
      setLoading(false);
    }
  }, [reportError]);

  useEffect(() => {
    void bootstrap();
  }, [bootstrap]);

  const refreshRuns = useCallback(
    async (f: RunFilterState) => {
      setLoading(true);
      setErrorBanner('');
      try {
        const [sumRes, runsRes] = await Promise.all([
          convergeClient.getFactorySummary({}),
          convergeClient.listRuns({
            states: f.state ? [f.state] : [],
            team: f.team.trim(),
            repoPath: f.repoPath.trim(),
            dataRegion: f.dataRegion.trim(),
            pageSize: 50,
          }),
        ]);
        setSummary(sumRes.summary);
        setRuns(runsRes.runs);
        setLiveStatus(`Loaded ${runsRes.runs.length} workflow runs.`);
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [reportError],
  );

  const selectRun = useCallback(
    async (workflowId: string) => {
      setLoading(true);
      setErrorBanner('');
      setArtifactError('');
      setSelectedArtifact(undefined);
      setSelectedDiff(undefined);
      streamAbortRef.current?.abort();
      setStreaming(false);
      try {
        const res = await convergeClient.getRunDetail({ workflowId });
        setSelectedDetail(res.detail);
        setStreamEvents(res.detail?.recentEvents ?? []);
        setLiveStatus(`Opened workbench for ${workflowId}.`);
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [reportError],
  );

  const loadDiff = useCallback(
    async (workflowId: string) => {
      setErrorBanner('');
      try {
        const res = await convergeClient.getRunDiff({ workflowId, maxBytes: 131072 });
        setSelectedDiff(res.diff);
      } catch (err) {
        reportError(err);
      }
    },
    [reportError],
  );

  const loadArtifact = useCallback(async (workflowId: string, artifactId: string) => {
    setArtifactError('');
    setSelectedArtifact(undefined);
    try {
      const res = await convergeClient.getRunArtifact({ workflowId, artifactId });
      const art = res.artifact;
      if (!art || (art.contentType !== 'image/png' && art.contentType !== 'image/webp')) {
        setArtifactError(
          `Blocked non-raster artifact content type "${art?.contentType || 'unknown'}": only image/png and image/webp are allowed.`,
        );
        return;
      }
      setSelectedArtifact(art);
      setLiveStatus(`Loaded artifact ${art.name || artifactId}.`);
    } catch (err) {
      setArtifactError(parseStudioError(err).message);
    }
  }, []);

  const startStream = useCallback(
    async (workflowId: string, afterSeq: bigint) => {
      streamAbortRef.current?.abort();
      const ctrl = new AbortController();
      streamAbortRef.current = ctrl;
      setStreaming(true);
      try {
        for await (const msg of convergeClient.watchRunEvents(
          { workflowId, afterSeq },
          { signal: ctrl.signal },
        )) {
          if (msg.event) {
            const ev = msg.event;
            setStreamEvents((prev) =>
              prev.some((p) => p.seq === ev.seq) ? prev : [...prev, ev],
            );
          }
        }
      } catch (err) {
        if (!ctrl.signal.aborted) {
          reportError(err);
        }
      } finally {
        if (streamAbortRef.current === ctrl) {
          setStreaming(false);
        }
      }
    },
    [reportError],
  );

  const handleAbortTask = useCallback(
    async (workflowId: string, reason: string) => {
      setLoading(true);
      setErrorBanner('');
      try {
        await convergeClient.abortTask({ workflowId, reason });
        setLiveStatus(`Signaled abort for ${workflowId}.`);
        await refreshRuns(filters);
        await selectRun(workflowId);
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [filters, refreshRuns, reportError, selectRun],
  );

  const handleRedactContent = useCallback(
    async (targetId: string, reason: string) => {
      setLoading(true);
      setErrorBanner('');
      try {
        await convergeClient.redactMissionContent({ targetId, reason });
        setLiveStatus(`Redacted Class A operational content for ${targetId}.`);
        await refreshRuns(filters);
        await selectRun(targetId);
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [filters, refreshRuns, reportError, selectRun],
  );

  const handleSetControlFlags = useCallback(
    async (paused: boolean, autoMergePaused: boolean, reason: string) => {
      setLoading(true);
      setErrorBanner('');
      try {
        const res = await convergeClient.setControlFlags({ paused, autoMergePaused, reason });
        setSummary((prev) => (prev ? Object.assign(prev.clone(), { controlFlags: res.flags }) : prev));
        setLiveStatus('Updated global control flags.');
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [reportError],
  );

  const handleResetCanary = useCallback(
    async (reason: string) => {
      setLoading(true);
      setErrorBanner('');
      try {
        await convergeClient.resetCanaryCircuit({ reason });
        setSummary((prev) => (prev ? Object.assign(prev.clone(), { canaryCircuitOpen: false }) : prev));
        setLiveStatus('Canary circuit breaker reset.');
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [reportError],
  );

  const handleVerifyAudit = useCallback(
    async (date: string, maxRecords: number) => {
      setLoading(true);
      setErrorBanner('');
      try {
        const res = await convergeClient.verifyAuditChain({ date, maxRecords });
        setAuditResult(res);
        setLiveStatus(
          res.valid
            ? `Verified WORM audit chain (${res.recordsChecked} records).`
            : `Audit chain verification failed: ${res.firstError}`,
        );
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [reportError],
  );

  const handleExplainAuthz = useCallback(
    async (input: ExplainInput) => {
      setLoading(true);
      setErrorBanner('');
      try {
        const res = await convergeClient.explainAuthz(input);
        setExplainResult(res);
        setLiveStatus(`Policy explain returned ${res.allowed ? 'ALLOWED' : 'DENIED'}.`);
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [reportError],
  );

  const handleSubmitWorkOrder = useCallback(
    async (input: SubmitWorkOrderInput) => {
      setLoading(true);
      setErrorBanner('');
      try {
        const res = await convergeClient.submitWorkOrder({
          spec: {
            case: 'task',
            value: new RepoTaskSpec({
              repoPath: input.repoPath,
              effectiveTier: input.tier,
              codemodOnly: input.codemodOnly,
              command: input.command,
              order: new WorkOrder({
                kind: WorkOrderKind.TICKET,
                tier: input.tier,
                priority: input.priority,
                team: input.team,
                tenantId: input.tenantId,
                dataRegion: input.dataRegion,
                targetRepos: [input.repoPath],
                intentSummary: input.intentSummary,
                sourceRef: input.sourceRef,
                allowAutoMerge: input.allowAutoMerge,
              }),
            }),
          },
        });
        setLastSubmittedWorkflowId(res.workflowId);
        setLiveStatus(`Submitted workflow ${res.workflowId}.`);
        await refreshRuns(filters);
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [filters, refreshRuns, reportError],
  );

  const handleSearchCatalog = useCallback(
    async (query: string) => {
      setLoading(true);
      setErrorBanner('');
      try {
        const [catRes, leaseRes] = await Promise.all([
          convergeClient.listCatalogRepos({ query }),
          convergeClient.listLeases({}),
        ]);
        setRepos(catRes.repos);
        setLeases(leaseRes.leases);
      } catch (err) {
        reportError(err);
      } finally {
        setLoading(false);
      }
    },
    [reportError],
  );

  const flags = summary?.controlFlags;
  const identityLabel = identity ? `${identity.email || identity.id || 'anonymous'} (${identity.globalRoles[0] || 'scoped'})` : 'Unauthenticated';
  const regionLabel = identity?.cellRegion || 'single-cell';
  const refreshUrl = identity?.sessionRefreshUrl ?? '';
  const showWorkbench = (navTab === 'inbox' || navTab === 'floor') && Boolean(selectedDetail);

  return (
    <div className="studio-shell">
      <a href="#main-content" className="skip-link visually-hidden">
        Skip to main content
      </a>

      <header className="studio-header">
        <div className="brand-row">
          <Shield size={22} aria-hidden="true" />
          <p className="brand-title">Converge Studio</p>
        </div>

        <div className="header-pills">
          <span id="region-pill" className="pill">
            Region: {regionLabel}
          </span>
          <span className="pill" data-tone={flags?.paused ? 'danger' : 'ok'}>
            Factory: {flags?.paused ? 'Paused' : 'Active'}
          </span>
          <span className="pill" data-tone={flags?.autoMergePaused ? 'warn' : 'ok'}>
            Auto-Merge: {flags?.autoMergePaused ? 'Paused' : 'Enabled'}
          </span>
          <span className="pill" data-tone={summary?.canaryCircuitOpen ? 'danger' : 'ok'}>
            Canary: {summary?.canaryCircuitOpen ? 'Tripped' : 'Healthy'}
          </span>
          <span className="pill">Leases: {leases.length}</span>
          <span id="identity-pill" className="pill">
            {identityLabel}
          </span>
          {isSafeHttpUrl(refreshUrl) ? (
            <a id="refresh-roles-link" href={refreshUrl} className="btn">
              <RefreshCw size={14} aria-hidden="true" /> Refresh roles
            </a>
          ) : null}
        </div>
      </header>

      <nav aria-label="Primary" className="studio-nav">
        {(
          [
            ['inbox', `Action Inbox (${inbox.length})`],
            ['floor', 'Live Floor'],
            ['catalog', 'Catalog & Leases'],
            ['ops', 'Operations & Audit'],
          ] as const
        ).map(([id, label]) => (
          <button
            key={id}
            type="button"
            className="nav-btn"
            aria-current={navTab === id ? 'page' : undefined}
            onClick={() => setNavTab(id)}
          >
            {label}
          </button>
        ))}
      </nav>

      <div role="status" aria-live="polite" className="visually-hidden">
        {liveStatus}
      </div>

      <main id="main-content" tabIndex={-1} className="studio-main">
        {errorBanner ? (
          <div role="alert" className="alert-banner">
            <AlertTriangle size={18} aria-hidden="true" />
            <span>{errorBanner}</span>
          </div>
        ) : null}

        {navTab === 'inbox' ? (
          <div className={showWorkbench ? 'split-workbench has-selection' : 'split-workbench'}>
            <ActionInboxView
              items={inbox}
              loading={loading}
              onSelectRun={(wfId) => void selectRun(wfId)}
              onRefresh={() => void bootstrap()}
            />
            {showWorkbench ? (
              <RunWorkbench
                detail={selectedDetail}
                diff={selectedDiff}
                artifact={selectedArtifact}
                artifactError={artifactError}
                events={streamEvents}
                streaming={streaming}
                auditResult={auditResult}
                capabilities={identity?.capabilities}
                loading={loading}
                onClose={() => {
                  streamAbortRef.current?.abort();
                  setSelectedDetail(undefined);
                }}
                onLoadDiff={(wfId) => void loadDiff(wfId)}
                onLoadArtifact={(wfId, artId) => void loadArtifact(wfId, artId)}
                onStartStream={(wfId, afterSeq) => void startStream(wfId, afterSeq)}
                onVerifyAudit={() => void handleVerifyAudit('', 100)}
                onAbortTask={handleAbortTask}
                onRedactContent={handleRedactContent}
              />
            ) : null}
          </div>
        ) : null}

        {navTab === 'floor' ? (
          <div className={showWorkbench ? 'split-workbench has-selection' : 'split-workbench'}>
            <LiveFloorView
              summary={summary}
              runs={runs}
              selectedWorkflowId={selectedDetail?.summary?.workflowId ?? ''}
              filters={filters}
              loading={loading}
              onFiltersChange={setFilters}
              onApplyFilters={() => void refreshRuns(filters)}
              onSelectRun={(wfId) => void selectRun(wfId)}
            />
            {showWorkbench ? (
              <RunWorkbench
                detail={selectedDetail}
                diff={selectedDiff}
                artifact={selectedArtifact}
                artifactError={artifactError}
                events={streamEvents}
                streaming={streaming}
                auditResult={auditResult}
                capabilities={identity?.capabilities}
                loading={loading}
                onClose={() => {
                  streamAbortRef.current?.abort();
                  setSelectedDetail(undefined);
                }}
                onLoadDiff={(wfId) => void loadDiff(wfId)}
                onLoadArtifact={(wfId, artId) => void loadArtifact(wfId, artId)}
                onStartStream={(wfId, afterSeq) => void startStream(wfId, afterSeq)}
                onVerifyAudit={() => void handleVerifyAudit('', 100)}
                onAbortTask={handleAbortTask}
                onRedactContent={handleRedactContent}
              />
            ) : null}
          </div>
        ) : null}

        {navTab === 'catalog' ? (
          <CatalogLeasesView
            repos={repos}
            leases={leases}
            loading={loading}
            onSearchCatalog={(q) => void handleSearchCatalog(q)}
          />
        ) : null}

        {navTab === 'ops' ? (
          <OperationsAuditView
            paused={Boolean(flags?.paused)}
            autoMergePaused={Boolean(flags?.autoMergePaused)}
            canaryCircuitOpen={Boolean(summary?.canaryCircuitOpen)}
            capabilities={identity?.capabilities}
            auditResult={auditResult}
            explainResult={explainResult}
            lastSubmittedWorkflowId={lastSubmittedWorkflowId}
            loading={loading}
            onSetControlFlags={handleSetControlFlags}
            onResetCanary={handleResetCanary}
            onVerifyAudit={handleVerifyAudit}
            onExplainAuthz={handleExplainAuthz}
            onSubmitWorkOrder={handleSubmitWorkOrder}
          />
        ) : null}
      </main>
    </div>
  );
}

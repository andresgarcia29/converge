import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page, type Route } from '@playwright/test';

function encodeConnectFrame(flags: number, payload: unknown): Buffer {
  const json = Buffer.from(JSON.stringify(payload), 'utf8');
  const header = Buffer.alloc(5);
  header.writeUInt8(flags, 0);
  header.writeUInt32BE(json.length, 1);
  return Buffer.concat([header, json]);
}

function attachRuntimeWatchers(page: Page) {
  const pageErrors: string[] = [];
  const consoleErrors: string[] = [];
  page.on('pageerror', (e) => pageErrors.push(e.message));
  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      consoleErrors.push(msg.text());
    }
  });
  return { pageErrors, consoleErrors };
}

async function assertZeroBrowserStorage(page: Page) {
  const storage = await page.evaluate(async () => {
    const idb = typeof indexedDB?.databases === 'function' ? await indexedDB.databases() : [];
    return {
      local: window.localStorage.length,
      session: window.sessionStorage.length,
      indexedDbCount: idb.length,
    };
  });
  expect(storage).toEqual({ local: 0, session: 0, indexedDbCount: 0 });
}

async function assertWcag22Aa(page: Page) {
  const results = await new AxeBuilder({
    page: page as unknown as ConstructorParameters<typeof AxeBuilder>[0]['page'],
  })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
    .analyze();
  expect(results.violations).toEqual([]);
}

test('missions workspace lifecycle: template creation, watch stream, clarification, DLP/drift sources, flight check, approve plan, review/steer, and manual forge merge fallback', async ({
  page,
}) => {
  const watchers = attachRuntimeWatchers(page);
  const nowIso = '2026-12-18T05:00:00Z';

  let currentMissionState = 'MISSION_STATE_DRAFT';
  const recordedPayloads: Record<string, unknown> = {};

  const missionSummary = () => ({
    missionId: 'mission-e2e-1',
    dataRegion: 'us-central1',
    team: 'platform',
    tenantId: 'hosp-a',
    visibility: 'team_scoped',
    lane: 'MISSION_LANE_HIGH_ASSURANCE',
    state: currentMissionState,
    tier: 'AUTONOMY_TIER_3_HIGH_ASSURANCE',
    priority: 'PRIORITY_P1_FLEET',
    title: 'Rotate OAuth Signing Keys',
    targetRepos: ['github.com/org/api'],
    waitingOn: 'clarification',
    activeSpecVersion: 1,
    activeSpecSha256: 'sha256spec0001',
    workflowId: 'wf-mission-e2e-1',
    createdBy: 'alice@example.com',
    planningSpendCents: 10,
    executionSpendCents: 0,
    createdAt: nowIso,
    updatedAt: nowIso,
  });

  const missionDetail = {
    summary: missionSummary(),
    sources: [],
    specVersions: [
      {
        missionId: 'mission-e2e-1',
        version: 1,
        specSha256: 'sha256spec0001',
        draft: {
          problemStatement: 'Rotate signing keys across auth services.',
          nonGoals: ['Legacy XML tokens'],
          constraints: ['Dual-key overlap 24h'],
          targetRepos: ['github.com/org/api'],
          specSha256: 'sha256spec0001',
          frozen: false,
        },
        plan: {
          effectiveTier: 'AUTONOMY_TIER_3_HIGH_ASSURANCE',
          requiresHumanPlanAck: true,
          estimatedSpendCentsUsd: 200,
          steps: [
            {
              stepId: 'step-1',
              repoPath: 'github.com/org/api',
              requiredProofKinds: ['test', 'ci'],
              summary: 'Roll new JWKS key pair',
            },
          ],
          criteria: [
            {
              id: 'crit-1',
              description: 'All auth unit tests pass',
              requiredProofKinds: ['test', 'ci'],
            },
          ],
        },
        authorActor: 'alice@example.com',
      },
    ],
    messages: [
      {
        id: 'msg-1',
        missionId: 'mission-e2e-1',
        seq: '1',
        role: 'planner',
        actor: 'converge-planner',
        bodyMarkdown: 'Drafted initial JWKS rotation plan.',
        clarifications: [
          {
            id: 'q-overlap',
            prompt: 'Key overlap window?',
            options: [
              { id: 'opt-24h', label: '24 hours', description: 'Safe cache TTL', recommended: true },
              { id: 'opt-1h', label: '1 hour', description: 'Aggressive' },
            ],
          },
        ],
        createdAt: nowIso,
      },
    ],
    reviewThreads: [],
    runs: [
      {
        workflowId: 'wf-mission-e2e-1/task-1',
        runId: 'run-1',
        repoPath: 'github.com/org/api',
        state: 'REVIEWING',
        headSha: 'headsha-99',
        dataRegion: 'us-central1',
      },
    ],
  };

  await page.route('**/converge.v1.ConvergeService/*', async (route: Route) => {
    const method = route.request().url().split('/').pop() ?? '';
    let reqJson: Record<string, unknown> | null = null;
    if (method !== 'WatchMission' && method !== 'WatchRunEvents') {
      reqJson = route.request().postDataJSON() as Record<string, unknown> | null;
    }

    switch (method) {
      case 'GetCallerIdentity':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            identity: {
              id: 'bob@example.com',
              email: 'bob@example.com',
              name: 'Bob Reviewer',
              kind: 'PRINCIPAL_KIND_HUMAN',
              channel: 'CALLER_CHANNEL_WEB_INTERACTIVE',
              authMode: 'gateway-sso',
              globalRoles: ['platform-admin'],
              cellRegion: 'us-central1',
              capabilities: {
                canCreateMission: true,
                canChat: true,
                canSubmitTask: true,
                canSteerTask: true,
                canAbortTask: true,
                canApprovePlan: true,
                canMergeChange: true,
                canFleetRollout: true,
                canWriteFlags: true,
                canResetCanary: true,
                canVerifyAudit: true,
                canExplainAuthz: true,
                canRedactContent: true,
                interactiveWebSession: true,
                readableTeams: ['platform'],
              },
            },
          }),
        });
      case 'GetFactorySummary':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ summary: { totalRuns: 0, controlFlags: { paused: false } } }),
        });
      case 'ListActionInbox':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ items: [] }) });
      case 'ListRuns':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) });
      case 'ListCatalogRepos':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ repos: [] }) });
      case 'ListLeases':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ leases: [] }) });
      case 'ListMissions':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ missions: [] }) });
      case 'ListTemplates':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            templates: [
              {
                id: 'tpl-jwks',
                name: 'Rotate OAuth Signing Keys',
                description: 'Standard rotation workflow',
                lane: 'MISSION_LANE_HIGH_ASSURANCE',
                defaultTier: 'AUTONOMY_TIER_3_HIGH_ASSURANCE',
                targetRepos: ['github.com/org/api'],
                promptTemplate: 'Rotate JWKS keys safely with 24h overlap.',
              },
            ],
          }),
        });
      case 'CreateMission':
        recordedPayloads.createMission = reqJson;
        currentMissionState = 'MISSION_STATE_CLARIFYING';
        missionDetail.summary = missionSummary();
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ detail: missionDetail }),
        });
      case 'WatchMission':
        return route.fulfill({
          status: 200,
          contentType: 'application/connect+json',
          body: Buffer.concat([
            encodeConnectFrame(0, {
              message: {
                id: 'msg-stream-2',
                missionId: 'mission-e2e-1',
                seq: '2',
                role: 'system',
                actor: 'converge-mission',
                bodyMarkdown: 'Live WatchMission stream connected.',
                createdAt: nowIso,
              },
              summary: missionSummary(),
            }),
            encodeConnectFrame(2, {}),
          ]),
        });
      case 'SendMissionChat':
        recordedPayloads.sendChat = reqJson;
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            message: {
              id: 'msg-3',
              missionId: 'mission-e2e-1',
              seq: '3',
              role: 'human',
              actor: 'bob@example.com',
              bodyMarkdown: String(reqJson?.bodyMarkdown ?? ''),
              createdAt: nowIso,
            },
            plannerReply: {
              id: 'msg-4',
              missionId: 'mission-e2e-1',
              seq: '4',
              role: 'planner',
              actor: 'converge-planner',
              bodyMarkdown: 'Updated constraints with staged rollout.',
              createdAt: nowIso,
            },
            summary: missionSummary(),
          }),
        });
      case 'AnswerClarification':
        recordedPayloads.answerClarification = reqJson;
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ detail: missionDetail }),
        });
      case 'AttachMissionSource':
        if (String(reqJson?.content ?? '').includes('MSH|')) {
          return route.fulfill({
            status: 400,
            contentType: 'application/json',
            body: JSON.stringify({
              code: 'invalid_argument',
              message: 'ingest: dlp rejected source content (hl7_msh)',
            }),
          });
        }
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            source: {
              id: 'src-e2e-1',
              missionId: 'mission-e2e-1',
              kind: 'design_spec',
              canonicalUri: 'https://docs.example.com/jwks',
              externalRevision: 'v3',
              contentSha256: 'abc999def000',
              title: String(reqJson?.title ?? 'JWKS RFC'),
              sanitizedSummary: '24h key overlap specification.',
              driftDetected: true,
              fetchedBy: 'bob@example.com',
              fetchedAt: nowIso,
            },
          }),
        });
      case 'PreviewWorkOrder':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            specSha256: 'sha256spec0001',
            factorySpec: {
              concurrency: 4,
              order: {
                runId: 'run-mission-e2e-1',
                intentSummary: 'Rotate JWKS keys',
              },
              plan: {
                requiresHumanPlanAck: true,
                dag: [{ repoPath: 'github.com/org/api', requiredProofKinds: ['test', 'ci'] }],
              },
            },
          }),
        });
      case 'ApprovePlan':
        recordedPayloads.approvePlan = reqJson;
        currentMissionState = 'MISSION_STATE_EXECUTING';
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ summary: missionSummary(), workflowId: 'wf-mission-e2e-1' }),
        });
      case 'CreateReviewThread':
        recordedPayloads.createReviewThread = reqJson;
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            thread: {
              id: 'th-e2e-1',
              missionId: 'mission-e2e-1',
              workflowId: 'wf-mission-e2e-1/task-1',
              anchorKind: String(reqJson?.anchorKind ?? 'diff'),
              anchorRef: String(reqJson?.anchorRef ?? 'jwks.go:18'),
              authorActor: 'bob@example.com',
              body: String(reqJson?.body ?? ''),
              status: 'open',
              createdAt: nowIso,
            },
          }),
        });
      case 'SteerTask':
        recordedPayloads.steerTask = reqJson;
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ workflowId: 'wf-mission-e2e-1/task-1', runId: 'mission-e2e-1-steer' }),
        });
      case 'ApproveAndMerge':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            merged: false,
            requiresManualForgeMerge: true,
            changeUrl: 'https://github.com/org/api/pull/99',
            message: 'CODEOWNERS policy requires forge approval.',
            summary: missionSummary(),
          }),
        });
      default:
        return route.fulfill({ status: 404, contentType: 'application/json', body: JSON.stringify({ code: 'not_found', message: `unmocked ${method}` }) });
    }
  });

  const response = await page.goto('/');
  expect(response?.headers()['content-security-policy']).toContain("require-trusted-types-for 'script'");
  await page.getByRole('button', { name: /Missions/i }).click();
  await expect(page.getByRole('heading', { name: 'Missions' })).toBeVisible();
  await assertWcag22Aa(page);

  // 1. Open New Mission dialog, apply template, submit.
  await page.getByRole('button', { name: 'New Mission' }).click();
  const newDlg = page.getByRole('dialog', { name: 'New Mission' });
  await expect(newDlg).toBeVisible();
  await assertWcag22Aa(page);
  await newDlg.getByLabel('Apply Template').selectOption('tpl-jwks');
  await expect(newDlg.getByLabel('Title')).toHaveValue('Rotate OAuth Signing Keys');
  await newDlg.getByRole('button', { name: 'Create Mission' }).click();
  expect(recordedPayloads.createMission).toMatchObject({
    title: 'Rotate OAuth Signing Keys',
    templateId: 'tpl-jwks',
  });

  // 2. MissionWorkspace opens with WatchMission streamed message + Clarification card + Spec Chat.
  await expect(page.getByText('Live WatchMission stream connected.')).toBeVisible();
  await page.getByRole('radio', { name: /24 hours/i }).check();
  await page.getByRole('button', { name: 'Submit Answer' }).click();
  expect(recordedPayloads.answerClarification).toMatchObject({
    questionId: 'q-overlap',
    selectedOptionId: 'opt-24h',
  });
  await page.getByLabel('Send Specification Message').fill('Confirm dual-key verification.');
  await page.getByRole('button', { name: 'Send Chat' }).click();
  await expect(page.getByText('Updated constraints with staged rollout.')).toBeVisible();
  await assertWcag22Aa(page);

  // 3. Sources tab: DLP error banner on HL7 MSH| and Drift detected pill on valid upload.
  await page.getByRole('tab', { name: 'Sources' }).click();
  await page.getByLabel('Source Kind').selectOption('upload');
  await page.getByLabel('Source Title').fill('Bad PHI');
  await page.getByLabel('Manual Upload / Inline Context').fill('MSH|^~\\&|APP|FAC|123');
  await page.getByRole('button', { name: 'Attach Source' }).click();
  await expect(page.getByRole('alert')).toContainText('dlp rejected source content');

  await page.getByLabel('Source Kind').selectOption('design_spec');
  await page.getByLabel('Source Title').fill('JWKS RFC');
  await page.getByLabel('Manual Upload / Inline Context').fill('24h key overlap.');
  await page.getByRole('button', { name: 'Attach Source' }).click();
  await expect(page.getByText('Drift detected')).toBeVisible();
  await assertWcag22Aa(page);

  // 4. Plan & Flight Check tab + Approve Plan native ConfirmDialog.
  await page.getByRole('tab', { name: 'Plan & Flight Check' }).click();
  await page.getByRole('button', { name: 'Run Flight Check' }).click();
  await expect(page.getByText(/run-mission-e2e-1/)).toBeVisible();
  await assertWcag22Aa(page);

  await page.getByRole('button', { name: 'Approve Plan' }).click();
  const approveDlg = page.getByRole('dialog', { name: 'Approve Mission Execution Plan' });
  await expect(approveDlg).toBeVisible();
  await assertWcag22Aa(page);
  await approveDlg.getByRole('button', { name: 'Confirm Approve Plan' }).click();
  expect(recordedPayloads.approvePlan).toMatchObject({
    missionId: 'mission-e2e-1',
    expectedSpecSha256: 'sha256spec0001',
  });

  // 5. Review & Steering tab: CreateReviewThread, SteerTask, and Approve & Merge manual fallback.
  await page.getByRole('tab', { name: 'Review & Steering' }).click();
  await page.getByLabel('Anchor Ref').fill('jwks.go:18');
  await page.getByRole('textbox', { name: 'Comment', exact: true }).fill('Verify clock skew handling');
  await page.getByRole('button', { name: 'Add Review Thread' }).click();
  await expect(page.getByText('Verify clock skew handling')).toBeVisible();

  await page.getByLabel('Fix Instructions').fill('Add clock skew tolerance test');
  await page.getByRole('button', { name: 'Send Steer Instructions' }).click();
  expect(recordedPayloads.steerTask).toMatchObject({
    expectedHeadSha: 'headsha-99',
    instructions: 'Add clock skew tolerance test',
  });
  await assertWcag22Aa(page);

  await page.getByRole('button', { name: /Approve & Merge/i }).click();
  const mrLink = page.getByRole('link', { name: /Open MR/i });
  await expect(mrLink).toHaveAttribute('href', 'https://github.com/org/api/pull/99');

  expect(watchers.pageErrors).toEqual([]);
  expect(watchers.consoleErrors.filter((m) => !m.includes('status of 400'))).toEqual([]);
  await assertZeroBrowserStorage(page);
});

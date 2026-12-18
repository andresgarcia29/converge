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

const tinyPngBase64 = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==';

async function installPhase4Mocks(page: Page, opts?: { specContributor?: boolean }) {
  const nowIso = '2026-12-18T10:00:00Z';
  const recorded: Record<string, unknown> = {};

  await page.route('**/converge.v1.ConvergeService/*', async (route: Route) => {
    const method = route.request().url().split('/').pop() ?? '';
    let reqJson: Record<string, unknown> | null = null;
    if (method !== 'WatchRunEvents' && method !== 'WatchMission') {
      reqJson = route.request().postDataJSON() as Record<string, unknown> | null;
    }

    switch (method) {
      case 'GetCallerIdentity':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            identity: {
              id: opts?.specContributor ? 'spec@example.com' : 'eng@example.com',
              email: opts?.specContributor ? 'spec@example.com' : 'eng@example.com',
              name: opts?.specContributor ? 'Spec Contributor' : 'Platform Engineer',
              kind: 'PRINCIPAL_KIND_HUMAN',
              channel: 'CALLER_CHANNEL_WEB_INTERACTIVE',
              authMode: 'gateway-sso',
              globalRoles: opts?.specContributor ? [] : ['platform-admin'],
              scopedRoles: opts?.specContributor
                ? { 'team:platform': 'spec-contributor' }
                : { 'team:platform': 'engineer' },
              cellRegion: 'us-central1',
              capabilities: {
                canCreateMission: true,
                canChat: true,
                canSubmitTask: !opts?.specContributor,
                canSteerTask: !opts?.specContributor,
                canAbortTask: !opts?.specContributor,
                canApprovePlan: !opts?.specContributor,
                canMergeChange: !opts?.specContributor,
                canProposeRule: !opts?.specContributor,
                canFleetRollout: !opts?.specContributor,
                canVerifyAudit: true,
                canExplainAuthz: true,
                interactiveWebSession: true,
                readableTeams: ['platform'],
                elevationHints: opts?.specContributor
                  ? {
                      'rule:propose': 'Requires engineer role on team:platform',
                      'task:steer': 'Requires engineer role on team:platform',
                      'plan:approve': 'Requires lead role',
                      'change:merge': 'Requires lead role',
                    }
                  : {},
              },
            },
          }),
        });
      case 'GetFactorySummary':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ summary: { totalRuns: 1, controlFlags: { paused: false } } }),
        });
      case 'ListActionInbox':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            items: [
              {
                run: {
                  workflowId: 'wf-phase4-1',
                  runId: 'run-p4-1',
                  missionId: 'mission-p4-1',
                  repoPath: 'github.com/org/api',
                  state: 'ESCALATED',
                  dataRegion: 'us-central1',
                  team: 'platform',
                  headSha: 'head-p4',
                  previewUrl: 'https://preview.example.com/wf-phase4-1',
                  updatedAt: nowIso,
                },
                requiredAction: 'steer_or_escalate',
                waitingOn: 'engineer',
                since: nowIso,
              },
            ],
          }),
        });
      case 'ListRuns':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ runs: [] }) });
      case 'ListCatalogRepos':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ repos: [] }) });
      case 'ListLeases':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ leases: [] }) });
      case 'ListMissions':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            missions: [
              {
                missionId: 'mission-p4-1',
                title: 'UI Visual Alignment',
                lane: 'MISSION_LANE_SPEC',
                state: 'MISSION_STATE_PLAN_REVIEW',
                tier: 'AUTONOMY_TIER_1_SCOPED',
                team: 'platform',
                dataRegion: 'us-central1',
                activeSpecVersion: 1,
                updatedAt: nowIso,
              },
            ],
          }),
        });
      case 'ListTemplates':
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ templates: [] }) });
      case 'GetMissionDetail':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            detail: {
              summary: {
                missionId: 'mission-p4-1',
                title: 'UI Visual Alignment',
                lane: 'MISSION_LANE_SPEC',
                state: 'MISSION_STATE_PLAN_REVIEW',
                tier: 'AUTONOMY_TIER_1_SCOPED',
                team: 'platform',
                dataRegion: 'us-central1',
                activeSpecVersion: 1,
                updatedAt: nowIso,
              },
              messages: [],
              sources: [],
              specVersions: [],
              reviewThreads: [],
              runs: [],
            },
          }),
        });
      case 'WatchMission':
        return route.fulfill({
          status: 200,
          contentType: 'application/connect+json',
          body: encodeConnectFrame(2, {}),
        });
      case 'GetRunDetail':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            detail: {
              summary: {
                workflowId: 'wf-phase4-1',
                runId: 'run-p4-1',
                missionId: 'mission-p4-1',
                repoPath: 'github.com/org/api',
                state: 'ESCALATED',
                headSha: 'head-p4',
                previewUrl: 'https://preview.example.com/wf-phase4-1',
                dataRegion: 'us-central1',
                team: 'platform',
              },
            },
          }),
        });
      case 'GetRunDiff':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ diff: { workflowId: 'wf-phase4-1', files: [] } }),
        });
      case 'GetRunArtifact':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            artifact: {
              workflowId: 'wf-phase4-1',
              artifactId: String(reqJson?.artifactId ?? 'preview-shot'),
              name: `${String(reqJson?.artifactId ?? 'preview-shot')}.png`,
              contentType: 'image/png',
              data: tinyPngBase64,
              sha256: 'sha-p4',
              createdAt: nowIso,
            },
          }),
        });
      case 'CreateReviewThread':
        recorded.reviewThread = reqJson;
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ thread: { id: 'th-p4' } }) });
      case 'SteerTask':
        recorded.steerTask = reqJson;
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ workflowId: 'wf-phase4-1' }) });
      case 'ProposeFactoryRule':
        recorded.proposeRule = reqJson;
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            changeId: '77',
            changeUrl: 'https://github.com/org/api/pull/77',
            branch: 'converge/rule-77',
            rulePath: '.converge/rules/button-contrast.md',
          }),
        });
      case 'EscalateRun':
        recorded.escalateRun = reqJson;
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            newWorkflowId: 'wf-phase4-1-pro',
            newRunId: 'run-p4-1-pro',
            appliedRung: { id: 'pro', label: 'Reasoning Tier Model', driver: 'pi', model: 'gemini-2.5-pro' },
            effectiveBudgetCentsUsd: 500,
          }),
        });
      default:
        return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
    }
  });

  return recorded;
}

test('engineer uses visual comparator annotation steering, Save as Factory Rule, and EscalateRun cleanly', async ({
  page,
}) => {
  const watchers = attachRuntimeWatchers(page);
  const recorded = await installPhase4Mocks(page, { specContributor: false });

  const response = await page.goto('/');
  expect(response?.headers()['content-security-policy']).toContain("require-trusted-types-for 'script'");

  await page.getByRole('button', { name: /Open Workbench/i }).click();
  await page.getByRole('tab', { name: 'Artifacts' }).click();

  await page.getByRole('button', { name: 'Load Artifact' }).click();
  await page.getByLabel('Design Spec ID (PNG/WebP)').fill('design-spec-1');
  await page.getByRole('button', { name: 'Load Design Spec' }).click();
  await expect(page.getByRole('img', { name: /pinned design spec/i })).toBeVisible();
  const comparator = page.getByRole('region', { name: /Visual comparator/i });
  await expect(comparator.getByRole('link', { name: /Open Live Preview/i })).toHaveAttribute(
    'href',
    'https://preview.example.com/wf-phase4-1',
  );
  await assertWcag22Aa(page);

  await page.getByLabel('Pin X (%)').fill('35');
  await page.getByLabel('Pin Y (%)').fill('40');
  await page.getByRole('button', { name: 'Place Pin' }).click();
  await page.getByLabel('Screenshot Annotation / Fix Note').fill('Increase contrast on primary CTA');
  await page.getByLabel('Also steer active task').check();
  await page.getByRole('button', { name: 'Annotate Screenshot' }).click();
  await expect.poll(() => recorded.reviewThread).toMatchObject({
    missionId: 'mission-p4-1',
    anchorKind: 'screenshot',
    anchorRef: 'preview-shot@x=35,y=40',
    body: 'Increase contrast on primary CTA',
  });
  await expect.poll(() => recorded.steerTask).toMatchObject({
    missionId: 'mission-p4-1',
    workflowId: 'wf-phase4-1',
    expectedHeadSha: 'head-p4',
  });

  // Save as Factory Rule -> ProposeFactoryRule
  await page.getByRole('button', { name: 'Save as Factory Rule' }).click();
  const ruleDlg = page.getByRole('dialog', { name: 'Save as Factory Rule' });
  await expect(ruleDlg).toBeVisible();
  await assertWcag22Aa(page);
  await ruleDlg.getByLabel('Rule Title').fill('Enforce WCAG contrast');
  await ruleDlg.getByLabel('Rule Markdown').fill('Maintain >= 4.5:1 text contrast.');
  await ruleDlg.getByRole('button', { name: 'Propose Rule MR' }).click();
  await expect(page.getByRole('link', { name: /Open Governance MR/i })).toHaveAttribute(
    'href',
    'https://github.com/org/api/pull/77',
  );

  // Escalate Model/Driver -> EscalateRun
  await page.getByRole('button', { name: 'Escalate Model/Driver' }).click();
  const escDlg = page.getByRole('dialog', { name: 'Escalate Model / Driver' });
  await expect(escDlg).toBeVisible();
  await assertWcag22Aa(page);
  await escDlg.getByLabel('Target Escalation Rung').selectOption('pro');
  await escDlg.getByLabel('Escalation Reason').fill('Need deeper CSS reasoning');
  await escDlg.getByRole('button', { name: 'Launch Escalated Run' }).click();
  await expect(page.getByText('wf-phase4-1-pro', { exact: true })).toBeVisible();

  expect(watchers.pageErrors).toEqual([]);
  expect(watchers.consoleErrors).toEqual([]);
  await assertZeroBrowserStorage(page);
});

test('spec-contributor sees active spec workflows while execution, rule, approval, merge, and escalation controls are disabled with hints', async ({
  page,
}) => {
  const watchers = attachRuntimeWatchers(page);
  await installPhase4Mocks(page, { specContributor: true });

  await page.goto('/');
  await page.getByRole('button', { name: /Open Workbench/i }).click();
  await expect(page.getByRole('button', { name: 'Save as Factory Rule' })).toBeDisabled();
  await expect(page.getByRole('button', { name: 'Escalate Model/Driver' })).toBeDisabled();
  await assertWcag22Aa(page);

  await page.getByRole('button', { name: /Missions/i }).click();
  await page.getByRole('button', { name: 'Open' }).click();
  await expect(page.getByRole('button', { name: 'Send Chat' })).toBeEnabled();
  await expect(page.getByRole('button', { name: 'Approve Plan' })).toBeDisabled();
  await expect(page.getByRole('button', { name: /Approve & Merge/i })).toBeDisabled();
  await expect(page.getByRole('button', { name: 'Save as Factory Rule' })).toBeDisabled();
  await assertWcag22Aa(page);

  expect(watchers.pageErrors).toEqual([]);
  expect(watchers.consoleErrors).toEqual([]);
  await assertZeroBrowserStorage(page);
});

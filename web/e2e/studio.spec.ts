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

async function installBaselineMocks(page: Page, opts?: { readonlyViewer?: boolean }) {
  const nowIso = '2026-12-17T18:00:00Z';
  const adminCaps = {
    canCreateMission: true,
    canChat: true,
    canSubmitTask: !opts?.readonlyViewer,
    canSteerTask: !opts?.readonlyViewer,
    canAbortTask: !opts?.readonlyViewer,
    canAbortChange: !opts?.readonlyViewer,
    canApprovePlan: !opts?.readonlyViewer,
    canMergeChange: !opts?.readonlyViewer,
    canFleetRollout: !opts?.readonlyViewer,
    canWriteFlags: !opts?.readonlyViewer,
    canResetCanary: !opts?.readonlyViewer,
    canVerifyAudit: true,
    canExplainAuthz: true,
    canRedactContent: !opts?.readonlyViewer,
    canHandoffWorkspace: !opts?.readonlyViewer,
    interactiveWebSession: true,
    maxTier: 3,
    maxBudgetCentsUsd: 5000,
    readableTeams: ['platform'],
    writableTeams: opts?.readonlyViewer ? [] : ['platform'],
    elevationHints: opts?.readonlyViewer
      ? {
          'task:abort': 'Requires engineer role on team:platform',
          'mission:redact': 'Requires platform-admin interactive session',
          'flags:write': 'Requires platform-admin interactive session',
          'task:submit': 'Requires engineer role on team:platform',
        }
      : {},
  };

  await page.route('**/converge.v1.ConvergeService/*', async (route: Route) => {
    const method = route.request().url().split('/').pop() ?? '';
    let reqJson: Record<string, unknown> | null = null;
    if (method !== 'WatchRunEvents') {
      reqJson = route.request().postDataJSON() as Record<string, unknown> | null;
    }

    switch (method) {
      case 'GetCallerIdentity':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            identity: {
              id: 'alice@example.com',
              email: 'alice@example.com',
              name: 'Alice Admin',
              kind: 'PRINCIPAL_KIND_HUMAN',
              channel: 'CALLER_CHANNEL_WEB_INTERACTIVE',
              authMode: 'gateway-sso',
              globalRoles: [opts?.readonlyViewer ? 'platform-viewer' : 'platform-admin'],
              cellRegion: 'us-central1',
              sessionRefreshUrl: 'https://sso.example.com/refresh',
              capabilities: adminCaps,
            },
          }),
        });
      case 'GetFactorySummary':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            summary: {
              activeRuns: 2,
              queuedRuns: 1,
              escalatedRuns: 1,
              waitingApprovalRuns: 1,
              mergedRuns: 4,
              failedRuns: 0,
              totalRuns: 8,
              spendCentsUsd: '1250',
              avgAttempts: 1.5,
              canaryCircuitOpen: false,
              controlFlags: { paused: false, autoMergePaused: false },
            },
          }),
        });
      case 'ListActionInbox':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            items: [
              {
                run: {
                  workflowId: 'wf-inbox-1',
                  runId: 'run-1',
                  repoPath: 'github.com/org/api',
                  state: 'ESCALATED',
                  waitingOn: 'platform-lead',
                  dataRegion: 'us-central1',
                  team: 'platform',
                  tenantId: 'hosp-a',
                  attempts: 2,
                  maxAttempts: 3,
                  tier: 'AUTONOMY_TIER_1_SCOPED',
                  changeUrl: 'https://github.com/org/api/pull/42',
                  previewUrl: 'https://preview.example.com/wf-inbox-1',
                  intentSummarySha256: 'sha256-intent-1',
                  updatedAt: nowIso,
                },
                requiredAction: 'steer_or_abort',
                waitingOn: 'platform-lead',
                reasonCode: 'HUMAN_REVIEW_REQUIRED',
                since: nowIso,
              },
            ],
          }),
        });
      case 'ListRuns':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            runs: [
              {
                workflowId: 'wf-inbox-1',
                runId: 'run-1',
                repoPath: 'github.com/org/api',
                state: 'ESCALATED',
                dataRegion: 'us-central1',
                team: 'platform',
                tenantId: 'hosp-a',
                attempts: 2,
                maxAttempts: 3,
                tier: 'AUTONOMY_TIER_1_SCOPED',
                updatedAt: nowIso,
              },
              {
                workflowId: 'wf-merged-2',
                runId: 'run-2',
                repoPath: 'github.com/org/web',
                state: 'MERGED',
                dataRegion: 'us-central1',
                team: 'platform',
                attempts: 1,
                maxAttempts: 3,
                tier: 'AUTONOMY_TIER_0_AUTOMATED',
                updatedAt: nowIso,
              },
            ],
            totalCount: 2,
          }),
        });
      case 'ListCatalogRepos':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            repos: [
              {
                repoPath: 'github.com/org/api',
                vcsHost: 'github.com',
                defaultBranch: 'main',
                team: 'platform',
                tenantId: 'hosp-a',
                dataRegion: 'us-central1',
                visibility: 'team_scoped',
                autoMergeAllowed: true,
              },
            ],
          }),
        });
      case 'ListLeases':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            leases: [
              {
                repoPath: 'github.com/org/api',
                holderWorkflowId: 'wf-inbox-1',
                holderRunId: 'run-1',
                kind: 'write',
                team: 'platform',
                dataRegion: 'us-central1',
                expiresAt: nowIso,
              },
            ],
          }),
        });
      case 'ListMissions':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ missions: [] }),
        });
      case 'ListTemplates':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ templates: [] }),
        });
      case 'GetRunDetail':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            detail: {
              summary: {
                workflowId: String(reqJson?.workflowId ?? 'wf-inbox-1'),
                runId: 'run-1',
                repoPath: 'github.com/org/api',
                state: 'ESCALATED',
                dataRegion: 'us-central1',
                team: 'platform',
                tenantId: 'hosp-a',
                tier: 'AUTONOMY_TIER_1_SCOPED',
                headSha: 'abc123def',
                changeUrl: 'https://github.com/org/api/pull/42',
                previewUrl: 'https://preview.example.com/wf-inbox-1',
                intentSummarySha256: 'sha256-intent-1',
                budgetSpentCentsUsd: 150,
                budgetLimitCentsUsd: 1000,
              },
              reasonCode: 'HUMAN_REVIEW_REQUIRED',
              mergeGates: [
                { name: 'head_sha_pinned', passed: true, status: 'passed', detail: 'abc123def', required: true },
                { name: 'ci_source_sha_match', passed: true, status: 'passed', detail: 'abc123def', required: true },
                { name: 'protected_paths_clear', passed: true, status: 'passed', required: true },
              ],
              snapshot: {
                runId: 'run-1',
                repoPath: 'github.com/org/api',
                state: 'ESCALATED',
                headSha: 'abc123def',
              },
              proof: {
                results: [
                  { criterionId: 'crit-unit', proofKind: 'ci', status: 'PROOF_STATUS_PROVEN', sha256: 'proof-sha-1' },
                ],
              },
              recentEvents: [
                { seq: '1', workflowId: 'wf-inbox-1', eventType: 'StartRun', payloadJson: '{"state":"INIT"}', createdAt: nowIso },
              ],
            },
          }),
        });
      case 'GetRunDiff':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            diff: {
              workflowId: 'wf-inbox-1',
              repoPath: 'github.com/org/api',
              baseSha: 'base001',
              headSha: 'abc123def',
              totalFiles: 1,
              files: [
                {
                  path: 'main.go',
                  status: 'modified',
                  additions: 2,
                  deletions: 1,
                  patch: '@@ -1,3 +1,4 @@\n+fmt.Println("ok")',
                },
              ],
            },
          }),
        });
      case 'WatchRunEvents':
        return route.fulfill({
          status: 200,
          contentType: 'application/connect+json',
          body: Buffer.concat([
            encodeConnectFrame(0, {
              event: {
                seq: '2',
                workflowId: 'wf-inbox-1',
                eventType: 'BeginPublishMR',
                payloadJson: '{"state":"PUBLISHING"}',
                createdAt: nowIso,
              },
            }),
            encodeConnectFrame(2, {}),
          ]),
        });
      case 'GetRunArtifact':
        if (reqJson?.artifactId === 'bad-svg') {
          return route.fulfill({
            status: 412,
            contentType: 'application/json',
            body: JSON.stringify({
              code: 'failed_precondition',
              message: 'disallowed artifact content type "image/svg+xml": only image/png and image/webp are permitted',
            }),
          });
        }
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            artifact: {
              workflowId: 'wf-inbox-1',
              artifactId: 'preview-shot',
              name: 'preview.png',
              contentType: 'image/png',
              data: tinyPngBase64,
              sha256: 'art-sha-1',
              sizeBytes: '68',
              createdAt: nowIso,
            },
          }),
        });
      case 'VerifyAuditChain':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            valid: true,
            recordsChecked: 12,
            latestRecordHash: 'worm-sha-999',
            schemaVersion: 'converge.v1.AuditChainRecord.v2',
          }),
        });
      case 'ExplainAuthz':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            allowed: true,
            code: 'OK',
            reason: 'authorized by role platform-admin',
            ruleMatched: 'role:platform-admin',
            evaluationTrace: ['channel=WEB_INTERACTIVE', 'region=us-central1', 'ALLOW'],
          }),
        });
      case 'SubmitWorkOrder':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ workflowId: 'wf-submitted-99', runId: 'run-99' }),
        });
      case 'AbortTask':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ signaled: true }),
        });
      case 'SetControlFlags':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ flags: { paused: Boolean(reqJson?.paused), autoMergePaused: Boolean(reqJson?.autoMergePaused) } }),
        });
      default:
        return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
    }
  });
}

test.describe('Converge Studio Production Bundle E2E', () => {
  test('enforces CSP/Trusted Types, navigates all 4 views & 5 workbench tabs, passes WCAG 2.2 AA and Zero Browser Storage', async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachRuntimeWatchers(page);
    await installBaselineMocks(page);

    const response = await page.goto('/');
    expect(response?.headers()['content-security-policy']).toContain("require-trusted-types-for 'script'");

    await expect(page.getByText('Region: us-central1')).toBeVisible();
    await expect(page.getByText('alice@example.com (platform-admin)')).toBeVisible();
    await expect(page.getByRole('link', { name: /Refresh roles/i })).toHaveAttribute(
      'href',
      'https://sso.example.com/refresh',
    );
    await expect(page.getByText('Factory: Active')).toBeVisible();
    await expect(page.getByText('Leases: 1')).toBeVisible();

    // WCAG 2.2 AA + Zero Browser Storage on Action Inbox
    await expect(page.getByRole('heading', { name: /Action Inbox/i })).toBeVisible();
    await assertWcag22Aa(page);

    // Open Workbench from Action Inbox and exercise Diff, Fence Matrix, Proofs & WORM, Live Events, Artifacts
    await page.getByRole('button', { name: /Open Workbench/i }).click();
    await expect(page.getByRole('heading', { name: /Run Workbench: wf-inbox-1/i })).toBeVisible();
    await expect(page.getByText(/main\.go \(modified, \+2\/-1\)/i)).toBeVisible();
    await expect(page.getByRole('link', { name: /Open MR/i })).toHaveAttribute(
      'rel',
      'noopener noreferrer',
    );

    const diffTab = page.getByRole('tab', { name: 'Diff' });
    await diffTab.focus();
    await page.keyboard.press('ArrowRight');
    await expect(page.getByRole('tab', { name: 'Fence Matrix' })).toHaveAttribute('aria-selected', 'true');
    await expect(page.getByRole('row', { name: /residency_pinned/i })).toBeVisible();

    await page.getByRole('tab', { name: 'Proofs & WORM' }).click();
    await page.getByRole('button', { name: 'Verify WORM Chain' }).click();
    await expect(page.getByRole('tabpanel', { name: 'Proofs & WORM' }).getByText(/worm-sha-999/i)).toBeVisible();

    await page.getByRole('tab', { name: 'Live Events' }).click();
    await expect(page.getByText(/BeginPublishMR/i)).toBeVisible();

    await page.getByRole('tab', { name: 'Artifacts' }).click();
    await page.getByRole('button', { name: 'Load Artifact' }).click();
    await expect(page.getByRole('img', { name: /preview\.png screenshot for run wf-inbox-1/i })).toBeVisible();

    // Live Floor KPIs + Table / Kanban toggle + WCAG 2.2 AA
    await page.getByRole('button', { name: 'Live Floor' }).click();
    await expect(page).toHaveTitle('Live Floor | Converge Studio');
    await expect(page.getByText('$12.50')).toBeVisible();
    await assertWcag22Aa(page);
    await page.getByRole('button', { name: 'Kanban' }).click();
    await expect(page.getByRole('heading', { name: /ESCALATED \(1\)/i })).toBeVisible();

    // Catalog & Leases + WCAG 2.2 AA
    await page.getByRole('button', { name: 'Catalog & Leases' }).click();
    await expect(page).toHaveTitle('Catalog & Leases | Converge Studio');
    await expect(page.getByRole('cell', { name: 'github.com' })).toBeVisible();
    await assertWcag22Aa(page);

    // Operations & Audit (VerifyAuditChain, ExplainAuthz, SubmitWorkOrder) + WCAG 2.2 AA
    await page.getByRole('button', { name: 'Operations & Audit' }).click();
    await expect(page).toHaveTitle('Operations & Audit | Converge Studio');
    await assertWcag22Aa(page);

    await page.getByRole('button', { name: 'Explain Policy' }).click();
    await expect(page.getByText(/Decision: ALLOWED \(OK\)/i)).toBeVisible();

    let submittedPayload: Record<string, unknown> | undefined;
    await page.route('**/converge.v1.ConvergeService/SubmitWorkOrder', async (route) => {
      submittedPayload = route.request().postDataJSON() as Record<string, unknown>;
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({ workflowId: 'wf-submitted-99', runId: 'run-99' }),
      });
    });

    const submitSection = page.getByRole('region', { name: 'Submit Repo Work Order' });
    await submitSection.getByLabel('Repository Path').fill('github.com/org/api');
    await submitSection.getByLabel('Team').fill('platform');
    await submitSection.getByLabel('Data Region').fill('us-central1');
    await submitSection.getByLabel('Intent Summary').fill('Update dependency lockfile');
    await submitSection.getByRole('button', { name: 'Submit Work Order' }).click();
    await expect(submitSection.getByText('wf-submitted-99')).toBeVisible();
    expect(submittedPayload).toBeTruthy();

    await assertZeroBrowserStorage(page);
    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test('enforces capability gating elevation hints and safe native <dialog> confirmation flow', async ({
    page,
  }) => {
    const { pageErrors, consoleErrors } = attachRuntimeWatchers(page);
    await installBaselineMocks(page, { readonlyViewer: true });
    await page.goto('/');

    await page.getByRole('button', { name: /Open Workbench/i }).click();
    const abortBtn = page.getByRole('button', { name: 'Abort Task' });
    await expect(abortBtn).toBeDisabled();
    await expect(abortBtn).toHaveAccessibleDescription('Requires engineer role on team:platform');

    // Switch to authorized operator session and test native <dialog> abort flow.
    await page.unroute('**/converge.v1.ConvergeService/*');
    await installBaselineMocks(page, { readonlyViewer: false });
    let abortPayload: Record<string, unknown> | undefined;
    await page.route('**/converge.v1.ConvergeService/AbortTask', async (route) => {
      abortPayload = route.request().postDataJSON() as Record<string, unknown>;
      await route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ signaled: true }) });
    });

    await page.reload();
    await page.getByRole('button', { name: /Open Workbench/i }).click();
    await page.getByRole('button', { name: 'Abort Task' }).click();

    const dlg = page.getByRole('dialog', { name: 'Abort run wf-inbox-1?' });
    await expect(dlg).toBeVisible();
    await expect(dlg.getByRole('button', { name: 'Cancel' })).toBeFocused();

    // Esc dismisses dialog cleanly.
    await page.keyboard.press('Escape');
    await expect(dlg).toBeHidden();

    // Re-open, fill reason, confirm.
    await page.getByRole('button', { name: 'Abort Task' }).click();
    await dlg.getByLabel('Abort Reason').fill('stop stale task');
    await dlg.getByRole('button', { name: 'Confirm Abort' }).click();
    await expect(dlg).toBeHidden();
    expect(abortPayload).toEqual({ workflowId: 'wf-inbox-1', reason: 'stop stale task' });

    await assertZeroBrowserStorage(page);
    expect(pageErrors).toEqual([]);
    expect(consoleErrors).toEqual([]);
  });

  test('displays explicit error banner when non-raster SVG artifact is rejected', async ({ page }) => {
    const { pageErrors } = attachRuntimeWatchers(page);
    await installBaselineMocks(page);
    await page.goto('/');

    await page.getByRole('button', { name: /Open Workbench/i }).click();
    await page.getByRole('tab', { name: 'Artifacts' }).click();
    await page.getByLabel('Artifact ID (PNG/WebP only)').fill('bad-svg');
    await page.getByRole('button', { name: 'Load Artifact' }).click();

    await expect(page.getByRole('alert')).toContainText(/image\/png and image\/webp are permitted/i);
    await assertZeroBrowserStorage(page);
    expect(pageErrors).toEqual([]);
  });
});

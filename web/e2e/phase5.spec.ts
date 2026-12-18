import AxeBuilder from '@axe-core/playwright';
import { expect, test, type Page, type Route } from '@playwright/test';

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

test('phase 5: EU sovereign cell boot, connected OAuth accounts table, and native dialog revocation', async ({
  page,
}) => {
  const watchers = attachRuntimeWatchers(page);
  let accounts = [
    {
      connector: 'wiki_doc',
      dataRegion: 'eu',
      scopes: ['read:space', 'read:page'],
      updatedAt: '2026-12-18T10:00:00Z',
      expiresAt: '2026-12-19T10:00:00Z',
    },
    {
      connector: 'issue_tracker',
      dataRegion: 'eu',
      scopes: ['read:issues'],
      updatedAt: '2026-12-18T09:00:00Z',
      expiresAt: '2026-12-19T09:00:00Z',
    },
  ];
  const revokedCalls: string[] = [];

  await page.route('**/converge.v1.ConvergeService/*', async (route: Route) => {
    const method = route.request().url().split('/').pop() ?? '';
    let reqJson: Record<string, unknown> = {};
    if (method !== 'WatchRunEvents' && method !== 'WatchMission') {
      reqJson = (route.request().postDataJSON() as Record<string, unknown>) ?? {};
    }

    switch (method) {
      case 'GetCallerIdentity':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({
            identity: {
              id: 'eu-eng@example.com',
              email: 'eu-eng@example.com',
              name: 'EU Engineer',
              kind: 'PRINCIPAL_KIND_HUMAN',
              channel: 'CALLER_CHANNEL_WEB_INTERACTIVE',
              authMode: 'gateway-sso',
              globalRoles: ['engineer'],
              scopedRoles: { 'team:platform': 'engineer' },
              allowedRegions: ['eu'],
              cellRegion: 'eu',
              connectedOauthConnectors: accounts.map((a) => a.connector),
              capabilities: {
                canCreateMission: true,
                canChat: true,
                canSubmitTask: true,
                canVerifyAudit: true,
                canExplainAuthz: true,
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
          body: JSON.stringify({
            summary: {
              activeRuns: 1,
              queuedRuns: 0,
              escalatedRuns: 0,
              mergedRuns24h: 2,
              failedRuns24h: 0,
              controlFlags: { paused: false, autoMergePaused: false },
            },
          }),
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
        return route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify({ templates: [] }) });
      case 'ListConnectedOAuth':
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ dataRegion: 'eu', accounts }),
        });
      case 'RevokeConnectedOAuth': {
        const connector = String(reqJson.connector ?? '');
        revokedCalls.push(connector);
        accounts = accounts.filter((a) => a.connector !== connector);
        return route.fulfill({
          status: 200,
          contentType: 'application/json',
          body: JSON.stringify({ revoked: true, connector, dataRegion: 'eu' }),
        });
      }
      default:
        return route.fulfill({ status: 200, contentType: 'application/json', body: '{}' });
    }
  });

  const response = await page.goto('/');
  expect(response?.headers()['content-security-policy']).toContain("require-trusted-types-for 'script'");

  await expect(page.locator('#region-pill')).toHaveText('Region: eu');
  await expect(page.locator('#oauth-pill')).toHaveText('OAuth: 2');
  await assertWcag22Aa(page);

  await page.getByRole('button', { name: 'Operations & Audit' }).click();
  await expect(page.getByRole('heading', { name: 'Connected OAuth Accounts' })).toBeVisible();
  await expect(page.getByText('read:space, read:page')).toBeVisible();
  await assertWcag22Aa(page);

  // Open native ConfirmDialog, assert Cancel receives initial focus, and cancel once without mutating.
  await page.getByRole('button', { name: 'Revoke wiki_doc' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
  await assertWcag22Aa(page);

  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(dialog).toBeHidden();
  expect(revokedCalls).toEqual([]);

  // Confirm revocation and verify UI + OAuth pill update.
  await page.getByRole('button', { name: 'Revoke wiki_doc' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Revoke Connection' }).click();

  await expect.poll(() => revokedCalls).toEqual(['wiki_doc']);
  await expect(page.locator('#oauth-pill')).toHaveText('OAuth: 1');
  await expect(page.getByRole('button', { name: 'Revoke wiki_doc' })).toBeHidden();
  await expect(page.getByText('issue_tracker', { exact: true })).toBeVisible();

  await assertZeroBrowserStorage(page);
  await assertWcag22Aa(page);
  expect(watchers.pageErrors).toEqual([]);
  expect(watchers.consoleErrors).toEqual([]);
});

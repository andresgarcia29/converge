import { Timestamp } from '@bufbuild/protobuf';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Capabilities, ConnectedOAuthAccount } from '../gen/converge/v1/auth_pb.js';
import { OperationsAuditView } from './OperationsAuditView.js';

describe('Phase 5 UI Connected OAuth Management', () => {
  it('renders cell-scoped connected OAuth accounts and confirms revocation via native dialog', async () => {
    const onRevokeOAuth = vi.fn().mockResolvedValue(undefined);
    const onRefreshOAuth = vi.fn().mockResolvedValue(undefined);

    const accounts = [
      new ConnectedOAuthAccount({
        connector: 'wiki_doc',
        dataRegion: 'eu',
        scopes: ['read:space', 'read:page'],
        updatedAt: Timestamp.fromDate(new Date('2026-12-18T10:00:00Z')),
        expiresAt: Timestamp.fromDate(new Date('2026-12-19T10:00:00Z')),
      }),
      new ConnectedOAuthAccount({
        connector: 'issue_tracker',
        dataRegion: 'eu',
        scopes: ['read:issues'],
        updatedAt: Timestamp.fromDate(new Date('2026-12-18T09:00:00Z')),
      }),
    ];

    render(
      <OperationsAuditView
        paused={false}
        autoMergePaused={false}
        canaryCircuitOpen={false}
        capabilities={new Capabilities({ canVerifyAudit: true, canExplainAuthz: true })}
        oauthAccounts={accounts}
        oauthRegion="eu"
        loading={false}
        onSetControlFlags={vi.fn()}
        onResetCanary={vi.fn()}
        onVerifyAudit={vi.fn()}
        onExplainAuthz={vi.fn()}
        onSubmitWorkOrder={vi.fn()}
        onRefreshOAuth={onRefreshOAuth}
        onRevokeOAuth={onRevokeOAuth}
      />,
    );

    expect(screen.getByRole('heading', { name: 'Connected OAuth Accounts' })).toBeTruthy();
    expect(screen.getByText('wiki_doc')).toBeTruthy();
    expect(screen.getByText('read:space, read:page')).toBeTruthy();
    expect(screen.getByText('issue_tracker')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Refresh OAuth' }));
    expect(onRefreshOAuth).toHaveBeenCalledTimes(1);

    // Cancel flow keeps token intact.
    fireEvent.click(screen.getByRole('button', { name: 'Revoke wiki_doc' }));
    expect(screen.getByRole('heading', { name: 'Revoke wiki_doc OAuth Connection?' })).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onRevokeOAuth).not.toHaveBeenCalled();

    // Confirmed revocation invokes callback with connector name.
    fireEvent.click(screen.getByRole('button', { name: 'Revoke wiki_doc' }));
    fireEvent.click(screen.getByRole('button', { name: 'Revoke Connection' }));
    await waitFor(() => expect(onRevokeOAuth).toHaveBeenCalledWith('wiki_doc'));
  });

  it('renders empty state when no OAuth connectors are active', () => {
    render(
      <OperationsAuditView
        paused={false}
        autoMergePaused={false}
        canaryCircuitOpen={false}
        oauthAccounts={[]}
        oauthRegion="eu"
        loading={false}
        onSetControlFlags={vi.fn()}
        onResetCanary={vi.fn()}
        onVerifyAudit={vi.fn()}
        onExplainAuthz={vi.fn()}
        onSubmitWorkOrder={vi.fn()}
      />,
    );

    expect(screen.getByText('No delegated OAuth connectors active in this cell.')).toBeTruthy();
  });
});

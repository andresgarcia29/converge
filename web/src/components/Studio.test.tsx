import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ConnectError, Code } from '@connectrpc/connect';
import { Capabilities } from '../gen/converge/v1/auth_pb.js';
import { RunArtifact, RunDetail, RunSummary } from '../gen/converge/v1/studio_pb.js';
import { parseStudioError } from '../api/client.js';
import { ConfirmDialog } from './ConfirmDialog.js';
import { RunWorkbench } from './RunWorkbench.js';

describe('parseStudioError', () => {
  it('parses HUMAN_CONFIRMATION_REQUIRED and FRESH_AUTH_REQUIRED with confirmation URL', () => {
    const err1 = new ConnectError(
      'HUMAN_CONFIRMATION_REQUIRED: channel rejected (confirm at: https://studio.example.com/ui/?confirm=1)',
      Code.PermissionDenied,
    );
    const parsed1 = parseStudioError(err1);
    expect(parsed1.requiresInteractiveHuman).toBe(true);
    expect(parsed1.requiresFreshAuth).toBe(false);
    expect(parsed1.confirmationUrl).toBe('https://studio.example.com/ui/?confirm=1');

    const err2 = new ConnectError('FRESH_AUTH_REQUIRED: step up needed', Code.PermissionDenied);
    expect(parseStudioError(err2).requiresFreshAuth).toBe(true);
  });
});

describe('ConfirmDialog', () => {
  it('uses native dialog without redundant ARIA role and focuses Cancel for destructive confirmation', () => {
    const onConfirm = vi.fn();
    const onCancel = vi.fn();
    render(
      <ConfirmDialog
        open
        title="Abort task wf-1?"
        description="Stops execution immediately."
        confirmLabel="Confirm Abort"
        destructive
        requireReason
        reasonValue="bad commit"
        onReasonChange={vi.fn()}
        onConfirm={onConfirm}
        onCancel={onCancel}
      />,
    );

    const dlg = screen.getByRole('dialog', { name: 'Abort task wf-1?' });
    expect(dlg.tagName).toBe('DIALOG');
    expect(dlg.getAttribute('role')).toBeNull();
    expect(dlg.getAttribute('aria-modal')).toBeNull();

    const cancelBtn = screen.getByRole('button', { name: 'Cancel' });
    expect(document.activeElement).toBe(cancelBtn);

    fireEvent.click(screen.getByRole('button', { name: 'Confirm Abort' }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
  });
});

describe('RunWorkbench', () => {
  it('supports keyboard tab switching and disables unauthorized destructive buttons with elevation hints', () => {
    const detail = new RunDetail({
      summary: new RunSummary({
        workflowId: 'wf-1',
        runId: 'run-1',
        repoPath: 'github.com/org/svc',
        state: 'WAITING_APPROVAL',
        team: 'platform',
        dataRegion: 'us-central1',
        changeUrl: 'https://github.com/org/svc/pull/10',
      }),
    });
    const caps = new Capabilities({
      canAbortTask: false,
      canRedactContent: false,
      elevationHints: {
        'task:abort': 'Requires engineer role on team:platform',
        'mission:redact': 'Requires platform-admin interactive session',
      },
    });

    render(
      <RunWorkbench
        detail={detail}
        events={[]}
        streaming={false}
        capabilities={caps}
        loading={false}
        onClose={vi.fn()}
        onLoadDiff={vi.fn()}
        onLoadArtifact={vi.fn()}
        onStartStream={vi.fn()}
        onVerifyAudit={vi.fn()}
        onAbortTask={vi.fn()}
        onRedactContent={vi.fn()}
      />,
    );

    const abortBtn = screen.getByRole('button', { name: 'Abort Task' });
    expect(abortBtn).toBeDisabled();
    expect(abortBtn).toHaveAccessibleDescription('Requires engineer role on team:platform');

    const diffTab = screen.getByRole('tab', { name: 'Diff' });
    const fencesTab = screen.getByRole('tab', { name: 'Fence Matrix' });
    expect(diffTab).toHaveAttribute('aria-selected', 'true');

    fireEvent.keyDown(diffTab, { key: 'ArrowRight' });
    expect(fencesTab).toHaveAttribute('aria-selected', 'true');
  });

  it('renders raster PNG artifacts safely inside figure', () => {
    const detail = new RunDetail({
      summary: new RunSummary({ workflowId: 'wf-1', repoPath: 'github.com/org/svc', state: 'RUNNING' }),
    });
    const art = new RunArtifact({
      workflowId: 'wf-1',
      artifactId: 'shot-1',
      name: 'ui.png',
      contentType: 'image/png',
      data: new Uint8Array([137, 80, 78, 71]),
      sha256: 'abc123',
    });

    render(
      <RunWorkbench
        detail={detail}
        artifact={art}
        events={[]}
        streaming={false}
        loading={false}
        onClose={vi.fn()}
        onLoadDiff={vi.fn()}
        onLoadArtifact={vi.fn()}
        onStartStream={vi.fn()}
        onVerifyAudit={vi.fn()}
        onAbortTask={vi.fn()}
        onRedactContent={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('tab', { name: 'Artifacts' }));
    const img = screen.getByRole('img', { name: /ui\.png screenshot for run wf-1/i });
    expect(img.getAttribute('src')).toMatch(/^data:image\/png;base64,/);
  });
});

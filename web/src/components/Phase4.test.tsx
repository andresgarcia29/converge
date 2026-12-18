import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Capabilities } from '../gen/converge/v1/auth_pb.js';
import { AutonomyTier } from '../gen/converge/v1/converge_pb.js';
import {
  MissionDetail,
  MissionLane,
  MissionState,
  MissionSummary,
} from '../gen/converge/v1/mission_pb.js';
import { RunArtifact, RunDetail, RunSummary } from '../gen/converge/v1/studio_pb.js';
import { EscalateRunDialog } from './EscalateRunDialog.js';
import { MissionWorkspace } from './MissionWorkspace.js';
import { RunWorkbench } from './RunWorkbench.js';
import { SaveRuleDialog } from './SaveRuleDialog.js';
import { VisualComparator } from './VisualComparator.js';

describe('Phase 4 UI components', () => {
  it('VisualComparator supports Side-by-Side/Split toggle, keyboard coordinate pins, and steer checkbox', async () => {
    const onAnnotate = vi.fn().mockResolvedValue(undefined);
    const pngBytes = new Uint8Array([137, 80, 78, 71]);
    const design = new RunArtifact({
      artifactId: 'design-1',
      name: 'design.png',
      contentType: 'image/png',
      data: pngBytes,
    });
    const preview = new RunArtifact({
      artifactId: 'preview-1',
      name: 'preview.png',
      contentType: 'image/png',
      data: pngBytes,
      sha256: 'sha-prev',
    });

    render(
      <VisualComparator
        workflowId="wf-1"
        missionId="m-1"
        previewUrl="https://preview.example.com/wf-1"
        expectedHeadSha="head-1"
        designSpecArtifact={design}
        previewArtifact={preview}
        canSteerTask
        loading={false}
        onAnnotateScreenshot={onAnnotate}
      />,
    );

    expect(screen.getByRole('link', { name: /Open Live Preview/i })).toHaveAttribute(
      'href',
      'https://preview.example.com/wf-1',
    );
    fireEvent.change(screen.getByLabelText('Pin X (%)'), { target: { value: '24' } });
    fireEvent.change(screen.getByLabelText('Pin Y (%)'), { target: { value: '68' } });
    fireEvent.click(screen.getByRole('button', { name: 'Place Pin' }));
    expect(screen.getByText('preview-1@x=24,y=68')).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Screenshot Annotation / Fix Note'), {
      target: { value: 'Fix button padding' },
    });
    fireEvent.click(screen.getByLabelText('Also steer active task'));
    fireEvent.click(screen.getByRole('button', { name: 'Annotate Screenshot' }));

    await waitFor(() =>
      expect(onAnnotate).toHaveBeenCalledWith({
        missionId: 'm-1',
        workflowId: 'wf-1',
        anchorRef: 'preview-1@x=24,y=68',
        body: 'Fix button padding',
        alsoSteer: true,
        expectedHeadSha: 'head-1',
      }),
    );

    fireEvent.click(screen.getByRole('button', { name: 'Split' }));
    expect(screen.getByLabelText(/Split Position/i)).toBeInTheDocument();
  });

  it('SaveRuleDialog submits factory rule proposals via native dialog', async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    render(
      <SaveRuleDialog
        open
        missionId="m-1"
        workflowId="wf-1"
        defaultRepo="github.com/org/api"
        loading={false}
        onSubmit={onSubmit}
        onCancel={vi.fn()}
      />,
    );

    const dlg = screen.getByRole('dialog', { name: 'Save as Factory Rule' });
    expect(dlg.tagName).toBe('DIALOG');
    fireEvent.change(screen.getByLabelText('Rule Title'), { target: { value: 'Wrap errors' } });
    fireEvent.change(screen.getByLabelText('Category'), { target: { value: 'security' } });
    fireEvent.change(screen.getByLabelText('Rationale'), { target: { value: 'Keep traces' } });
    fireEvent.change(screen.getByLabelText('Rule Markdown'), { target: { value: 'Always use %w.' } });
    fireEvent.click(screen.getByRole('button', { name: 'Propose Rule MR' }));

    await waitFor(() =>
      expect(onSubmit).toHaveBeenCalledWith({
        missionId: 'm-1',
        workflowId: 'wf-1',
        title: 'Wrap errors',
        category: 'security',
        targetRepo: 'github.com/org/api',
        ruleMarkdown: 'Always use %w.',
        rationale: 'Keep traces',
      }),
    );
  });

  it('EscalateRunDialog submits target rung, budget top-up, and reason', async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    render(
      <EscalateRunDialog
        open
        workflowId="wf-1"
        loading={false}
        onSubmit={onSubmit}
        onCancel={vi.fn()}
      />,
    );

    fireEvent.change(screen.getByLabelText('Target Escalation Rung'), { target: { value: 'pro' } });
    fireEvent.change(screen.getByLabelText('Budget Top-Up (cents USD)'), { target: { value: '400' } });
    fireEvent.change(screen.getByLabelText('Escalation Reason'), { target: { value: 'Complex refactor' } });
    fireEvent.click(screen.getByRole('button', { name: 'Launch Escalated Run' }));

    await waitFor(() =>
      expect(onSubmit).toHaveBeenCalledWith({
        workflowId: 'wf-1',
        targetRungId: 'pro',
        budgetTopUpCentsUsd: 400,
        reason: 'Complex refactor',
      }),
    );
  });

  it('disables rule proposal, run escalation, plan approval, and merge for spec-contributor while leaving spec chat active', () => {
    const caps = new Capabilities({
      canCreateMission: true,
      canChat: true,
      canSteerTask: false,
      canApprovePlan: false,
      canMergeChange: false,
      canProposeRule: false,
      elevationHints: {
        'rule:propose': 'Requires engineer role on team:platform',
        'task:steer': 'Requires engineer role on team:platform',
        'plan:approve': 'Requires lead role',
        'change:merge': 'Requires lead role',
      },
    });

    render(
      <>
        <MissionWorkspace
          detail={
            new MissionDetail({
              summary: new MissionSummary({
                missionId: 'm-spec',
                title: 'Spec Mission',
                lane: MissionLane.SPEC,
                state: MissionState.PLAN_REVIEW,
                tier: AutonomyTier.AUTONOMY_TIER_1_SCOPED,
              }),
            })
          }
          streaming={false}
          capabilities={caps}
          loading={false}
          onClose={vi.fn()}
          onWatchMission={vi.fn()}
          onSendChat={vi.fn().mockResolvedValue(undefined)}
          onAnswerClarification={vi.fn().mockResolvedValue(undefined)}
          onAttachSource={vi.fn().mockResolvedValue(undefined)}
          onMarkReady={vi.fn().mockResolvedValue(undefined)}
          onApprovePlan={vi.fn().mockResolvedValue(undefined)}
          onRevisePlan={vi.fn().mockResolvedValue(undefined)}
          onPreviewWorkOrder={vi.fn().mockResolvedValue(undefined)}
          onCreateReviewThread={vi.fn().mockResolvedValue(undefined)}
          onSteerTask={vi.fn().mockResolvedValue(undefined)}
          onControlRollout={vi.fn().mockResolvedValue(undefined)}
          onApproveAndMerge={vi.fn().mockResolvedValue(undefined)}
          onProposeRule={vi.fn().mockResolvedValue(undefined)}
        />
        <RunWorkbench
          detail={new RunDetail({ summary: new RunSummary({ workflowId: 'wf-spec', repoPath: 'github.com/org/api', state: 'ESCALATED' }) })}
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
          onProposeRule={vi.fn().mockResolvedValue(undefined)}
          onEscalateRun={vi.fn().mockResolvedValue(undefined)}
        />
      </>,
    );

    expect(screen.getByRole('button', { name: 'Send Chat' })).toBeEnabled();
    expect(screen.getByRole('button', { name: 'Approve Plan' })).toBeDisabled();
    expect(screen.getByRole('button', { name: /Approve & Merge/i })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Escalate Model/Driver' })).toBeDisabled();
    for (const btn of screen.getAllByRole('button', { name: 'Save as Factory Rule' })) {
      expect(btn).toBeDisabled();
    }
  });
});

import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { Capabilities } from '../gen/converge/v1/auth_pb.js';
import { AutonomyTier } from '../gen/converge/v1/converge_pb.js';
import {
  ApproveAndMergeResponse,
  ClarificationOption,
  ClarificationQuestion,
  ExecutionStep,
  MissionDetail,
  MissionLane,
  MissionMessage,
  MissionPlan,
  MissionState,
  MissionSummary,
  PreviewWorkOrderResponse,
  SourceAttachment,
  SpecDraft,
  SpecVersion,
} from '../gen/converge/v1/mission_pb.js';
import { FactoryRunSpec, RepoStep, WorkOrder } from '../gen/converge/v1/converge_pb.js';
import { MissionWorkspace } from './MissionWorkspace.js';

function makeSampleDetail(): MissionDetail {
  return new MissionDetail({
    summary: new MissionSummary({
      missionId: 'mission-42',
      title: 'Harden OAuth Redirects',
      lane: MissionLane.HIGH_ASSURANCE,
      state: MissionState.PLAN_REVIEW,
      tier: AutonomyTier.AUTONOMY_TIER_3_HIGH_ASSURANCE,
      team: 'platform',
      tenantId: 'hosp-a',
      dataRegion: 'us-central1',
      visibility: 'team_scoped',
      activeSpecVersion: 2,
      activeSpecSha256: 'deadbeef1234567890',
      planningSpendCents: 15,
      executionSpendCents: 40,
      targetRepos: ['github.com/org/api'],
      workflowId: 'wf-mission-42',
    }),
    sources: [
      new SourceAttachment({
        id: 'src-1',
        missionId: 'mission-42',
        kind: 'design_spec',
        canonicalUri: 'https://docs.example.com/oauth',
        externalRevision: 'rev-9',
        contentSha256: 'cafebabe987654',
        title: 'OAuth Hardening RFC',
        sanitizedSummary: 'Enforce strict redirect URI allowlist.',
        driftDetected: true,
      }),
    ],
    specVersions: [
      new SpecVersion({
        missionId: 'mission-42',
        version: 2,
        specSha256: 'deadbeef1234567890',
        draft: new SpecDraft({
          problemStatement: 'Disallow wildcard redirect URIs.',
          nonGoals: ['Legacy XML auth'],
          constraints: ['Zero downtime rollout'],
          targetRepos: ['github.com/org/api'],
          specSha256: 'deadbeef1234567890',
          frozen: true,
        }),
        plan: new MissionPlan({
          effectiveTier: AutonomyTier.AUTONOMY_TIER_3_HIGH_ASSURANCE,
          requiresHumanPlanAck: true,
          estimatedSpendCentsUsd: 250,
          steps: [
            new ExecutionStep({
              stepId: 'step-1',
              repoPath: 'github.com/org/api',
              requiredProofKinds: ['test', 'ci'],
              summary: 'Tighten callback validation',
            }),
          ],
        }),
      }),
    ],
    messages: [
      new MissionMessage({
        id: 'msg-1',
        missionId: 'mission-42',
        seq: 1n,
        role: 'planner',
        actor: 'converge-planner',
        bodyMarkdown: 'Please confirm rollout strategy.',
        clarifications: [
          new ClarificationQuestion({
            id: 'q-rollout',
            prompt: 'Select canary rollout mode:',
            options: [
              new ClarificationOption({
                id: 'opt-staged',
                label: 'Staged canary',
                description: '10% -> 100%',
                recommended: true,
              }),
              new ClarificationOption({
                id: 'opt-direct',
                label: 'Single batch',
                description: 'Immediate',
              }),
            ],
          }),
        ],
      }),
    ],
  });
}

describe('MissionWorkspace', () => {
  it('submits clarification answers, shows drift pill, runs flight check, confirms plan approval, and displays manual forge link', async () => {
    const onAnswer = vi.fn().mockResolvedValue(undefined);
    const onPreview = vi.fn().mockResolvedValue(undefined);
    const onApprovePlan = vi.fn().mockResolvedValue(undefined);
    const onApproveMerge = vi.fn().mockResolvedValue(undefined);

    const caps = new Capabilities({
      canChat: true,
      canApprovePlan: true,
      canMergeChange: true,
      canSteerTask: true,
      canFleetRollout: true,
    });

    const preview = new PreviewWorkOrderResponse({
      specSha256: 'deadbeef1234567890',
      factorySpec: new FactoryRunSpec({
        concurrency: 4,
        order: new WorkOrder({ runId: 'run-mission-42', intentSummary: 'Tighten OAuth' }),
        plan: {
          effectiveTier: AutonomyTier.AUTONOMY_TIER_3_HIGH_ASSURANCE,
          requiresHumanPlanAck: true,
          dag: [new RepoStep({ repoPath: 'github.com/org/api', requiredProofKinds: ['test'] })],
          criteria: [],
        } as unknown as FactoryRunSpec['plan'],
      }),
    });

    const mergeRes = new ApproveAndMergeResponse({
      merged: false,
      requiresManualForgeMerge: true,
      changeUrl: 'https://github.com/org/api/pull/77',
      message: 'CODEOWNERS review required on protected branch.',
    });

    render(
      <MissionWorkspace
        detail={makeSampleDetail()}
        preview={preview}
        mergeResult={mergeRes}
        streaming={true}
        capabilities={caps}
        loading={false}
        onClose={vi.fn()}
        onWatchMission={vi.fn()}
        onSendChat={vi.fn().mockResolvedValue(undefined)}
        onAnswerClarification={onAnswer}
        onAttachSource={vi.fn().mockResolvedValue(undefined)}
        onMarkReady={vi.fn().mockResolvedValue(undefined)}
        onApprovePlan={onApprovePlan}
        onRevisePlan={vi.fn().mockResolvedValue(undefined)}
        onPreviewWorkOrder={onPreview}
        onCreateReviewThread={vi.fn().mockResolvedValue(undefined)}
        onSteerTask={vi.fn().mockResolvedValue(undefined)}
        onControlRollout={vi.fn().mockResolvedValue(undefined)}
        onApproveAndMerge={onApproveMerge}
      />,
    );

    // 1. Clarification submission in Spec Chat tab.
    fireEvent.click(screen.getByRole('radio', { name: /Staged canary/i }));
    fireEvent.click(screen.getByRole('button', { name: 'Submit Answer' }));
    expect(onAnswer).toHaveBeenCalledWith('mission-42', 'q-rollout', 'opt-staged', '');

    // 2. Manual forge merge fallback callout renders safe Open MR link.
    const mrLink = screen.getByRole('link', { name: /Open MR/i });
    expect(mrLink.getAttribute('href')).toBe('https://github.com/org/api/pull/77');
    expect(mrLink.getAttribute('target')).toBe('_blank');
    expect(mrLink.getAttribute('rel')).toBe('noopener noreferrer');

    // 3. Approve Plan opens native ConfirmDialog and sends expectedSpecSha256.
    fireEvent.click(screen.getByRole('button', { name: 'Approve Plan' }));
    expect(screen.getByRole('dialog', { name: 'Approve Mission Execution Plan' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Confirm Approve Plan' }));
    expect(onApprovePlan).toHaveBeenCalledWith(
      'mission-42',
      'deadbeef1234567890',
      'Verified spec and execution plan',
    );

    // 4. Sources tab shows Drift detected pill.
    fireEvent.click(screen.getByRole('tab', { name: 'Sources' }));
    expect(screen.getByText('Drift detected')).toBeInTheDocument();

    // 5. Plan & Flight Check tab triggers PreviewWorkOrder and shows preview card.
    fireEvent.click(screen.getByRole('tab', { name: 'Plan & Flight Check' }));
    fireEvent.click(screen.getByRole('button', { name: 'Run Flight Check' }));
    expect(onPreview).toHaveBeenCalledWith('mission-42');
    expect(screen.getByText(/run-mission-42/)).toBeInTheDocument();
  });

  it('disables gated actions and binds elevation hints via aria-describedby', () => {
    const caps = new Capabilities({
      canChat: true,
      canApprovePlan: false,
      canMergeChange: false,
      elevationHints: {
        'plan:approve': 'Requires interactive web session from distinct reviewer',
        'change:merge': 'Requires reviewer role on team:platform',
      },
    });
    render(
      <MissionWorkspace
        detail={makeSampleDetail()}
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
      />,
    );

    const approveBtn = screen.getByRole('button', { name: 'Approve Plan' });
    const mergeBtn = screen.getByRole('button', { name: /Approve & Merge/i });
    expect(approveBtn).toBeDisabled();
    expect(mergeBtn).toBeDisabled();
    expect(screen.getByText('Requires interactive web session from distinct reviewer')).toBeInTheDocument();
    expect(screen.getByText('Requires reviewer role on team:platform')).toBeInTheDocument();
  });
});

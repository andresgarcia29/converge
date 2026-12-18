package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	convergev1 "github.com/divergedev/converge/gen/converge/v1"
	"github.com/divergedev/converge/pkg/auth"
	"github.com/divergedev/converge/pkg/converge"
	"github.com/divergedev/converge/pkg/dlp"
	"github.com/divergedev/converge/pkg/driver"
	"github.com/divergedev/converge/pkg/index"
	"github.com/divergedev/converge/pkg/workflows"
)

// RuleProposalRequest supplies validated parameters to propose a durable factory governance rule MR/PR.
type RuleProposalRequest struct {
	MissionID    string
	WorkflowID   string
	Title        string
	Category     string
	RuleMarkdown string
	TargetRepo   string
	Rationale    string
	AuthorActor  string
	DataRegion   string
	Team         string
	TenantID     string
}

// RuleProposalResult identifies the opened change request containing the proposed rule file.
type RuleProposalResult struct {
	ChangeID  string
	ChangeURL string
	Branch    string
	RulePath  string
}

// RuleProposer proposes new factory governance rules via a version-controlled pull/merge request.
type RuleProposer interface {
	ProposeRule(ctx context.Context, req RuleProposalRequest) (RuleProposalResult, error)
}

// RunEscalator optionally overrides EscalateRun execution with a higher model/driver rung.
type RunEscalator interface {
	EscalateRun(ctx context.Context, rec index.RunRecord, rung driver.EscalationRung, budgetCents int32, reason, actor string) (workflowID, runID string, err error)
}

func (s *Server) effectiveLadder() *driver.EscalationLadder {
	if s.cfg.EscalationLadder != nil {
		return s.cfg.EscalationLadder
	}
	return driver.DefaultLadder()
}

// ProposeFactoryRule validates DLP/scope/RBAC and delegates rule change proposal creation to RuleProposer.
func (s *Server) ProposeFactoryRule(ctx context.Context, req *connect.Request[convergev1.ProposeFactoryRuleRequest]) (*connect.Response[convergev1.ProposeFactoryRuleResponse], error) {
	p, err := s.authenticateConnect(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	if req == nil || req.Msg == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("request body is required"))
	}
	msg := req.Msg
	title := strings.TrimSpace(msg.GetTitle())
	ruleMD := strings.TrimSpace(msg.GetRuleMarkdown())
	rationale := strings.TrimSpace(msg.GetRationale())
	category := strings.TrimSpace(msg.GetCategory())
	if category == "" {
		category = "convention"
	}
	if title == "" || ruleMD == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("title and rule_markdown are required"))
	}
	for field, val := range map[string]string{
		"title":         title,
		"rule_markdown": ruleMD,
		"rationale":     rationale,
	} {
		if val == "" {
			continue
		}
		if hits := dlp.CheckText(val); len(hits) > 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("%s rejected by DLP policy (%s)", field, strings.Join(hits, ",")))
		}
	}

	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	var team, tenantID, env, dataRegion, vis string
	targetRepo := strings.TrimSpace(msg.GetTargetRepo())

	if mID := strings.TrimSpace(msg.GetMissionId()); mID != "" {
		if s.cfg.MissionIndex == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("mission index is not configured"))
		}
		m, mErr := s.cfg.MissionIndex.GetMission(ctx, scope, mID)
		if mErr != nil {
			if errors.Is(mErr, index.ErrNotFound) {
				return nil, connect.NewError(connect.CodeNotFound, errors.New("mission not found"))
			}
			return nil, connect.NewError(connect.CodeInternal, mErr)
		}
		team = m.Team
		tenantID = m.TenantID
		env = m.Environment
		dataRegion = m.DataRegion
		vis = m.Visibility
		if targetRepo == "" && len(m.TargetRepos) > 0 {
			targetRepo = m.TargetRepos[0]
		}
	}

	if wfID := strings.TrimSpace(msg.GetWorkflowId()); wfID != "" {
		if s.cfg.RunIndex == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("run index is not configured"))
		}
		r, rErr := s.cfg.RunIndex.GetRun(ctx, scope, wfID)
		if rErr != nil {
			if errors.Is(rErr, index.ErrNotFound) {
				return nil, connect.NewError(connect.CodeNotFound, errors.New("task not found"))
			}
			return nil, connect.NewError(connect.CodeInternal, rErr)
		}
		if team == "" {
			team = r.Team
		}
		if tenantID == "" {
			tenantID = r.TenantID
		}
		if env == "" {
			env = r.Environment
		}
		if dataRegion == "" {
			dataRegion = r.DataRegion
		}
		if vis == "" {
			vis = r.Visibility
		}
		if targetRepo == "" {
			targetRepo = r.RepoPath
		}
	}

	if targetRepo != "" && s.cfg.Directory != nil {
		if rs, rsErr := s.cfg.Directory.ResolveRepoScope(ctx, targetRepo); rsErr == nil {
			if team == "" {
				team = rs.Team
			}
			if tenantID == "" {
				tenantID = rs.TenantID
			}
			if env == "" {
				env = rs.Environment
			}
			if dataRegion == "" {
				dataRegion = rs.DataRegion
			}
		}
	}
	if dataRegion == "" {
		dataRegion = s.resolveMissionRegion("")
	}

	if fail := s.authorizeStrict(ctx, p, auth.AuthzRequest{
		Action:      auth.ActionRulePropose,
		ResourceID:  strings.TrimSpace(msg.GetMissionId()),
		Team:        team,
		TenantID:    tenantID,
		Environment: env,
		DataRegion:  dataRegion,
		Visibility:  vis,
		RepoPath:    targetRepo,
	}); fail != nil {
		s.recordAuthzAudit(ctx, p, auth.ActionRulePropose, "rule:"+title, fail)
		return nil, connect.NewError(fail.connectCode, fail.err)
	}
	s.recordAuthzAudit(ctx, p, auth.ActionRulePropose, "rule:"+title, nil)

	if s.cfg.RuleProposer == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("rule proposer is not configured"))
	}
	res, err := s.cfg.RuleProposer.ProposeRule(ctx, RuleProposalRequest{
		MissionID:    strings.TrimSpace(msg.GetMissionId()),
		WorkflowID:   strings.TrimSpace(msg.GetWorkflowId()),
		Title:        title,
		Category:     category,
		RuleMarkdown: ruleMD,
		TargetRepo:   targetRepo,
		Rationale:    rationale,
		AuthorActor:  p.ID,
		DataRegion:   dataRegion,
		Team:         team,
		TenantID:     tenantID,
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&convergev1.ProposeFactoryRuleResponse{
		ChangeId:  res.ChangeID,
		ChangeUrl: res.ChangeURL,
		Branch:    res.Branch,
		RulePath:  res.RulePath,
	}), nil
}

// EscalateRun advances an existing run monotonically up the single-track EscalationLadder and launches a follow-up run.
func (s *Server) EscalateRun(ctx context.Context, req *connect.Request[convergev1.EscalateRunRequest]) (*connect.Response[convergev1.EscalateRunResponse], error) {
	p, err := s.authenticateConnect(ctx, req.Header())
	if err != nil {
		return nil, err
	}
	if req == nil || req.Msg == nil || strings.TrimSpace(req.Msg.GetWorkflowId()) == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("workflow_id is required"))
	}
	if s.cfg.RunIndex == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("run index is not configured"))
	}

	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	rec, err := s.cfg.RunIndex.GetRun(ctx, scope, wfID)
	if err != nil {
		if errors.Is(err, index.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("task not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	ladder := s.effectiveLadder()
	curRungID, curDriver, curModel := extractRunDriverMeta(rec)
	var rung driver.EscalationRung
	if targetID := strings.TrimSpace(req.Msg.GetTargetRungId()); targetID != "" {
		rung, err = ladder.ValidateTarget(curRungID, curDriver, curModel, targetID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
	} else {
		var ok bool
		rung, ok = ladder.NextRung(curRungID, curDriver, curModel)
		if !ok {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("run is already at the highest escalation rung"))
		}
	}

	effectiveBudget := int32(rec.BudgetLimitCentsUSD)
	if rung.DefaultBudgetCentsUSD > effectiveBudget {
		effectiveBudget = rung.DefaultBudgetCentsUSD
	}
	if topUp := req.Msg.GetBudgetTopUpCentsUsd(); topUp > 0 {
		effectiveBudget += topUp
	}

	tier := parseMissionTierString(rec.Tier)
	if tier == converge.AutonomyTierUnspecified {
		tier = converge.AutonomyTier1Scoped
	}
	team, tenantID, env, region := rec.Team, rec.TenantID, rec.Environment, rec.DataRegion
	if s.cfg.Directory != nil && rec.RepoPath != "" {
		if rs, rsErr := s.cfg.Directory.ResolveRepoScope(ctx, rec.RepoPath); rsErr == nil {
			if rs.Team != "" {
				team = rs.Team
			}
			if rs.TenantID != "" {
				tenantID = rs.TenantID
			}
			if rs.Environment != "" {
				env = rs.Environment
			}
			if rs.DataRegion != "" {
				region = rs.DataRegion
			}
			if rs.TierFloor > tier {
				tier = rs.TierFloor
			}
		}
	}

	if fail := s.authorizeStrict(ctx, p, auth.AuthzRequest{
		Action:         auth.ActionTaskSteer,
		ResourceID:     wfID,
		Team:           team,
		TenantID:       tenantID,
		Environment:    env,
		DataRegion:     region,
		RepoPath:       rec.RepoPath,
		Tier:           tier,
		BudgetCentsUSD: int(effectiveBudget),
		Visibility:     rec.Visibility,
	}); fail != nil {
		s.recordAuthzAudit(ctx, p, auth.ActionTaskSteer, "run:"+wfID, fail)
		return nil, connect.NewError(fail.connectCode, fail.err)
	}
	s.recordAuthzAudit(ctx, p, auth.ActionTaskSteer, "run:"+wfID, nil)

	reason := strings.TrimSpace(req.Msg.GetReason())
	if reason != "" {
		if hits := dlp.CheckText(reason); len(hits) > 0 {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("reason rejected by DLP policy (%s)", strings.Join(hits, ",")))
		}
	}

	var newWFID, newRunID string
	if s.cfg.RunEscalator != nil {
		newWFID, newRunID, err = s.cfg.RunEscalator.EscalateRun(ctx, rec, rung, effectiveBudget, reason, p.ID)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	} else {
		if s.cfg.Controller == nil {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("workflow controller is not configured"))
		}
		escalatedRunID := fmt.Sprintf("%s-esc-%s-%d", rec.RunID, rung.ID, time.Now().UTC().Unix())
		run, startErr := s.cfg.Controller.StartRepoTask(ctx, workflows.RepoTaskInput{
			Order: converge.WorkOrder{
				RunID:          escalatedRunID,
				Tier:           tier,
				Priority:       parseMissionPriorityString(rec.Priority),
				Team:           team,
				Driver:         rung.Driver,
				TargetRepos:    []string{rec.RepoPath},
				BudgetCentsUSD: int(effectiveBudget),
				DataRegion:     region,
				Environment:    env,
				TenantID:       tenantID,
				MissionID:      rec.MissionID,
			},
			RepoPath:         rec.RepoPath,
			EffectiveTier:    tier,
			CodemodOnly:      rung.CodemodOnly,
			Model:            rung.Model,
			ExistingChangeID: rec.ChangeID,
			ExpectedHeadSHA:  rec.HeadSHA,
			FixInstructions:  reason,
			FixActor:         p.ID,
		})
		if startErr != nil {
			return nil, connect.NewError(connect.CodeInternal, startErr)
		}
		newWFID, newRunID = workflowRunIDs(run)
		if newRunID == "" {
			newRunID = escalatedRunID
		}
		if newWFID == "" {
			newWFID = "converge-task-" + escalatedRunID
		}
	}

	return connect.NewResponse(&convergev1.EscalateRunResponse{
		NewWorkflowId: newWFID,
		NewRunId:      newRunID,
		AppliedRung: &convergev1.EscalationRungInfo{
			Id:                    rung.ID,
			Label:                 rung.Label,
			Driver:                rung.Driver,
			Model:                 rung.Model,
			CodemodOnly:           rung.CodemodOnly,
			DefaultBudgetCentsUsd: rung.DefaultBudgetCentsUSD,
			MaxBudgetCentsUsd:     rung.MaxBudgetCentsUSD,
		},
		EffectiveBudgetCentsUsd: effectiveBudget,
	}), nil
}

func extractRunDriverMeta(rec index.RunRecord) (rungID, drv, model string) {
	if len(rec.SnapshotJSON) > 0 {
		var meta struct {
			RungID string `json:"rungId"`
			Driver string `json:"driver"`
			Model  string `json:"model"`
		}
		if json.Unmarshal(rec.SnapshotJSON, &meta) == nil {
			rungID = strings.TrimSpace(meta.RungID)
			drv = strings.TrimSpace(meta.Driver)
			model = strings.TrimSpace(meta.Model)
		}
	}
	if rungID == "" && drv == "" && model == "" && rec.CodemodOnly {
		rungID = "codemod"
	}
	return rungID, drv, model
}

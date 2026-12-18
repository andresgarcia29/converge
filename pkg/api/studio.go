package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"

	"connectrpc.com/connect"
	convergev1 "github.com/divergedev/converge/gen/converge/v1"
	"github.com/divergedev/converge/pkg/activities"
	"github.com/divergedev/converge/pkg/auth"
	"github.com/divergedev/converge/pkg/index"
	"github.com/divergedev/converge/pkg/residency"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ControlFlagsWriter persists global factory pause and auto-merge switches.
type ControlFlagsWriter interface {
	SetControlFlags(ctx context.Context, paused, autoMergePaused bool, actor, reason string) (activities.ControlFlags, error)
}

// CanaryResetter inspects and resets canary/fleet circuit breakers.
type CanaryResetter interface {
	ResetCanaryCircuit(ctx context.Context, actor, reason string) error
	IsCanaryCircuitOpen(ctx context.Context) (bool, error)
}

// AuditVerifyRequest bounds WORM audit chain verification.
type AuditVerifyRequest struct {
	Date       string
	MaxRecords int
}

// AuditVerifyResult summarizes WORM hash-chain verification output.
type AuditVerifyResult struct {
	Valid            bool
	RecordsChecked   int
	FirstError       string
	LatestRecordHash string
	SchemaVersion    string
}

// AuditVerifier verifies immutable WORM provenance chains.
type AuditVerifier interface {
	VerifyAuditChain(ctx context.Context, req AuditVerifyRequest) (AuditVerifyResult, error)
}

// DiffFile describes a single modified file in a run's inspected diff.
type DiffFile struct {
	Path      string
	Status    string
	Additions int
	Deletions int
	Patch     string
	Truncated bool
}

// RunDiff contains bounded diff files for a workflow run.
type RunDiff struct {
	WorkflowID string
	RepoPath   string
	BaseSHA    string
	HeadSHA    string
	ChangeID   string
	Files      []DiffFile
	Truncated  bool
	TotalFiles int
}

// DiffReader retrieves sanitized diffs for a scoped workflow run.
type DiffReader interface {
	ReadRunDiff(ctx context.Context, rec index.RunRecord, path string, maxBytes int) (RunDiff, error)
}

// RunArtifact contains a bounded binary artifact (raster screenshots only for Studio display).
type RunArtifact struct {
	WorkflowID  string
	ArtifactID  string
	Name        string
	ContentType string
	Data        []byte
	SHA256      string
	SizeBytes   int64
	CreatedAt   time.Time
}

// ArtifactReader fetches an artifact belonging to a scoped workflow run.
type ArtifactReader interface {
	ReadRunArtifact(ctx context.Context, rec index.RunRecord, artifactID string) (RunArtifact, error)
}

// LeaseInfo describes a currently held repository write lease.
type LeaseInfo struct {
	RepoPath         string
	HolderWorkflowID string
	HolderRunID      string
	Kind             string
	Team             string
	TenantID         string
	DataRegion       string
	AcquiredAt       time.Time
	ExpiresAt        time.Time
}

// LeaseLister lists active repository leases visible within caller ReadScope.
type LeaseLister interface {
	ListLeases(ctx context.Context, scope auth.ReadScope, repoPath string) ([]LeaseInfo, error)
}

// CatalogRepo describes a repository enrolled in the factory catalog.
type CatalogRepo struct {
	RepoPath         string
	VCSHost          string
	DefaultBranch    string
	Team             string
	TenantID         string
	Environment      string
	DataRegion       string
	Visibility       string
	MaxTier          int
	Paused           bool
	AutoMergeAllowed bool
	Tags             []string
}

// CatalogLister lists catalog repositories visible within caller ReadScope.
type CatalogLister interface {
	ListCatalogRepos(ctx context.Context, scope auth.ReadScope, team, tenantID, dataRegion, query string) ([]CatalogRepo, error)
}

func (s *Server) scopedReadScope(ctx context.Context, p auth.Principal) (auth.ReadScope, error) {
	scope, err := s.effectiveAuthorizer().ReadScope(ctx, p)
	if err != nil {
		return auth.ReadScope{}, err
	}
	if s.cfg.Residency != nil && strings.EqualFold(strings.TrimSpace(s.cfg.Residency.Mode), residency.ModeSovereignCell) && strings.TrimSpace(s.cfg.Residency.CellRegion) != "" {
		if len(scope.AllowedRegions) == 0 {
			scope.AllowedRegions = []string{strings.TrimSpace(s.cfg.Residency.CellRegion)}
		}
	}
	return scope, nil
}

func (s *Server) authorizeStrict(ctx context.Context, p auth.Principal, req auth.AuthzRequest) *authFailure {
	req.Principal = p
	if req.ConfirmationBaseURL == "" {
		req.ConfirmationBaseURL = s.cfg.ConfirmationBaseURL
	}
	if s.cfg.Residency != nil && strings.TrimSpace(req.DataRegion) != "" {
		if err := residency.CheckRepoRegion(s.cfg.Residency, req.DataRegion); err != nil {
			return &authFailure{
				httpStatus:  http.StatusForbidden,
				connectCode: connect.CodePermissionDenied,
				code:        "REPO_REGION_DENIED",
				err:         err,
			}
		}
	}
	dec, err := s.effectiveAuthorizer().Authorize(ctx, req)
	if err != nil {
		return &authFailure{
			httpStatus:  http.StatusInternalServerError,
			connectCode: connect.CodeInternal,
			code:        "AUTHZ_ERROR",
			err:         err,
		}
	}
	if !dec.Allowed {
		msg := fmt.Sprintf("%s: %s", dec.Code, dec.Reason)
		if dec.ConfirmationURL != "" {
			msg = fmt.Sprintf("%s (confirm at: %s)", msg, dec.ConfirmationURL)
		}
		return &authFailure{
			httpStatus:  http.StatusForbidden,
			connectCode: connect.CodePermissionDenied,
			code:        dec.Code,
			err:         errors.New(msg),
		}
	}
	return nil
}

func (s *Server) recordAuthzAudit(ctx context.Context, p auth.Principal, action auth.Action, resourceRef string, fail *authFailure) {
	if s.cfg.RunIndex == nil {
		return
	}
	var cellRegion string
	if s.cfg.Residency != nil {
		cellRegion = s.cfg.Residency.CellRegion
	}
	if cellRegion == "" && len(p.AllowedRegions) > 0 {
		cellRegion = p.AllowedRegions[0]
	}
	ev := index.AuthzAuditEvent{
		ID:               fmt.Sprintf("%s-%d", string(action), time.Now().UTC().UnixNano()),
		DataRegion:       cellRegion,
		PrincipalID:      p.ID,
		PrincipalKind:    string(p.Kind),
		CallerChannel:    string(p.Channel),
		DelegatedByAgent: p.DelegatedByAgent,
		Action:           string(action),
		ResourceRef:      resourceRef,
		Allowed:          fail == nil,
		RuleMatched:      "policy",
		CreatedAt:        time.Now().UTC(),
	}
	if fail != nil {
		ev.RuleMatched = fail.code
		ev.Reason = fail.code
	} else {
		ev.Reason = "OK"
	}
	_ = s.cfg.RunIndex.AppendAuthzAudit(ctx, ev)
}

func requireRasterContentType(raw string) (string, error) {
	mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("invalid artifact content type %q", raw)
	}
	mediaType = strings.ToLower(mediaType)
	switch mediaType {
	case "image/png", "image/webp":
		return mediaType, nil
	default:
		return "", fmt.Errorf("disallowed artifact content type %q: only image/png and image/webp are permitted", mediaType)
	}
}

func runRecordToProto(rec index.RunRecord) *convergev1.RunSummary {
	out := &convergev1.RunSummary{
		WorkflowId:          rec.WorkflowID,
		RunId:               rec.RunID,
		Kind:                rec.Kind,
		RepoPath:            rec.RepoPath,
		State:               rec.State,
		WaitingOn:           rec.WaitingOn,
		Attempts:            int32(rec.Attempts),
		MaxAttempts:         int32(rec.MaxAttempts),
		Tier:                rec.Tier,
		ChangeId:            rec.ChangeID,
		ChangeUrl:           rec.ChangeURL,
		HeadSha:             rec.HeadSHA,
		PreviewUrl:          rec.PreviewURL,
		Team:                rec.Team,
		TenantId:            rec.TenantID,
		Environment:         rec.Environment,
		DataRegion:          rec.DataRegion,
		Visibility:          rec.Visibility,
		MissionId:           rec.MissionID,
		Actor:               rec.Actor,
		IntentSummarySha256: rec.IntentSummarySHA256,
		BudgetSpentCentsUsd: int32(rec.SpendCentsUSD),
		BudgetLimitCentsUsd: int32(rec.BudgetLimitCentsUSD),
		ContentRedacted:     rec.ContentRedacted,
		StateVersion:        rec.StateVersion,
	}
	if !rec.CreatedAt.IsZero() {
		out.CreatedAt = timestamppb.New(rec.CreatedAt)
	}
	if !rec.UpdatedAt.IsZero() {
		out.UpdatedAt = timestamppb.New(rec.UpdatedAt)
	}
	return out
}

func runEventToProto(ev index.RunEvent) *convergev1.RunEvent {
	out := &convergev1.RunEvent{
		Seq:         ev.Seq,
		WorkflowId:  ev.WorkflowID,
		EventType:   ev.EventType,
		PayloadJson: string(ev.PayloadJSON),
	}
	if !ev.CreatedAt.IsZero() {
		out.CreatedAt = timestamppb.New(ev.CreatedAt)
	}
	return out
}

func buildMergeGates(rec index.RunRecord) []*convergev1.MergeGateCheck {
	return []*convergev1.MergeGateCheck{
		{
			Name:     "head_sha_pinned",
			Passed:   rec.HeadSHA != "",
			Status:   boolStatus(rec.HeadSHA != ""),
			Detail:   rec.HeadSHA,
			Required: true,
		},
		{
			Name:     "ci_source_sha_match",
			Passed:   rec.CISourceSHA != "" && rec.CISourceSHA == rec.HeadSHA,
			Status:   boolStatus(rec.CISourceSHA != "" && rec.CISourceSHA == rec.HeadSHA),
			Detail:   rec.CISourceSHA,
			Required: true,
		},
		{
			Name:     "protected_paths_clear",
			Passed:   !rec.TouchedProtectedPaths,
			Status:   boolStatus(!rec.TouchedProtectedPaths),
			Required: true,
		},
	}
}

func boolStatus(ok bool) string {
	if ok {
		return "passed"
	}
	return "pending"
}

// ListRuns returns scoped runs matching filter criteria.
func (s *Server) ListRuns(ctx context.Context, req *connect.Request[convergev1.ListRunsRequest]) (*connect.Response[convergev1.ListRunsResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	if s.cfg.RunIndex == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("run index not configured"))
	}
	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	msg := req.Msg
	if msg == nil {
		msg = &convergev1.ListRunsRequest{}
	}
	if !scope.GlobalRead && len(scope.ReadableTeams) == 0 && len(scope.ReadableTenants) == 0 {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("caller has no readable team or tenant scopes"))
	}

	page, err := s.cfg.RunIndex.ListRuns(ctx, scope, index.ListRunsFilter{
		States:      msg.GetStates(),
		RepoPath:    msg.GetRepoPath(),
		Team:        msg.GetTeam(),
		TenantID:    msg.GetTenantId(),
		Environment: msg.GetEnvironment(),
		DataRegion:  msg.GetDataRegion(),
		MissionID:   msg.GetMissionId(),
		PageSize:    int(msg.GetPageSize()),
		PageToken:   msg.GetPageToken(),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	runs := make([]*convergev1.RunSummary, 0, len(page.Runs))
	for _, rec := range page.Runs {
		runs = append(runs, runRecordToProto(rec))
	}
	return connect.NewResponse(&convergev1.ListRunsResponse{
		Runs:          runs,
		NextPageToken: page.NextPageToken,
		TotalCount:    int32(page.TotalCount),
	}), nil
}

func (s *Server) getScopedRunAndAuthorize(ctx context.Context, hdr http.Header, wfID string, action auth.Action) (auth.Principal, auth.ReadScope, index.RunRecord, error) {
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return auth.Principal{}, auth.ReadScope{}, index.RunRecord{}, err
	}
	if s.cfg.RunIndex == nil {
		return auth.Principal{}, auth.ReadScope{}, index.RunRecord{}, connect.NewError(connect.CodeUnimplemented, errors.New("run index not configured"))
	}
	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return auth.Principal{}, auth.ReadScope{}, index.RunRecord{}, connect.NewError(connect.CodeInternal, err)
	}
	rec, err := s.cfg.RunIndex.GetRun(ctx, scope, wfID)
	if err != nil {
		if errors.Is(err, index.ErrNotFound) {
			return auth.Principal{}, auth.ReadScope{}, index.RunRecord{}, connect.NewError(connect.CodeNotFound, errors.New("run not found"))
		}
		return auth.Principal{}, auth.ReadScope{}, index.RunRecord{}, connect.NewError(connect.CodeInternal, err)
	}

	if fail := s.authorize(ctx, auth.AuthzRequest{
		Principal:   p,
		Action:      action,
		ResourceID:  rec.WorkflowID,
		RepoPath:    rec.RepoPath,
		Team:        rec.Team,
		TenantID:    rec.TenantID,
		Environment: rec.Environment,
		DataRegion:  rec.DataRegion,
		Visibility:  rec.Visibility,
	}); fail != nil {
		mapped := mapReadAuthzFailure(action, fail)
		return auth.Principal{}, auth.ReadScope{}, index.RunRecord{}, connect.NewError(mapped.connectCode, mapped.err)
	}
	return p, scope, rec, nil
}

// GetRunDetail returns full workflow execution metadata, gates, and recent events with 404 anti-IDOR masking.
func (s *Server) GetRunDetail(ctx context.Context, req *connect.Request[convergev1.GetRunDetailRequest]) (*connect.Response[convergev1.GetRunDetailResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	if wfID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("workflow_id is required"))
	}
	_, scope, rec, err := s.getScopedRunAndAuthorize(ctx, hdr, wfID, auth.ActionRunRead)
	if err != nil {
		return nil, err
	}

	events, err := s.cfg.RunIndex.ListRunEvents(ctx, scope, wfID, 0, 50)
	if err != nil && !errors.Is(err, index.ErrNotFound) {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	pbEvents := make([]*convergev1.RunEvent, 0, len(events))
	for _, ev := range events {
		pbEvents = append(pbEvents, runEventToProto(ev))
	}

	snap := &convergev1.TaskStateSnapshot{
		RunId:       rec.RunID,
		RepoPath:    rec.RepoPath,
		State:       rec.State,
		Attempts:    int32(rec.Attempts),
		ChangeId:    rec.ChangeID,
		HeadSha:     rec.HeadSHA,
		ChangeUrl:   rec.ChangeURL,
		PreviewUrl:  rec.PreviewURL,
		WaitingOn:   rec.WaitingOn,
		DataRegion:  rec.DataRegion,
		Environment: rec.Environment,
		TenantId:    rec.TenantID,
		Visibility:  rec.Visibility,
	}
	if len(rec.SnapshotJSON) > 0 && !rec.ContentRedacted {
		var parsed struct {
			State      string `json:"state"`
			ChangeURL  string `json:"changeUrl"`
			PreviewURL string `json:"previewUrl"`
		}
		if json.Unmarshal(rec.SnapshotJSON, &parsed) == nil {
			if parsed.ChangeURL != "" {
				snap.ChangeUrl = parsed.ChangeURL
			}
			if parsed.PreviewURL != "" {
				snap.PreviewUrl = parsed.PreviewURL
			}
		}
	}

	return connect.NewResponse(&convergev1.GetRunDetailResponse{
		Detail: &convergev1.RunDetail{
			Summary:      runRecordToProto(rec),
			ActiveStep:   rec.ActiveStep,
			ReasonCode:   rec.ReasonCode,
			MergeGates:   buildMergeGates(rec),
			Snapshot:     snap,
			RecentEvents: pbEvents,
		},
	}), nil
}

// ListActionInbox returns scoped runs currently awaiting human intervention or approval.
func (s *Server) ListActionInbox(ctx context.Context, req *connect.Request[convergev1.ListActionInboxRequest]) (*connect.Response[convergev1.ListActionInboxResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	if s.cfg.RunIndex == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("run index not configured"))
	}
	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	items, err := s.cfg.RunIndex.ListActionInbox(ctx, scope, int(req.Msg.GetLimit()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*convergev1.ActionInboxItem, 0, len(items))
	for _, it := range items {
		pbItem := &convergev1.ActionInboxItem{
			Run:             runRecordToProto(it.Run),
			RequiredAction:  it.RequiredAction,
			WaitingOn:       it.WaitingOn,
			ReasonCode:      it.ReasonCode,
			ConfirmationUrl: it.ConfirmationURL,
		}
		if !it.Since.IsZero() {
			pbItem.Since = timestamppb.New(it.Since)
		}
		out = append(out, pbItem)
	}
	return connect.NewResponse(&convergev1.ListActionInboxResponse{Items: out}), nil
}

// ListLeases lists active repository write leases filtered by caller ReadScope.
func (s *Server) ListLeases(ctx context.Context, req *connect.Request[convergev1.ListLeasesRequest]) (*connect.Response[convergev1.ListLeasesResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if s.cfg.LeaseLister == nil {
		return connect.NewResponse(&convergev1.ListLeasesResponse{}), nil
	}
	leases, err := s.cfg.LeaseLister.ListLeases(ctx, scope, req.Msg.GetRepoPath())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	out := make([]*convergev1.LeaseInfo, 0, len(leases))
	for _, l := range leases {
		if !index.ScopeAllows(scope, index.RunRecord{Team: l.Team, TenantID: l.TenantID, DataRegion: l.DataRegion, Visibility: auth.VisibilityTeamScoped}) {
			continue
		}
		pbLease := &convergev1.LeaseInfo{
			RepoPath:         l.RepoPath,
			HolderWorkflowId: l.HolderWorkflowID,
			HolderRunId:      l.HolderRunID,
			Kind:             l.Kind,
			Team:             l.Team,
			DataRegion:       l.DataRegion,
		}
		if !l.AcquiredAt.IsZero() {
			pbLease.AcquiredAt = timestamppb.New(l.AcquiredAt)
		}
		if !l.ExpiresAt.IsZero() {
			pbLease.ExpiresAt = timestamppb.New(l.ExpiresAt)
		}
		out = append(out, pbLease)
	}
	return connect.NewResponse(&convergev1.ListLeasesResponse{Leases: out}), nil
}

// ListCatalogRepos lists enrolled catalog repositories filtered by caller ReadScope.
func (s *Server) ListCatalogRepos(ctx context.Context, req *connect.Request[convergev1.ListCatalogReposRequest]) (*connect.Response[convergev1.ListCatalogReposResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	msg := req.Msg
	if msg == nil {
		msg = &convergev1.ListCatalogReposRequest{}
	}

	var repos []CatalogRepo
	if s.cfg.CatalogLister != nil {
		repos, err = s.cfg.CatalogLister.ListCatalogRepos(ctx, scope, msg.GetTeam(), msg.GetTenantId(), msg.GetDataRegion(), msg.GetQuery())
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}

	out := make([]*convergev1.CatalogRepo, 0, len(repos))
	q := strings.ToLower(strings.TrimSpace(msg.GetQuery()))
	for _, r := range repos {
		if !index.ScopeAllows(scope, index.RunRecord{Team: r.Team, TenantID: r.TenantID, DataRegion: r.DataRegion, Visibility: r.Visibility}) {
			continue
		}
		if msg.GetTeam() != "" && !strings.EqualFold(r.Team, msg.GetTeam()) {
			continue
		}
		if msg.GetTenantId() != "" && !strings.EqualFold(r.TenantID, msg.GetTenantId()) {
			continue
		}
		if msg.GetDataRegion() != "" && !strings.EqualFold(r.DataRegion, msg.GetDataRegion()) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(r.RepoPath), q) && !strings.Contains(strings.ToLower(r.Team), q) {
			continue
		}
		out = append(out, &convergev1.CatalogRepo{
			RepoPath:         r.RepoPath,
			VcsHost:          r.VCSHost,
			DefaultBranch:    r.DefaultBranch,
			Team:             r.Team,
			TenantId:         r.TenantID,
			Environment:      r.Environment,
			DataRegion:       r.DataRegion,
			Visibility:       r.Visibility,
			MaxTier:          int32(r.MaxTier),
			Paused:           r.Paused,
			AutoMergeAllowed: r.AutoMergeAllowed,
			Tags:             r.Tags,
		})
	}
	return connect.NewResponse(&convergev1.ListCatalogReposResponse{Repos: out}), nil
}

// GetFactorySummary aggregates scoped factory metrics and live control switch state.
func (s *Server) GetFactorySummary(ctx context.Context, req *connect.Request[convergev1.GetFactorySummaryRequest]) (*connect.Response[convergev1.GetFactorySummaryResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	if s.cfg.RunIndex == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("run index not configured"))
	}
	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if !scope.GlobalRead && len(scope.ReadableTeams) == 0 && len(scope.ReadableTenants) == 0 {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("FORBIDDEN: principal lacks run:read scope"))
	}
	var sumTeam, sumTenant, sumRegion string
	if len(scope.ReadableTeams) > 0 {
		sumTeam = scope.ReadableTeams[0]
	}
	if len(scope.ReadableTenants) > 0 {
		sumTenant = scope.ReadableTenants[0]
	}
	if len(scope.AllowedRegions) > 0 {
		sumRegion = scope.AllowedRegions[0]
	}
	if fail := s.authorize(ctx, auth.AuthzRequest{
		Principal:  p,
		Action:     auth.ActionRunRead,
		Team:       sumTeam,
		TenantID:   sumTenant,
		DataRegion: sumRegion,
	}); fail != nil {
		return nil, connect.NewError(fail.connectCode, fail.err)
	}
	var window time.Duration
	if req.Msg != nil && req.Msg.GetWindow() != nil {
		window = req.Msg.GetWindow().AsDuration()
	}
	sum, err := s.cfg.RunIndex.GetFactorySummary(ctx, scope, window)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	var flags activities.ControlFlags
	if s.cfg.ControlFlags != nil {
		flags, _ = s.cfg.ControlFlags.GetControlFlags(ctx)
	}
	var canaryOpen bool
	if s.cfg.CanaryResetter != nil {
		canaryOpen, _ = s.cfg.CanaryResetter.IsCanaryCircuitOpen(ctx)
	}
	return connect.NewResponse(&convergev1.GetFactorySummaryResponse{
		Summary: &convergev1.FactorySummary{
			ActiveRuns:          int32(sum.ActiveRuns),
			QueuedRuns:          int32(sum.QueuedRuns),
			EscalatedRuns:       int32(sum.EscalatedRuns),
			WaitingApprovalRuns: int32(sum.WaitingApprovalRuns),
			MergedRuns:          int32(sum.MergedRuns),
			FailedRuns:          int32(sum.FailedRuns),
			TotalRuns:           int32(sum.TotalRuns),
			SpendCentsUsd:       sum.SpendCentsUSD,
			AvgAttempts:         sum.AvgAttempts,
			CanaryCircuitOpen:   canaryOpen,
			ControlFlags:        ControlFlagsToProto(flags),
			WindowStart:         timestamppb.New(sum.WindowStart),
			WindowEnd:           timestamppb.New(sum.WindowEnd),
		},
	}), nil
}

// GetRunDiff retrieves bounded diff files for a scoped workflow run with 404 anti-IDOR masking.
func (s *Server) GetRunDiff(ctx context.Context, req *connect.Request[convergev1.GetRunDiffRequest]) (*connect.Response[convergev1.GetRunDiffResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	if wfID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("workflow_id is required"))
	}
	_, _, rec, err := s.getScopedRunAndAuthorize(ctx, hdr, wfID, auth.ActionDiffRead)
	if err != nil {
		return nil, err
	}
	if s.cfg.DiffReader == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("diff reader not configured"))
	}
	diff, err := s.cfg.DiffReader.ReadRunDiff(ctx, rec, req.Msg.GetPath(), int(req.Msg.GetMaxBytes()))
	if err != nil {
		if errors.Is(err, index.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("diff not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	files := make([]*convergev1.DiffFile, 0, len(diff.Files))
	for _, f := range diff.Files {
		files = append(files, &convergev1.DiffFile{
			Path:      f.Path,
			Status:    f.Status,
			Additions: int32(f.Additions),
			Deletions: int32(f.Deletions),
			Patch:     f.Patch,
			Truncated: f.Truncated,
		})
	}
	return connect.NewResponse(&convergev1.GetRunDiffResponse{
		Diff: &convergev1.RunDiff{
			WorkflowId: diff.WorkflowID,
			RepoPath:   diff.RepoPath,
			BaseSha:    diff.BaseSHA,
			HeadSha:    diff.HeadSHA,
			ChangeId:   diff.ChangeID,
			Files:      files,
			Truncated:  diff.Truncated,
			TotalFiles: int32(diff.TotalFiles),
		},
	}), nil
}

// GetRunArtifact fetches a scoped run artifact, strictly enforcing the raster-only allowlist (image/png, image/webp).
func (s *Server) GetRunArtifact(ctx context.Context, req *connect.Request[convergev1.GetRunArtifactRequest]) (*connect.Response[convergev1.GetRunArtifactResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	artID := strings.TrimSpace(req.Msg.GetArtifactId())
	if wfID == "" || artID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("workflow_id and artifact_id are required"))
	}
	_, _, rec, err := s.getScopedRunAndAuthorize(ctx, hdr, wfID, auth.ActionArtifactRead)
	if err != nil {
		return nil, err
	}
	if s.cfg.ArtifactReader == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("artifact reader not configured"))
	}
	art, err := s.cfg.ArtifactReader.ReadRunArtifact(ctx, rec, artID)
	if err != nil {
		if errors.Is(err, index.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("artifact not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	ct, err := requireRasterContentType(art.ContentType)
	if err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	pbArt := &convergev1.RunArtifact{
		WorkflowId:  art.WorkflowID,
		ArtifactId:  art.ArtifactID,
		Name:        art.Name,
		ContentType: ct,
		Data:        art.Data,
		Sha256:      art.SHA256,
		SizeBytes:   art.SizeBytes,
	}
	if !art.CreatedAt.IsZero() {
		pbArt.CreatedAt = timestamppb.New(art.CreatedAt)
	}
	return connect.NewResponse(&convergev1.GetRunArtifactResponse{Artifact: pbArt}), nil
}

// WatchRunEvents server-streams missed and live workflow execution events until context cancellation.
func (s *Server) WatchRunEvents(ctx context.Context, req *connect.Request[convergev1.WatchRunEventsRequest], stream *connect.ServerStream[convergev1.WatchRunEventsResponse]) error {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	wfID := strings.TrimSpace(req.Msg.GetWorkflowId())
	if wfID == "" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("workflow_id is required"))
	}
	_, scope, rec, err := s.getScopedRunAndAuthorize(ctx, hdr, wfID, auth.ActionRunRead)
	if err != nil {
		return err
	}
	afterSeq := req.Msg.GetAfterSeq()

	if s.cfg.Stream != nil {
		ch, unsub, err := s.cfg.Stream.Subscribe(ctx, rec.WorkflowID, afterSeq)
		if err != nil {
			return connect.NewError(connect.CodeInternal, err)
		}
		defer unsub()
		for {
			select {
			case <-ctx.Done():
				return nil
			case ev, ok := <-ch:
				if !ok {
					return nil
				}
				if err := stream.Send(&convergev1.WatchRunEventsResponse{Event: runEventToProto(ev)}); err != nil {
					return err
				}
			}
		}
	}

	// Polling fallback when StreamBroker is not explicitly wired.
	cursor := afterSeq
	sendBacklog := func() error {
		events, err := s.cfg.RunIndex.ListRunEvents(ctx, scope, rec.WorkflowID, cursor, 200)
		if err != nil {
			return err
		}
		for _, ev := range events {
			if ev.Seq <= cursor {
				continue
			}
			if err := stream.Send(&convergev1.WatchRunEventsResponse{Event: runEventToProto(ev)}); err != nil {
				return err
			}
			cursor = ev.Seq
		}
		return nil
	}
	if err := sendBacklog(); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return connect.NewError(connect.CodeInternal, err)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := sendBacklog(); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				return connect.NewError(connect.CodeInternal, err)
			}
		}
	}
}

// SetControlFlags updates emergency kill switches; strictly requires WEB_INTERACTIVE + fresh auth + CSRF + flags:write.
func (s *Server) SetControlFlags(ctx context.Context, req *connect.Request[convergev1.SetControlFlagsRequest]) (*connect.Response[convergev1.SetControlFlagsResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	fail := s.authorizeStrict(ctx, p, auth.AuthzRequest{Action: auth.ActionFlagsWrite, ResourceID: "control-flags"})
	s.recordAuthzAudit(ctx, p, auth.ActionFlagsWrite, "control-flags", fail)
	if fail != nil {
		return nil, connect.NewError(fail.connectCode, fail.err)
	}
	if s.cfg.ControlFlagsWriter == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("control flags writer not configured"))
	}
	flags, err := s.cfg.ControlFlagsWriter.SetControlFlags(ctx, req.Msg.GetPaused(), req.Msg.GetAutoMergePaused(), p.ID, req.Msg.GetReason())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&convergev1.SetControlFlagsResponse{
		Flags:     ControlFlagsToProto(flags),
		Actor:     p.ID,
		UpdatedAt: timestamppb.New(time.Now().UTC()),
	}), nil
}

// ResetCanaryCircuit resets the fleet canary breaker; strictly requires WEB_INTERACTIVE + fresh auth + CSRF + canary:reset.
func (s *Server) ResetCanaryCircuit(ctx context.Context, req *connect.Request[convergev1.ResetCanaryCircuitRequest]) (*connect.Response[convergev1.ResetCanaryCircuitResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	fail := s.authorizeStrict(ctx, p, auth.AuthzRequest{Action: auth.ActionCanaryReset, ResourceID: "canary-circuit"})
	s.recordAuthzAudit(ctx, p, auth.ActionCanaryReset, "canary-circuit", fail)
	if fail != nil {
		return nil, connect.NewError(fail.connectCode, fail.err)
	}
	if s.cfg.CanaryResetter == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("canary resetter not configured"))
	}
	if err := s.cfg.CanaryResetter.ResetCanaryCircuit(ctx, p.ID, req.Msg.GetReason()); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&convergev1.ResetCanaryCircuitResponse{
		CircuitReset: true,
		Actor:        p.ID,
		ResetAt:      timestamppb.New(time.Now().UTC()),
	}), nil
}

// VerifyAuditChain checks WORM hash-chain integrity; requires audit:verify.
func (s *Server) VerifyAuditChain(ctx context.Context, req *connect.Request[convergev1.VerifyAuditChainRequest]) (*connect.Response[convergev1.VerifyAuditChainResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	fail := s.authorizeStrict(ctx, p, auth.AuthzRequest{Action: auth.ActionAuditVerify, ResourceID: req.Msg.GetDate()})
	s.recordAuthzAudit(ctx, p, auth.ActionAuditVerify, "audit-chain:"+req.Msg.GetDate(), fail)
	if fail != nil {
		return nil, connect.NewError(fail.connectCode, fail.err)
	}
	if s.cfg.AuditVerifier == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("audit verifier not configured"))
	}
	res, err := s.cfg.AuditVerifier.VerifyAuditChain(ctx, AuditVerifyRequest{
		Date:       req.Msg.GetDate(),
		MaxRecords: int(req.Msg.GetMaxRecords()),
	})
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&convergev1.VerifyAuditChainResponse{
		Valid:            res.Valid,
		RecordsChecked:   int32(res.RecordsChecked),
		FirstError:       res.FirstError,
		LatestRecordHash: res.LatestRecordHash,
		SchemaVersion:    res.SchemaVersion,
	}), nil
}

// RedactMissionContent scrubs Class A operational content for a scoped mission/run; strictly requires WEB_INTERACTIVE + fresh auth + CSRF + mission:redact.
func (s *Server) RedactMissionContent(ctx context.Context, req *connect.Request[convergev1.RedactMissionContentRequest]) (*connect.Response[convergev1.RedactMissionContentResponse], error) {
	var hdr http.Header
	if req != nil {
		hdr = req.Header()
	}
	targetID := strings.TrimSpace(req.Msg.GetTargetId())
	if targetID == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("target_id is required"))
	}
	p, err := s.authenticateConnect(ctx, hdr)
	if err != nil {
		return nil, err
	}
	if s.cfg.RunIndex == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("run index not configured"))
	}
	scope, err := s.scopedReadScope(ctx, p)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	authReq := auth.AuthzRequest{Action: auth.ActionMissionRedact, ResourceID: targetID}
	foundRunOrMission := false
	if rec, lookupErr := s.cfg.RunIndex.GetRun(ctx, scope, targetID); lookupErr == nil {
		foundRunOrMission = true
		authReq.Team = rec.Team
		authReq.TenantID = rec.TenantID
		authReq.Environment = rec.Environment
		authReq.DataRegion = rec.DataRegion
		authReq.RepoPath = rec.RepoPath
		authReq.Visibility = rec.Visibility
	} else if s.cfg.MissionIndex != nil {
		if mRec, mErr := s.cfg.MissionIndex.GetMission(ctx, scope, targetID); mErr == nil {
			foundRunOrMission = true
			authReq.Team = mRec.Team
			authReq.TenantID = mRec.TenantID
			authReq.Environment = mRec.Environment
			authReq.DataRegion = mRec.DataRegion
			authReq.Visibility = mRec.Visibility
			if len(mRec.TargetRepos) > 0 {
				authReq.RepoPath = mRec.TargetRepos[0]
			}
		}
	}
	if !foundRunOrMission {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("target not found"))
	}
	fail := s.authorizeStrict(ctx, p, authReq)
	s.recordAuthzAudit(ctx, p, auth.ActionMissionRedact, targetID, fail)
	if fail != nil {
		return nil, connect.NewError(fail.connectCode, fail.err)
	}

	res, err := s.cfg.RunIndex.RedactMissionContent(ctx, scope, targetID, p.ID, req.Msg.GetReason())
	if err != nil {
		if errors.Is(err, index.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, errors.New("target not found"))
		}
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&convergev1.RedactMissionContentResponse{
		Redacted:     res.Redacted,
		RowsAffected: res.RowsAffected,
		TargetId:     res.TargetID,
		RedactedAt:   timestamppb.New(res.RedactedAt),
	}), nil
}

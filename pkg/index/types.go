package index

import (
	"embed"
	"errors"
	"time"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// ErrNotFound is returned when a record does not exist or falls outside the caller's ReadScope.
var ErrNotFound = errors.New("index: not found")

// RunRecord stores projected workflow execution state and Class B scoping metadata.
type RunRecord struct {
	WorkflowID            string     `json:"workflowId"`
	RunID                 string     `json:"runId"`
	MissionID             string     `json:"missionId,omitempty"`
	Kind                  string     `json:"kind"`
	DataRegion            string     `json:"dataRegion"`
	Team                  string     `json:"team"`
	Environment           string     `json:"environment,omitempty"`
	TenantID              string     `json:"tenantId,omitempty"`
	RepoPath              string     `json:"repoPath"`
	Visibility            string     `json:"visibility"`
	Tier                  string     `json:"tier,omitempty"`
	Priority              string     `json:"priority,omitempty"`
	State                 string     `json:"state"`
	Outcome               string     `json:"outcome,omitempty"`
	ActiveStep            string     `json:"activeStep,omitempty"`
	ReasonCode            string     `json:"reasonCode,omitempty"`
	WaitingOn             string     `json:"waitingOn,omitempty"`
	Attempts              int        `json:"attempts"`
	MaxAttempts           int        `json:"maxAttempts"`
	ChangeID              string     `json:"changeId,omitempty"`
	ChangeURL             string     `json:"changeUrl,omitempty"`
	PreviewURL            string     `json:"previewUrl,omitempty"`
	HeadSHA               string     `json:"headSha,omitempty"`
	CISourceSHA           string     `json:"ciSourceSha,omitempty"`
	CodemodOnly           bool       `json:"codemodOnly"`
	TouchedProtectedPaths bool       `json:"touchedProtectedPaths"`
	MergeConfidence       int        `json:"mergeConfidence"`
	SpendCentsUSD         int        `json:"spendCentsUsd"`
	BudgetLimitCentsUSD   int        `json:"budgetLimitCentsUsd"`
	Actor                 string     `json:"actor,omitempty"`
	IntentSummarySHA256   string     `json:"intentSummarySha256,omitempty"`
	SnapshotJSON          []byte     `json:"snapshotJson,omitempty"`
	ContentRedacted       bool       `json:"contentRedacted"`
	StateVersion          int64      `json:"stateVersion"`
	ContentExpiresAt      *time.Time `json:"contentExpiresAt,omitempty"`
	CreatedAt             time.Time  `json:"createdAt"`
	UpdatedAt             time.Time  `json:"updatedAt"`
}

// ListRunsFilter scopes and paginates ListRuns queries.
type ListRunsFilter struct {
	States      []string `json:"states,omitempty"`
	RepoPath    string   `json:"repoPath,omitempty"`
	Team        string   `json:"team,omitempty"`
	TenantID    string   `json:"tenantId,omitempty"`
	Environment string   `json:"environment,omitempty"`
	DataRegion  string   `json:"dataRegion,omitempty"`
	MissionID   string   `json:"missionId,omitempty"`
	PageSize    int      `json:"pageSize,omitempty"`
	PageToken   string   `json:"pageToken,omitempty"`
}

// ListRunsPage returns a scoped page of run records.
type ListRunsPage struct {
	Runs          []RunRecord `json:"runs"`
	NextPageToken string      `json:"nextPageToken,omitempty"`
	TotalCount    int         `json:"totalCount"`
}

// ActionInboxItem represents a run currently waiting on human action.
type ActionInboxItem struct {
	Run             RunRecord `json:"run"`
	RequiredAction  string    `json:"requiredAction"`
	WaitingOn       string    `json:"waitingOn"`
	ReasonCode      string    `json:"reasonCode,omitempty"`
	ConfirmationURL string    `json:"confirmationUrl,omitempty"`
	Since           time.Time `json:"since"`
}

// FactorySummary aggregates scoped fleet metrics over a rolling window.
type FactorySummary struct {
	ActiveRuns          int       `json:"activeRuns"`
	QueuedRuns          int       `json:"queuedRuns"`
	EscalatedRuns       int       `json:"escalatedRuns"`
	WaitingApprovalRuns int       `json:"waitingApprovalRuns"`
	MergedRuns          int       `json:"mergedRuns"`
	FailedRuns          int       `json:"failedRuns"`
	TotalRuns           int       `json:"totalRuns"`
	SpendCentsUSD       int64     `json:"spendCentsUsd"`
	AvgAttempts         float64   `json:"avgAttempts"`
	WindowStart         time.Time `json:"windowStart"`
	WindowEnd           time.Time `json:"windowEnd"`
}

// RunEvent is a monotonically ordered execution event for a single workflow run.
type RunEvent struct {
	Seq         int64     `json:"seq"`
	WorkflowID  string    `json:"workflowId"`
	EventType   string    `json:"eventType"`
	PayloadJSON []byte    `json:"payloadJson"`
	CreatedAt   time.Time `json:"createdAt"`
}

// AuthzAuditEvent records an authorization decision as Class B metadata (zero free-text snippets).
type AuthzAuditEvent struct {
	ID               string    `json:"id"`
	DataRegion       string    `json:"dataRegion"`
	PrincipalID      string    `json:"principalId"`
	PrincipalKind    string    `json:"principalKind"`
	CallerChannel    string    `json:"callerChannel"`
	DelegatedByAgent string    `json:"delegatedByAgent,omitempty"`
	Action           string    `json:"action"`
	ResourceRef      string    `json:"resourceRef"`
	Allowed          bool      `json:"allowed"`
	RuleMatched      string    `json:"ruleMatched"`
	Reason           string    `json:"reason"`
	CreatedAt        time.Time `json:"createdAt"`
}

// RedactResult summarizes Class A operational content scrubbing for a mission or workflow.
type RedactResult struct {
	TargetID     string    `json:"targetId"`
	Redacted     bool      `json:"redacted"`
	RowsAffected int64     `json:"rowsAffected"`
	RedactedAt   time.Time `json:"redactedAt"`
}

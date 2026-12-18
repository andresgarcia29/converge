package workflows

import "github.com/divergedev/converge/pkg/converge"

const (
	// SignalAcquireLease requests an exclusive short-lived repository write lease.
	SignalAcquireLease = "converge.lease.acquire"
	// SignalReleaseLease releases a previously granted repository write lease.
	SignalReleaseLease = "converge.lease.release"
	// SignalLeaseGranted notifies a waiting workflow that it holds the repository lease at Epoch.
	SignalLeaseGranted = "converge.lease.granted"
	// QueryLeaseState returns a read-only snapshot of the current lease holder and queue depth.
	QueryLeaseState = "converge.lease.state"

	// SignalCIResult delivers an authoritative CI verification outcome to RepoTaskWorkflow.
	SignalCIResult = "converge.task.ci_result"
	// SignalReviewVerdict delivers an independent judge decision to RepoTaskWorkflow.
	SignalReviewVerdict = "converge.task.review_verdict"
	// SignalAbort cancels an active RepoTaskWorkflow gracefully.
	SignalAbort = "converge.task.abort"
	// QueryTaskState returns a read-only state snapshot matching FactoryControlPlane.tla.
	QueryTaskState = "converge.task.state"

	// QueryRolloutState returns progress counters for FleetRolloutWorkflow or FactoryRunWorkflow.
	QueryRolloutState = "converge.rollout.state"
)

// LeaseAcquireSignal requests the short-lived per-repo mutation lock.
type LeaseAcquireSignal struct {
	RequesterWorkflowID string            `json:"requesterWorkflowId"`
	Priority            converge.Priority `json:"priority"`
	Purpose             string            `json:"purpose"` // "PUBLISHING" | "MERGING"
}

// LeaseReleaseSignal relinquishes a granted lease for a matching Epoch.
type LeaseReleaseSignal struct {
	RequesterWorkflowID string `json:"requesterWorkflowId"`
	Epoch               uint64 `json:"epoch"`
}

// LeaseGrant notifies the requester workflow that it now holds the repo write lease.
type LeaseGrant struct {
	RepoPath string `json:"repoPath"`
	Epoch    uint64 `json:"epoch"`
	Purpose  string `json:"purpose"`
}

// LeaseStateSnapshot is returned by QueryLeaseState.
type LeaseStateSnapshot struct {
	RepoPath        string `json:"repoPath"`
	Holder          string `json:"holder,omitempty"`
	Epoch           uint64 `json:"epoch"`
	QueueDepth      int    `json:"queueDepth"`
	EventsProcessed int    `json:"eventsProcessed"`
}

// CIResultSignal carries authoritative CI verification results for a head commit SHA.
type CIResultSignal struct {
	HeadSHA       string `json:"headSha"`
	SourceSHA     string `json:"sourceSha"`
	Passed        bool   `json:"passed"`
	Diagnostic    string `json:"diagnostic,omitempty"`
	FailureDigest string `json:"failureDigest,omitempty"`
}

// ReviewVerdictSignal carries an independent judge verdict for a pull/merge request head SHA.
type ReviewVerdictSignal struct {
	Decision converge.ReviewDecision `json:"decision"`
}

// AbortSignal requests graceful cancellation of a running task.
type AbortSignal struct {
	Reason string `json:"reason"`
	Actor  string `json:"actor,omitempty"`
}

// TaskStateSnapshot reflects live RepoTaskWorkflow progress (read-only query).
type TaskStateSnapshot struct {
	RunID       string `json:"runId"`
	RepoPath    string `json:"repoPath"`
	State       string `json:"state"`
	Attempts    int    `json:"attempts"`
	ChangeID    string `json:"changeId,omitempty"`
	HeadSHA     string `json:"headSha,omitempty"`
	ChangeURL   string `json:"changeUrl,omitempty"`
	PreviewURL  string `json:"previewUrl,omitempty"`
	WaitingOn   string `json:"waitingOn,omitempty"`
	DataRegion  string `json:"dataRegion,omitempty"`
	Environment string `json:"environment,omitempty"`
	TenantID    string `json:"tenantId,omitempty"`
	Visibility  string `json:"visibility,omitempty"`
}

// RolloutStateSnapshot tracks wave/level progress for FleetRolloutWorkflow and FactoryRunWorkflow.
type RolloutStateSnapshot struct {
	RunID        string `json:"runId"`
	TotalRepos   int    `json:"totalRepos"`
	Completed    int    `json:"completed"`
	Merged       int    `json:"merged"`
	Escalated    int    `json:"escalated"`
	Failed       int    `json:"failed"`
	Cancelled    int    `json:"cancelled"`
	HaltedReason string `json:"haltedReason,omitempty"`
}

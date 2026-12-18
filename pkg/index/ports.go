package index

import (
	"context"
	"time"

	"github.com/divergedev/converge/pkg/auth"
)

// RunIndex stores multi-tenant workflow projections, run event timelines, and Class B audit trails.
type RunIndex interface {
	UpsertRun(ctx context.Context, rec RunRecord) error
	GetRun(ctx context.Context, scope auth.ReadScope, workflowID string) (RunRecord, error)
	ListRuns(ctx context.Context, scope auth.ReadScope, filter ListRunsFilter) (ListRunsPage, error)
	ListActionInbox(ctx context.Context, scope auth.ReadScope, limit int) ([]ActionInboxItem, error)
	GetFactorySummary(ctx context.Context, scope auth.ReadScope, window time.Duration) (FactorySummary, error)
	AppendRunEvent(ctx context.Context, workflowID, eventType string, payload []byte) (RunEvent, error)
	ListRunEvents(ctx context.Context, scope auth.ReadScope, workflowID string, afterSeq int64, limit int) ([]RunEvent, error)
	AppendAuthzAudit(ctx context.Context, ev AuthzAuditEvent) error
	RedactMissionContent(ctx context.Context, scope auth.ReadScope, targetID, actor, reason string) (RedactResult, error)
	PurgeExpiredContent(ctx context.Context, now time.Time) (int64, error)
	Close() error
}

// StreamBroker delivers live RunEvent notifications across in-process or multi-replica workers.
type StreamBroker interface {
	Publish(ctx context.Context, workflowID string, ev RunEvent) error
	Subscribe(ctx context.Context, workflowID string, afterSeq int64) (<-chan RunEvent, func(), error)
}

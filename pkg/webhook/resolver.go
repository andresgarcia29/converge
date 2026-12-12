package webhook

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"go.temporal.io/api/workflowservice/v1"
	sdkclient "go.temporal.io/sdk/client"
	"go.temporal.io/sdk/converter"

	"github.com/divergedev/converge/pkg/workflows"
)

// MemoryWorkflowResolver maintains a thread-safe in-memory index mapping
// (repoPath, changeID) pairs to active Temporal workflow IDs.
type MemoryWorkflowResolver struct {
	mu       sync.RWMutex
	bindings map[string]string
}

// NewMemoryWorkflowResolver constructs an empty MemoryWorkflowResolver.
func NewMemoryWorkflowResolver() *MemoryWorkflowResolver {
	return &MemoryWorkflowResolver{
		bindings: make(map[string]string),
	}
}

// Bind records a mapping from (repoPath, changeID) to workflowID.
func (r *MemoryWorkflowResolver) Bind(repoPath, changeID, workflowID string) {
	k := bindingKey(repoPath, changeID)
	wf := strings.TrimSpace(workflowID)
	if r == nil || k == "" || wf == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bindings[k] = wf
}

// Unbind removes any stored workflow mapping for (repoPath, changeID).
func (r *MemoryWorkflowResolver) Unbind(repoPath, changeID string) {
	k := bindingKey(repoPath, changeID)
	if r == nil || k == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.bindings, k)
}

// ResolveWorkflowID returns the bound workflow ID for (repoPath, changeID).
func (r *MemoryWorkflowResolver) ResolveWorkflowID(_ context.Context, repoPath, changeID string) (string, error) {
	k := bindingKey(repoPath, changeID)
	if r == nil || k == "" {
		return "", fmt.Errorf("workflow binding not found for %q #%q", repoPath, changeID)
	}
	r.mu.RLock()
	wf, ok := r.bindings[k]
	r.mu.RUnlock()
	if !ok {
		return "", fmt.Errorf("workflow binding not found for %q #%q", repoPath, changeID)
	}
	return wf, nil
}

// TemporalWorkflowLister captures the Temporal client operations needed to look up running
// workflows on cache miss across stateless worker replicas.
type TemporalWorkflowLister interface {
	ListWorkflow(ctx context.Context, request *workflowservice.ListWorkflowExecutionsRequest) (*workflowservice.ListWorkflowExecutionsResponse, error)
	QueryWorkflow(ctx context.Context, workflowID string, runID string, queryType string, args ...interface{}) (converter.EncodedValue, error)
}

var _ TemporalWorkflowLister = (sdkclient.Client)(nil)

// TemporalWorkflowResolver combines an in-memory binding cache with Temporal Visibility
// lookup + workflow query fallback so any worker replica can route incoming webhooks.
type TemporalWorkflowResolver struct {
	cache     *MemoryWorkflowResolver
	lister    TemporalWorkflowLister
	namespace string
}

// NewTemporalWorkflowResolver constructs a multi-replica resolver backed by Temporal Visibility.
func NewTemporalWorkflowResolver(lister TemporalWorkflowLister, namespace string) *TemporalWorkflowResolver {
	ns := strings.TrimSpace(namespace)
	if ns == "" {
		ns = sdkclient.DefaultNamespace
	}
	return &TemporalWorkflowResolver{
		cache:     NewMemoryWorkflowResolver(),
		lister:    lister,
		namespace: ns,
	}
}

// Bind stores a local (repoPath, changeID) -> workflowID mapping in the warm cache.
func (r *TemporalWorkflowResolver) Bind(repoPath, changeID, workflowID string) {
	if r == nil {
		return
	}
	r.cache.Bind(repoPath, changeID, workflowID)
}

// Unbind removes a (repoPath, changeID) entry from the local cache.
func (r *TemporalWorkflowResolver) Unbind(repoPath, changeID string) {
	if r == nil {
		return
	}
	r.cache.Unbind(repoPath, changeID)
}

// ResolveWorkflowID checks the local cache first and falls back to listing & querying running
// RepoTaskWorkflow executions in Temporal on cache miss.
func (r *TemporalWorkflowResolver) ResolveWorkflowID(ctx context.Context, repoPath, changeID string) (string, error) {
	if r == nil {
		return "", fmt.Errorf("workflow binding not found for %q #%q", repoPath, changeID)
	}
	if wfID, err := r.cache.ResolveWorkflowID(ctx, repoPath, changeID); err == nil {
		return wfID, nil
	}
	if r.lister == nil {
		return "", fmt.Errorf("workflow binding not found for %q #%q", repoPath, changeID)
	}

	resp, err := r.lister.ListWorkflow(ctx, &workflowservice.ListWorkflowExecutionsRequest{
		Namespace: r.namespace,
		PageSize:  100,
		Query:     "WorkflowType = 'RepoTaskWorkflow' AND ExecutionStatus = 'Running'",
	})
	if err != nil {
		return "", fmt.Errorf("list running workflows: %w", err)
	}

	wantRepo := strings.TrimSpace(repoPath)
	wantChange := strings.TrimSpace(changeID)
	matchedWFID := ""

	for _, info := range resp.GetExecutions() {
		exec := info.GetExecution()
		wfID := strings.TrimSpace(exec.GetWorkflowId())
		if wfID == "" {
			continue
		}
		enc, err := r.lister.QueryWorkflow(ctx, wfID, exec.GetRunId(), workflows.QueryTaskState)
		if err != nil {
			continue
		}
		var snap workflows.TaskStateSnapshot
		if err := enc.Get(&snap); err != nil {
			continue
		}
		if snap.RepoPath != "" && snap.ChangeID != "" {
			r.cache.Bind(snap.RepoPath, snap.ChangeID, wfID)
		}
		if matchedWFID == "" &&
			strings.EqualFold(strings.TrimSpace(snap.RepoPath), wantRepo) &&
			strings.TrimSpace(snap.ChangeID) == wantChange {
			matchedWFID = wfID
		}
	}

	if matchedWFID != "" {
		return matchedWFID, nil
	}
	return "", fmt.Errorf("workflow binding not found for %q #%q", repoPath, changeID)
}

func bindingKey(repoPath, changeID string) string {
	repo := strings.TrimSpace(repoPath)
	chg := strings.TrimSpace(changeID)
	if repo == "" || chg == "" {
		return ""
	}
	return repo + "\x00" + chg
}

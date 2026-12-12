package webhook

import (
	"context"
	"fmt"
	"strings"
	"sync"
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
func (r *MemoryWorkflowResolver) ResolveWorkflowID(ctx context.Context, repoPath, changeID string) (string, error) {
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

func bindingKey(repoPath, changeID string) string {
	repo := strings.TrimSpace(repoPath)
	chg := strings.TrimSpace(changeID)
	if repo == "" || chg == "" {
		return ""
	}
	return repo + "\x00" + chg
}

package converge

import (
	"context"
	"encoding/json"
	"io"
	"sync"
	"time"
)

// TraceEvent captures a single state-machine transition emitted during workflow execution
// for trace validation against specs/tla/FactoryControlPlane.tla.
type TraceEvent struct {
	Timestamp time.Time         `json:"timestamp"`
	RunID     string            `json:"runId"`
	Action    string            `json:"action"`
	State     string            `json:"state"`
	Repo      string            `json:"repo,omitempty"`
	Attempt   int               `json:"attempt,omitempty"`
	Epoch     uint64            `json:"epoch,omitempty"`
	Metadata  map[string]string `json:"metadata,omitempty"`
}

// TraceSink persists or records control-plane transition events (tla_trace).
type TraceSink interface {
	Record(ctx context.Context, ev TraceEvent) error
}

// NDJSONTraceSink writes deterministic JSON-lines trace events to an io.Writer.
type NDJSONTraceSink struct {
	mu sync.Mutex
	w  io.Writer
}

// NewNDJSONTraceSink returns an NDJSONTraceSink backed by w.
func NewNDJSONTraceSink(w io.Writer) *NDJSONTraceSink {
	return &NDJSONTraceSink{w: w}
}

// Record serializes ev as a single JSON line.
func (s *NDJSONTraceSink) Record(_ context.Context, ev TraceEvent) error {
	if s == nil || s.w == nil {
		return nil
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.w.Write(append(b, '\n'))
	return err
}

package converge

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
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

// SlogTraceSink writes control-plane transition events as structured slog records.
type SlogTraceSink struct {
	logger *slog.Logger
}

// NewSlogTraceSink returns a SlogTraceSink backed by logger.
func NewSlogTraceSink(logger *slog.Logger) *SlogTraceSink {
	return &SlogTraceSink{logger: logger}
}

// Record logs ev with structured control-plane attributes.
func (s *SlogTraceSink) Record(ctx context.Context, ev TraceEvent) error {
	if s == nil || s.logger == nil {
		return nil
	}
	attrs := []any{
		"run_id", ev.RunID,
		"action", ev.Action,
		"state", ev.State,
		"repo", ev.Repo,
		"attempt", ev.Attempt,
		"epoch", ev.Epoch,
	}
	if len(ev.Metadata) > 0 {
		attrs = append(attrs, "metadata", ev.Metadata)
	}
	s.logger.InfoContext(ctx, "converge.trace", attrs...)
	return nil
}

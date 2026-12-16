package converge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestValidateAndSortDAG(t *testing.T) {
	t.Run("diamond dependency produces deterministic levels", func(t *testing.T) {
		steps := []RepoStep{
			{RepoPath: "org/app"},
			{RepoPath: "org/service-b", DependsOn: []string{"org/contracts"}},
			{RepoPath: "org/service-a", DependsOn: []string{"org/contracts"}},
			{RepoPath: "org/contracts"},
		}
		// Wire org/app after both services.
		steps[0].DependsOn = []string{"org/service-b", "org/service-a"}

		levels, err := ValidateAndSortDAG(steps)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(levels) != 3 {
			t.Fatalf("got %d levels, want 3: %+v", len(levels), levels)
		}
		if len(levels[0]) != 1 || levels[0][0].RepoPath != "org/contracts" {
			t.Fatalf("level 0 = %+v", levels[0])
		}
		if len(levels[1]) != 2 || levels[1][0].RepoPath != "org/service-a" || levels[1][1].RepoPath != "org/service-b" {
			t.Fatalf("level 1 not sorted: %+v", levels[1])
		}
		if len(levels[2]) != 1 || levels[2][0].RepoPath != "org/app" {
			t.Fatalf("level 2 = %+v", levels[2])
		}
	})

	t.Run("rejects self-dependency", func(t *testing.T) {
		_, err := ValidateAndSortDAG([]RepoStep{{RepoPath: "org/a", DependsOn: []string{"org/a"}}})
		if !errors.Is(err, ErrCyclicDependency) {
			t.Fatalf("got %v, want ErrCyclicDependency", err)
		}
	})

	t.Run("rejects multi-node cycle", func(t *testing.T) {
		steps := []RepoStep{
			{RepoPath: "org/a", DependsOn: []string{"org/c"}},
			{RepoPath: "org/b", DependsOn: []string{"org/a"}},
			{RepoPath: "org/c", DependsOn: []string{"org/b"}},
		}
		_, err := ValidateAndSortDAG(steps)
		if !errors.Is(err, ErrCyclicDependency) {
			t.Fatalf("got %v, want ErrCyclicDependency", err)
		}
	})

	t.Run("rejects unknown dependency", func(t *testing.T) {
		_, err := ValidateAndSortDAG([]RepoStep{{RepoPath: "org/a", DependsOn: []string{"org/missing"}}})
		if !errors.Is(err, ErrUnknownDependency) {
			t.Fatalf("got %v, want ErrUnknownDependency", err)
		}
	})

	t.Run("rejects duplicate repo step", func(t *testing.T) {
		_, err := ValidateAndSortDAG([]RepoStep{{RepoPath: "org/a"}, {RepoPath: "org/a"}})
		if !errors.Is(err, ErrDuplicateRepoStep) {
			t.Fatalf("got %v, want ErrDuplicateRepoStep", err)
		}
	})
}

func TestNDJSONTraceSink(t *testing.T) {
	var buf bytes.Buffer
	sink := NewNDJSONTraceSink(&buf)
	ev := TraceEvent{
		Timestamp: time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC),
		RunID:     "run-1",
		Action:    "StartBuild",
		State:     "BUILDING",
		Repo:      "team-a/svc",
		Attempt:   1,
	}
	if err := sink.Record(context.Background(), ev); err != nil {
		t.Fatalf("record error: %v", err)
	}
	line := strings.TrimSpace(buf.String())
	var decoded TraceEvent
	if err := json.Unmarshal([]byte(line), &decoded); err != nil {
		t.Fatalf("invalid json line %q: %v", line, err)
	}
	if decoded.Action != "StartBuild" || decoded.Attempt != 1 {
		t.Fatalf("unexpected decoded event: %+v", decoded)
	}
}

func TestSlogTraceSink(t *testing.T) {
	var nilSink *SlogTraceSink
	if err := nilSink.Record(context.Background(), TraceEvent{RunID: "r0"}); err != nil {
		t.Fatalf("nil SlogTraceSink.Record() error = %v", err)
	}

	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	sink := NewSlogTraceSink(logger)
	ev := TraceEvent{
		RunID:    "run-slog",
		Action:   "BeginAutoMerge",
		State:    "MERGING",
		Repo:     "team-a/svc",
		Attempt:  2,
		Epoch:    4,
		Metadata: map[string]string{"sha": "abc123"},
	}
	if err := sink.Record(context.Background(), ev); err != nil {
		t.Fatalf("SlogTraceSink.Record() error = %v", err)
	}
	var logged map[string]interface{}
	if err := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &logged); err != nil {
		t.Fatalf("invalid slog JSON %q: %v", buf.String(), err)
	}
	if logged["msg"] != "converge.trace" || logged["run_id"] != "run-slog" || logged["action"] != "BeginAutoMerge" {
		t.Fatalf("unexpected slog record: %v", logged)
	}
}

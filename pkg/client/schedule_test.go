package client

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/divergedev/converge/pkg/workflows"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	sdkclient "go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
)

type fakeScheduleClient struct {
	created []sdkclient.ScheduleOptions
	err     error
}

func (f *fakeScheduleClient) Create(ctx context.Context, options sdkclient.ScheduleOptions) (sdkclient.ScheduleHandle, error) {
	f.created = append(f.created, options)
	return nil, f.err
}

func TestEnsureJanitorSchedule_DefaultsAndIdempotency(t *testing.T) {
	ctx := t.Context()

	if err := EnsureJanitorSchedule(ctx, nil, JanitorScheduleConfig{}); err == nil {
		t.Fatal("expected error for nil schedule client")
	}

	fc := &fakeScheduleClient{}
	err := EnsureJanitorSchedule(ctx, fc, JanitorScheduleConfig{
		Input: workflows.JanitorInput{
			MaxAge:                24 * time.Hour,
			EnableOrphanDrafts:    true,
			EnableOrphanSandboxes: true,
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(fc.created) != 1 {
		t.Fatalf("expected 1 created schedule, got %d", len(fc.created))
	}
	opt := fc.created[0]
	if opt.ID != defaultJanitorScheduleID || opt.Overlap != enums.SCHEDULE_OVERLAP_POLICY_SKIP {
		t.Fatalf("unexpected schedule opts: %+v", opt)
	}
	if len(opt.Spec.Intervals) != 1 || opt.Spec.Intervals[0].Every != defaultJanitorInterval {
		t.Fatalf("unexpected schedule intervals: %+v", opt.Spec.Intervals)
	}
	act, ok := opt.Action.(*sdkclient.ScheduleWorkflowAction)
	if !ok || act.TaskQueue != defaultTaskQueue {
		t.Fatalf("unexpected action: %#v", opt.Action)
	}

	// Idempotent on ErrScheduleAlreadyRunning and serviceerror.AlreadyExists
	for _, alreadyErr := range []error{
		temporal.ErrScheduleAlreadyRunning,
		serviceerror.NewAlreadyExists("exists"),
	} {
		fc2 := &fakeScheduleClient{err: alreadyErr}
		if err := EnsureJanitorSchedule(ctx, fc2, JanitorScheduleConfig{}); err != nil {
			t.Fatalf("expected nil on %T, got %v", alreadyErr, err)
		}
	}

	// Other errors propagate
	fcErr := &fakeScheduleClient{err: errors.New("rpc unavailable")}
	if err := EnsureJanitorSchedule(ctx, fcErr, JanitorScheduleConfig{}); err == nil {
		t.Fatal("expected non-already-exists error to propagate")
	}
}

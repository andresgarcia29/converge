package client

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/divergedev/converge/pkg/workflows"
	"go.temporal.io/api/enums/v1"
	"go.temporal.io/api/serviceerror"
	sdkclient "go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
)

const (
	defaultJanitorScheduleID = "converge-janitor"
	defaultJanitorInterval   = 6 * time.Hour
)

// ScheduleClient captures the subset of Temporal SDK ScheduleClient used to register recurring sweeps.
type ScheduleClient interface {
	Create(ctx context.Context, options sdkclient.ScheduleOptions) (sdkclient.ScheduleHandle, error)
}

// JanitorScheduleConfig configures the recurring Temporal schedule for JanitorWorkflow.
type JanitorScheduleConfig struct {
	ScheduleID string
	Interval   time.Duration
	TaskQueue  string
	Input      workflows.JanitorInput
}

// EnsureJanitorSchedule registers a recurring Temporal schedule for JanitorWorkflow and
// treats an already-existing schedule as idempotent success.
func EnsureJanitorSchedule(ctx context.Context, sc ScheduleClient, cfg JanitorScheduleConfig) error {
	if sc == nil {
		return errors.New("schedule client is required")
	}
	id := strings.TrimSpace(cfg.ScheduleID)
	if id == "" {
		id = defaultJanitorScheduleID
	}
	interval := cfg.Interval
	if interval <= 0 {
		interval = defaultJanitorInterval
	}
	tq := strings.TrimSpace(cfg.TaskQueue)
	if tq == "" {
		tq = defaultTaskQueue
	}

	_, err := sc.Create(ctx, sdkclient.ScheduleOptions{
		ID: id,
		Spec: sdkclient.ScheduleSpec{
			Intervals: []sdkclient.ScheduleIntervalSpec{
				{Every: interval},
			},
		},
		Action: &sdkclient.ScheduleWorkflowAction{
			ID:        id + "-run",
			Workflow:  workflows.JanitorWorkflow,
			Args:      []any{cfg.Input},
			TaskQueue: tq,
		},
		Overlap: enums.SCHEDULE_OVERLAP_POLICY_SKIP,
	})
	if err == nil || errors.Is(err, temporal.ErrScheduleAlreadyRunning) {
		return nil
	}
	var alreadyExists *serviceerror.AlreadyExists
	if errors.As(err, &alreadyExists) {
		return nil
	}
	return err
}

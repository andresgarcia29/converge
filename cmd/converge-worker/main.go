package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/divergedev/converge/pkg/activities"
	"github.com/divergedev/converge/pkg/policy"
	"github.com/divergedev/converge/pkg/webhook"
	"github.com/divergedev/converge/pkg/worker"
	"go.temporal.io/sdk/client"
	sdkworker "go.temporal.io/sdk/worker"
)

// WorkerConfig configures the Temporal worker process and optional webhook listener.
type WorkerConfig struct {
	TemporalAddress   string
	TemporalNamespace string
	TaskQueue         string
	PolicyFile        string
	ControlFlagsFile  string
	WebhookAddr       string
	ValidateOnly      bool
}

// ParseFlags parses worker CLI flags into a WorkerConfig.
func ParseFlags(args []string) (WorkerConfig, error) {
	cfg := WorkerConfig{
		TemporalAddress:   client.DefaultHostPort,
		TemporalNamespace: client.DefaultNamespace,
		TaskQueue:         "converge-control-plane",
	}
	fs := flag.NewFlagSet("converge-worker", flag.ContinueOnError)
	fs.StringVar(&cfg.TemporalAddress, "temporal-address", cfg.TemporalAddress, "Temporal frontend host:port")
	fs.StringVar(&cfg.TemporalNamespace, "temporal-namespace", cfg.TemporalNamespace, "Temporal namespace")
	fs.StringVar(&cfg.TaskQueue, "task-queue", cfg.TaskQueue, "Temporal task queue name")
	fs.StringVar(&cfg.PolicyFile, "policy-file", "", "Path to JSON repository policy file")
	fs.StringVar(&cfg.ControlFlagsFile, "control-flags-file", "", "Path to JSON control flags file")
	fs.StringVar(&cfg.WebhookAddr, "webhook-addr", "", "Optional HTTP listen address for webhook router and /healthz")
	fs.BoolVar(&cfg.ValidateOnly, "validate-only", false, "Validate configuration and exit without connecting to Temporal")
	if err := fs.Parse(args); err != nil {
		return WorkerConfig{}, err
	}
	return cfg, nil
}

// Validate checks required WorkerConfig fields fail-closed.
func (c WorkerConfig) Validate() error {
	if strings.TrimSpace(c.TemporalAddress) == "" {
		return errors.New("temporal-address is required")
	}
	if strings.TrimSpace(c.TemporalNamespace) == "" {
		return errors.New("temporal-namespace is required")
	}
	if strings.TrimSpace(c.TaskQueue) == "" {
		return errors.New("task-queue is required")
	}
	return nil
}

func run(ctx context.Context, args []string) error {
	cfg, err := ParseFlags(args)
	if err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	var policyStore *policy.Store
	if strings.TrimSpace(cfg.PolicyFile) != "" {
		policyStore, err = policy.LoadFromFile(cfg.PolicyFile)
		if err != nil {
			return fmt.Errorf("load policy file: %w", err)
		}
	}

	if cfg.ValidateOnly {
		return nil
	}

	c, err := client.Dial(client.Options{
		HostPort:  cfg.TemporalAddress,
		Namespace: cfg.TemporalNamespace,
	})
	if err != nil {
		return fmt.Errorf("dial temporal: %w", err)
	}
	defer c.Close()

	acts := &activities.Activities{
		Control: policy.FileControlFlagsProvider{
			Path:                cfg.ControlFlagsFile,
			FailClosedOnMissing: cfg.ControlFlagsFile != "",
		},
	}
	if policyStore != nil {
		acts.Policy = policyStore
	}

	w := sdkworker.New(c, cfg.TaskQueue, sdkworker.Options{})
	worker.Register(w, acts)

	var srv *http.Server
	if strings.TrimSpace(cfg.WebhookAddr) != "" {
		router := webhook.NewRouter(webhook.RouterConfig{
			GitHubSecret:   os.Getenv("CONVERGE_GITHUB_WEBHOOK_SECRET"),
			GitLabSecret:   os.Getenv("CONVERGE_GITLAB_WEBHOOK_SECRET"),
			ConvergeSecret: os.Getenv("CONVERGE_WEBHOOK_SECRET"),
			Signaler:       c,
		})
		srv = &http.Server{
			Addr:              cfg.WebhookAddr,
			Handler:           router,
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fmt.Fprintf(os.Stderr, "webhook server error: %v\n", err)
			}
		}()
	}

	if err := w.Start(); err != nil {
		return fmt.Errorf("start worker: %w", err)
	}
	<-ctx.Done()
	w.Stop()

	if srv != nil {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "converge-worker: %v\n", err)
		os.Exit(1)
	}
}

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/divergedev/converge/pkg/activities"
	"github.com/divergedev/converge/pkg/audit"
	"github.com/divergedev/converge/pkg/egress"
	"github.com/divergedev/converge/pkg/inspector"
	"github.com/divergedev/converge/pkg/policy"
	"github.com/divergedev/converge/pkg/storage"
	"github.com/divergedev/converge/pkg/webhook"
	"github.com/divergedev/converge/pkg/worker"
	"go.temporal.io/sdk/client"
	sdkworker "go.temporal.io/sdk/worker"
)

// WorkerConfig configures the Temporal worker process and optional sidecar HTTP listeners.
type WorkerConfig struct {
	TemporalAddress   string
	TemporalNamespace string
	TaskQueue         string
	PolicyFile        string
	ControlFlagsFile  string
	WebhookAddr       string
	AuditFile         string
	StorageDir        string
	StorageAddr       string
	EgressAddr        string
	EgressUpstream    string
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
	fs.StringVar(&cfg.AuditFile, "audit-file", "", "Optional NDJSON path for hash-chained audit archive")
	fs.StringVar(&cfg.StorageDir, "storage-dir", "", "Root directory for HMAC-signed artifact storage")
	fs.StringVar(&cfg.StorageAddr, "storage-addr", "", "Optional HTTP listen address for signed artifact storage")
	fs.StringVar(&cfg.EgressAddr, "egress-addr", "", "Optional HTTP listen address for opaque-nonce LLM egress proxy")
	fs.StringVar(&cfg.EgressUpstream, "egress-upstream", "", "Upstream HTTP(S) base URL for LLM egress proxy")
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
	if strings.TrimSpace(c.StorageAddr) != "" && strings.TrimSpace(c.StorageDir) == "" {
		return errors.New("storage-dir is required when storage-addr is set")
	}
	if strings.TrimSpace(c.EgressAddr) != "" {
		u, err := url.Parse(strings.TrimSpace(c.EgressUpstream))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return errors.New("valid HTTP(S) egress-upstream is required when egress-addr is set")
		}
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

	budgetStore := egress.NewNonceBudgetStore()
	acts := &activities.Activities{
		Budget: budgetStore,
		Control: policy.FileControlFlagsProvider{
			Path:                cfg.ControlFlagsFile,
			FailClosedOnMissing: cfg.ControlFlagsFile != "",
		},
	}
	if policyStore != nil {
		acts.Policy = policyStore
	}

	if strings.TrimSpace(cfg.AuditFile) != "" {
		archiver, closer, err := audit.NewFileArchiver(cfg.AuditFile)
		if err != nil {
			return fmt.Errorf("open audit archive: %w", err)
		}
		defer closer.Close()
		acts.Auditor = archiver
	}

	var servers []*http.Server
	startHTTP := func(label, addr string, handler http.Handler) {
		srv := &http.Server{
			Addr:              addr,
			Handler:           handler,
			ReadHeaderTimeout: 10 * time.Second,
		}
		servers = append(servers, srv)
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				fmt.Fprintf(os.Stderr, "%s server error: %v\n", label, err)
			}
		}()
	}

	if strings.TrimSpace(cfg.StorageDir) != "" {
		baseURL := ""
		if strings.TrimSpace(cfg.StorageAddr) != "" {
			baseURL = "http://" + cfg.StorageAddr
		}
		store, err := storage.NewSignedLocalStore(storage.Config{
			BaseURL:       baseURL,
			RootDir:       cfg.StorageDir,
			SigningSecret: os.Getenv("CONVERGE_STORAGE_SECRET"),
		})
		if err != nil {
			return fmt.Errorf("init artifact storage: %w", err)
		}
		acts.Store = store
		acts.Inspector = &inspector.PatchInspector{
			Fetcher:             store,
			DiffRules:           inspector.DefaultDiffContentRules(),
			BlockOnDiffRuleHits: true,
		}
		if strings.TrimSpace(cfg.StorageAddr) != "" {
			startHTTP("storage", cfg.StorageAddr, store)
		}
	}

	if strings.TrimSpace(cfg.EgressAddr) != "" {
		upURL, _ := url.Parse(strings.TrimSpace(cfg.EgressUpstream))
		proxy, err := egress.NewProxy(egress.ProxyConfig{
			UpstreamURL:         upURL,
			UpstreamAPIKey:      os.Getenv("CONVERGE_UPSTREAM_API_KEY"),
			AllowedPathPrefixes: []string{"/v1/"},
			Store:               budgetStore,
		})
		if err != nil {
			return fmt.Errorf("init egress proxy: %w", err)
		}
		startHTTP("egress", cfg.EgressAddr, proxy)
	}

	if strings.TrimSpace(cfg.WebhookAddr) != "" {
		router := webhook.NewRouter(webhook.RouterConfig{
			GitHubSecret:   os.Getenv("CONVERGE_GITHUB_WEBHOOK_SECRET"),
			GitLabSecret:   os.Getenv("CONVERGE_GITLAB_WEBHOOK_SECRET"),
			ConvergeSecret: os.Getenv("CONVERGE_WEBHOOK_SECRET"),
			Signaler:       c,
		})
		startHTTP("webhook", cfg.WebhookAddr, router)
	}

	w := sdkworker.New(c, cfg.TaskQueue, sdkworker.Options{})
	worker.Register(w, acts)
	if err := w.Start(); err != nil {
		return fmt.Errorf("start worker: %w", err)
	}
	<-ctx.Done()
	w.Stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, srv := range servers {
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

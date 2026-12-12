package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/divergedev/converge/pkg/converge"
)

// RemoteSandboxConfig configures an HTTP sandbox runner substrate (for example,
// a credential-less pod runner enforcing PushMode: none).
type RemoteSandboxConfig struct {
	Endpoint    string
	BearerToken string
	HTTPClient  *http.Client
}

// RemoteSandboxExecutor delegates sandbox runs to a remote credential-less runner API.
type RemoteSandboxExecutor struct {
	endpoint    string
	bearerToken string
	client      *http.Client
}

// NewRemoteSandboxExecutor validates cfg and constructs a RemoteSandboxExecutor.
func NewRemoteSandboxExecutor(cfg RemoteSandboxConfig) (*RemoteSandboxExecutor, error) {
	raw := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("sandbox Endpoint must be a valid HTTP(S) URL")
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 35 * time.Minute}
	}
	return &RemoteSandboxExecutor{
		endpoint:    raw,
		bearerToken: strings.TrimSpace(cfg.BearerToken),
		client:      hc,
	}, nil
}

type remoteExecuteRequest struct {
	PushMode string                  `json:"pushMode"`
	Request  converge.SandboxRequest `json:"request"`
}

// Execute dispatches req to the remote runner enforcing pushMode: "none".
func (r *RemoteSandboxExecutor) Execute(ctx context.Context, req converge.SandboxRequest) (converge.SandboxResult, error) {
	payload, err := json.Marshal(remoteExecuteRequest{
		PushMode: "none",
		Request:  req,
	})
	if err != nil {
		return converge.SandboxResult{}, fmt.Errorf("marshal remote sandbox request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, r.endpoint+"/v1/sandboxes/execute", bytes.NewReader(payload))
	if err != nil {
		return converge.SandboxResult{}, fmt.Errorf("build remote sandbox request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if r.bearerToken != "" {
		httpReq.Header.Set("Authorization", "Bearer "+r.bearerToken)
	}

	resp, err := r.client.Do(httpReq)
	if err != nil {
		return converge.SandboxResult{}, fmt.Errorf("remote sandbox request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return converge.SandboxResult{}, fmt.Errorf("read remote sandbox response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return converge.SandboxResult{}, fmt.Errorf("remote sandbox HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var out converge.SandboxResult
	if err := json.Unmarshal(body, &out); err != nil {
		return converge.SandboxResult{}, fmt.Errorf("decode remote sandbox result: %w", err)
	}
	return out, nil
}

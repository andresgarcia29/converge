package vcs

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/divergedev/converge/pkg/converge"
)

// RetryableError may be implemented by transient VCS transport errors (429, 502, 503, timeouts).
type RetryableError interface {
	error
	IsRetryable() bool
}

// IsRetryable reports whether err is a transient error safe to retry with backoff.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	var re RetryableError
	return errors.As(err, &re) && re.IsRetryable()
}

// TokenBucket implements a thread-safe, context-aware token bucket rate limiter.
type TokenBucket struct {
	mu         sync.Mutex
	ratePerSec float64
	burst      float64
	tokens     float64
	last       time.Time
	now        func() time.Time
}

// NewTokenBucket creates a TokenBucket refilling at ratePerSec with maximum capacity burst.
func NewTokenBucket(ratePerSec float64, burst int) *TokenBucket {
	if ratePerSec <= 0 {
		ratePerSec = 1
	}
	if burst < 1 {
		burst = 1
	}
	nowFn := time.Now
	return &TokenBucket{
		ratePerSec: ratePerSec,
		burst:      float64(burst),
		tokens:     float64(burst),
		last:       nowFn(),
		now:        nowFn,
	}
}

// Wait blocks until one token is available or ctx is cancelled.
func (b *TokenBucket) Wait(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		waitFor := b.takeOrWaitDuration()
		if waitFor <= 0 {
			return nil
		}
		timer := time.NewTimer(waitFor)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (b *TokenBucket) takeOrWaitDuration() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.now()
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * b.ratePerSec
		if b.tokens > b.burst {
			b.tokens = b.burst
		}
		b.last = now
	}
	if b.tokens >= 1 {
		b.tokens -= 1
		return 0
	}
	deficit := 1 - b.tokens
	return time.Duration((deficit / b.ratePerSec) * float64(time.Second))
}

// RateLimitConfig tunes rate limiting and bounded retry behavior for RateLimitedVCSProvider.
type RateLimitConfig struct {
	ProviderName      string
	RequestsPerSecond float64
	Burst             int
	MaxRetries        int
	InitialBackoff    time.Duration
	MaxBackoff        time.Duration
	OnRequest         func(provider, status string)
}

// RateLimitedVCSProvider wraps a converge.VCSProvider with shared token-bucket pacing
// and bounded exponential backoff on RetryableError responses.
type RateLimitedVCSProvider struct {
	next   converge.VCSProvider
	bucket *TokenBucket
	cfg    RateLimitConfig
}

// NewRateLimitedVCSProvider wraps next with a shared TokenBucket and retry configuration.
func NewRateLimitedVCSProvider(next converge.VCSProvider, cfg RateLimitConfig) *RateLimitedVCSProvider {
	if cfg.RequestsPerSecond <= 0 {
		cfg.RequestsPerSecond = 10
	}
	if cfg.Burst < 1 {
		cfg.Burst = 10
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	}
	if cfg.InitialBackoff <= 0 {
		cfg.InitialBackoff = 50 * time.Millisecond
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = 2 * time.Second
	}
	if cfg.ProviderName == "" {
		cfg.ProviderName = "vcs"
	}
	return &RateLimitedVCSProvider{
		next:   next,
		bucket: NewTokenBucket(cfg.RequestsPerSecond, cfg.Burst),
		cfg:    cfg,
	}
}

func (p *RateLimitedVCSProvider) do(ctx context.Context, fn func() error) error {
	if p.next == nil {
		return errors.New("underlying VCSProvider is nil")
	}
	backoff := p.cfg.InitialBackoff
	for attempt := 0; ; attempt++ {
		if err := p.bucket.Wait(ctx); err != nil {
			p.recordRequest("cancelled")
			return err
		}
		err := fn()
		if err == nil {
			p.recordRequest("ok")
			return nil
		}
		if !IsRetryable(err) || attempt >= p.cfg.MaxRetries {
			p.recordRequest("error")
			return err
		}
		p.recordRequest("retryable_error")
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff *= 2
		if backoff > p.cfg.MaxBackoff {
			backoff = p.cfg.MaxBackoff
		}
	}
}

func (p *RateLimitedVCSProvider) recordRequest(status string) {
	if p.cfg.OnRequest != nil {
		p.cfg.OnRequest(p.cfg.ProviderName, status)
	}
}

// GetMainHeadSHA retrieves the current HEAD commit SHA of the default branch.
func (p *RateLimitedVCSProvider) GetMainHeadSHA(ctx context.Context, repoPath string) (string, error) {
	var sha string
	err := p.do(ctx, func() error {
		var callErr error
		sha, callErr = p.next.GetMainHeadSHA(ctx, repoPath)
		return callErr
	})
	return sha, err
}

// GetLiveMergeState queries current CI/approval/head state for an open change request.
func (p *RateLimitedVCSProvider) GetLiveMergeState(ctx context.Context, repoPath string, changeID string) (converge.MergeState, error) {
	var state converge.MergeState
	err := p.do(ctx, func() error {
		var callErr error
		state, callErr = p.next.GetLiveMergeState(ctx, repoPath, changeID)
		return callErr
	})
	return state, err
}

// OpenDraftChange opens a new draft PR/MR for the given branch.
func (p *RateLimitedVCSProvider) OpenDraftChange(ctx context.Context, repoPath, branch, title, body string) (string, error) {
	var changeID string
	err := p.do(ctx, func() error {
		var callErr error
		changeID, callErr = p.next.OpenDraftChange(ctx, repoPath, branch, title, body)
		return callErr
	})
	return changeID, err
}

// MarkChangeReady marks a draft change ready for review and assigns reviewers.
func (p *RateLimitedVCSProvider) MarkChangeReady(ctx context.Context, repoPath string, changeID string, reviewerIDs []string) error {
	return p.do(ctx, func() error {
		return p.next.MarkChangeReady(ctx, repoPath, changeID, reviewerIDs)
	})
}

// AtomicMerge executes a CAS SHA-pinned merge against expectedHeadSHA.
func (p *RateLimitedVCSProvider) AtomicMerge(ctx context.Context, repoPath string, changeID string, expectedHeadSHA string) error {
	return p.do(ctx, func() error {
		return p.next.AtomicMerge(ctx, repoPath, changeID, expectedHeadSHA)
	})
}

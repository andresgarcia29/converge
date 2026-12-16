package converge

import (
	"context"
	"strings"
)

type sandboxHeartbeatKey struct{}

// WithSandboxHeartbeat attaches a phase-reporting callback to ctx for nested sandbox executors.
func WithSandboxHeartbeat(ctx context.Context, fn func(phase string)) context.Context {
	if fn == nil {
		return ctx
	}
	return context.WithValue(ctx, sandboxHeartbeatKey{}, fn)
}

// RecordSandboxPhase invokes the sandbox heartbeat callback in ctx with the trimmed phase name.
func RecordSandboxPhase(ctx context.Context, phase string) {
	trimmed := strings.TrimSpace(phase)
	if trimmed == "" || ctx == nil {
		return
	}
	if fn, ok := ctx.Value(sandboxHeartbeatKey{}).(func(string)); ok && fn != nil {
		fn(trimmed)
	}
}

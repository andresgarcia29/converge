package auth

import (
	"context"
	"net/http"
)

// Authenticator verifies inbound HTTP credentials and returns a verified Principal.
type Authenticator interface {
	Authenticate(ctx context.Context, r *http.Request) (Principal, error)
}

// DirectoryProvider enriches authenticated principals with org-scoped roles and
// resolves repository ownership/residency metadata.
type DirectoryProvider interface {
	Enrich(ctx context.Context, p Principal) (Principal, error)
	ResolveRepoScope(ctx context.Context, repoPath string) (RepoScope, error)
}

// Authorizer enforces multi-tenant RBAC, channel binding, step-up auth, and separation of duties.
type Authorizer interface {
	Authorize(ctx context.Context, req AuthzRequest) (Decision, error)
	ReadScope(ctx context.Context, p Principal) (ReadScope, error)
	Capabilities(ctx context.Context, p Principal) (Capabilities, error)
	Explain(ctx context.Context, req AuthzRequest) (ExplainResult, error)
}

// TokenVault stores and retrieves per-user, region-isolated delegated OAuth tokens.
type TokenVault interface {
	GetConnectorToken(ctx context.Context, principalID, dataRegion, connector string) (OAuthToken, error)
	PutConnectorToken(ctx context.Context, principalID, dataRegion, connector string, tok OAuthToken) error
	DeleteConnectorToken(ctx context.Context, principalID, dataRegion, connector string) error
	ListConnected(ctx context.Context, principalID, dataRegion string) ([]string, error)
}

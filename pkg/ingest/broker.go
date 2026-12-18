package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/divergedev/converge/pkg/auth"
	"github.com/divergedev/converge/pkg/dlp"
	"github.com/divergedev/converge/pkg/residency"
)

var (
	ErrRawPHIDisallowed = errors.New("ingest: tier_3_raw_phi sources are strictly prohibited")
	ErrAllowlistDenied  = errors.New("ingest: source is not allowlisted for caller team/tenant/region")
	ErrDLPViolation     = errors.New("ingest: dlp rejected source content")
	ErrNoConnector      = errors.New("ingest: no connector matched source")
	ErrOAuthRequired    = errors.New("delegated OAuth connection required")
)

// ReadBroker enforces classification, team/tenant/region allowlists, DLP scanning,
// SHA-256 pinning, and untrusted-context XML framing across ContextConnectors.
type ReadBroker struct {
	rules        []AllowlistRule
	connectors   []ContextConnector
	tokenVault   auth.TokenVault
	residencyCfg *residency.Config
	now          func() time.Time
}

// NewReadBroker builds a fail-closed ReadBroker.
func NewReadBroker(rules []AllowlistRule, connectors ...ContextConnector) *ReadBroker {
	return &ReadBroker{
		rules:      slices.Clone(rules),
		connectors: slices.Clone(connectors),
		now:        func() time.Time { return time.Now().UTC() },
	}
}

// WithTokenVault configures a region-isolated TokenVault for delegated_user_oauth rules.
func (b *ReadBroker) WithTokenVault(v auth.TokenVault) *ReadBroker {
	b.tokenVault = v
	return b
}

// WithResidency configures sovereign-cell connector read-only and base-URL boundaries.
func (b *ReadBroker) WithResidency(r *residency.Config) *ReadBroker {
	b.residencyCfg = r
	return b
}

// Fetch validates classification and allowlists, fetches via matching connector, runs DLP,
// computes canonical SHA-256, and wraps content in <untrusted_external_context>.
func (b *ReadBroker) Fetch(ctx context.Context, req FetchRequest) (SourceSnapshot, error) {
	if req.Classification == Tier3RawPHI {
		return SourceSnapshot{}, ErrRawPHIDisallowed
	}
	if strings.TrimSpace(req.DataRegion) == "" {
		return SourceSnapshot{}, fmt.Errorf("%w: data_region is required", ErrAllowlistDenied)
	}
	if b.residencyCfg != nil {
		if err := residency.CheckRepoRegion(b.residencyCfg, req.DataRegion); err != nil {
			return SourceSnapshot{}, fmt.Errorf("%w: %w", ErrAllowlistDenied, err)
		}
	}
	if len(req.ReadScope.AllowedRegions) > 0 && !containsFoldOrWildcard(req.ReadScope.AllowedRegions, req.DataRegion) {
		return SourceSnapshot{}, fmt.Errorf("%w: region %q outside principal ReadScope", ErrAllowlistDenied, req.DataRegion)
	}
	if req.TenantID != "" && !req.ReadScope.GlobalRead && !containsFoldOrWildcard(req.ReadScope.ReadableTenants, req.TenantID) {
		return SourceSnapshot{}, fmt.Errorf("%w: tenant %q outside principal ReadScope", ErrAllowlistDenied, req.TenantID)
	}

	conn, err := b.matchConnector(req)
	if err != nil {
		return SourceSnapshot{}, err
	}
	rule, ok := b.matchAllowlistRule(conn, req)
	if !ok {
		return SourceSnapshot{}, ErrAllowlistDenied
	}
	if err := b.checkResidencyConnectorPolicy(conn.Kind(), rule, req.URL); err != nil {
		return SourceSnapshot{}, err
	}

	fetchReq := req
	fetchReq.DelegatedToken = ""
	if strings.EqualFold(strings.TrimSpace(rule.AuthMode), "delegated_user_oauth") {
		if b.tokenVault == nil || strings.TrimSpace(req.Principal.ID) == "" {
			return SourceSnapshot{}, fmt.Errorf("%w: connector %s requires user OAuth", ErrOAuthRequired, conn.ID())
		}
		tok, err := b.tokenVault.GetConnectorToken(ctx, req.Principal.ID, req.DataRegion, conn.ID())
		if err != nil || strings.TrimSpace(tok.AccessToken) == "" {
			return SourceSnapshot{}, fmt.Errorf("%w (%s)", ErrOAuthRequired, conn.ID())
		}
		fetchReq.DelegatedToken = tok.AccessToken
	}
	defer func() { fetchReq.DelegatedToken = "" }()

	snap, err := conn.FetchSnapshot(ctx, fetchReq)
	if err != nil {
		return SourceSnapshot{}, err
	}
	if snap.Kind == "" {
		snap.Kind = conn.Kind()
	}
	if snap.CanonicalURI == "" {
		snap.CanonicalURI = strings.TrimSpace(req.URL)
	}
	if snap.FetchedBy == "" {
		snap.FetchedBy = req.Principal.ID
	}
	if snap.FetchedAt.IsZero() {
		snap.FetchedAt = b.now()
	}

	var dlpHits []string
	dlpHits = append(dlpHits, dlp.CheckText(snap.Title)...)
	dlpHits = append(dlpHits, dlp.CheckText(snap.SanitizedSummary)...)
	dlpHits = append(dlpHits, dlp.CheckText(snap.RawFramedText)...)
	if len(dlpHits) > 0 {
		return SourceSnapshot{}, fmt.Errorf("%w: %s", ErrDLPViolation, strings.Join(dlpHits, ", "))
	}

	if snap.ContentSHA256 == "" {
		snap.ContentSHA256 = computeSnapshotSHA256(snap)
	}
	if snap.ID == "" {
		snap.ID = fmt.Sprintf("%s-%s", snap.Kind, snap.ContentSHA256[:min(12, len(snap.ContentSHA256))])
	}
	snap.RawFramedText = FrameUntrustedContext(snap.ID, snap.ContentSHA256, snap.RawFramedText)
	return snap, nil
}

func (b *ReadBroker) matchConnector(req FetchRequest) (ContextConnector, error) {
	rawURL := strings.TrimSpace(req.URL)
	for _, c := range b.connectors {
		if c == nil {
			continue
		}
		if req.Kind != "" && c.Kind() != req.Kind {
			continue
		}
		if c.CanHandle(rawURL) {
			return c, nil
		}
	}
	return nil, ErrNoConnector
}

func (b *ReadBroker) matchAllowlistRule(conn ContextConnector, req FetchRequest) (AllowlistRule, bool) {
	if len(b.rules) == 0 {
		return AllowlistRule{}, false
	}
	parsed, _ := url.Parse(strings.TrimSpace(req.URL))
	reqHost := ""
	reqPath := ""
	if parsed != nil {
		reqHost = strings.ToLower(parsed.Hostname())
		reqPath = parsed.Path
	}

	for _, rule := range b.rules {
		if rule.ConnectorID != "" && rule.ConnectorID != conn.ID() {
			continue
		}
		if rule.Kind != "" && rule.Kind != conn.Kind() {
			continue
		}
		if rule.Host != "" && !strings.EqualFold(rule.Host, reqHost) && rule.Host != "*" {
			continue
		}
		if rule.PathPrefix != "" && !strings.HasPrefix(reqPath, rule.PathPrefix) {
			continue
		}
		if len(rule.AllowedRegions) > 0 && !containsFoldOrWildcard(rule.AllowedRegions, req.DataRegion) {
			continue
		}
		if len(rule.AllowedTeams) > 0 && !containsFoldOrWildcard(rule.AllowedTeams, req.Team) {
			continue
		}
		if len(rule.AllowedTenants) > 0 && !containsFoldOrWildcard(rule.AllowedTenants, req.TenantID) {
			continue
		}
		return rule, true
	}
	return AllowlistRule{}, false
}

func (b *ReadBroker) checkResidencyConnectorPolicy(kind SourceKind, rule AllowlistRule, rawURL string) error {
	if b.residencyCfg == nil || b.residencyCfg.Mode != residency.ModeSovereignCell {
		return nil
	}
	var pol *residency.ConnectorEgressPolicy
	switch kind {
	case SourceIssueTracker:
		pol = &b.residencyCfg.Connectors.IssueTracker
	case SourceWikiDoc:
		pol = &b.residencyCfg.Connectors.WikiDoc
	case SourceDesignSpec:
		pol = &b.residencyCfg.Connectors.DesignSpec
	}
	if pol == nil {
		return nil
	}
	if pol.ReadOnly && !rule.ReadOnly {
		return fmt.Errorf("%w: connector %s requires read_only=true in sovereign cell", ErrAllowlistDenied, kind)
	}
	if len(pol.AllowedBaseURLs) > 0 && strings.TrimSpace(rawURL) != "" {
		matched := false
		for _, base := range pol.AllowedBaseURLs {
			bTrim := strings.TrimRight(strings.TrimSpace(base), "/")
			if bTrim != "" && (strings.HasPrefix(rawURL, bTrim+"/") || rawURL == bTrim) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%w: url %q outside connector allowed_base_urls", ErrAllowlistDenied, rawURL)
		}
	}
	return nil
}

func containsFoldOrWildcard(list []string, target string) bool {
	for _, item := range list {
		trimmed := strings.TrimSpace(item)
		if trimmed == "*" || (target != "" && strings.EqualFold(trimmed, target)) {
			return true
		}
	}
	return false
}

func computeSnapshotSHA256(snap SourceSnapshot) string {
	h := sha256.New()
	_, _ = h.Write([]byte(snap.CanonicalURI))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(snap.ExternalRevision))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(snap.Title))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(snap.SanitizedSummary))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(snap.RawFramedText))
	if len(snap.ArtifactData) > 0 {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write(snap.ArtifactData)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// FrameUntrustedContext wraps external text in an explicit untrusted_external_context tag
// while escaping any colliding open/closing tag sequences inside rawText.
func FrameUntrustedContext(sourceID, sha256Hex, rawText string) string {
	escaped := strings.ReplaceAll(rawText, "</untrusted_external_context>", "&lt;/untrusted_external_context&gt;")
	escaped = strings.ReplaceAll(escaped, "<untrusted_external_context", "&lt;untrusted_external_context")
	safeID := strings.ReplaceAll(strings.TrimSpace(sourceID), `"`, "'")
	safeSHA := strings.ReplaceAll(strings.TrimSpace(sha256Hex), `"`, "'")
	return fmt.Sprintf("<untrusted_external_context source_id=%q sha256=%q>\n%s\n</untrusted_external_context>", safeID, safeSHA, escaped)
}

// DetectDrift returns true when curr represents a modified external revision or content hash.
func DetectDrift(prev, curr SourceSnapshot) bool {
	if prev.ContentSHA256 != "" && curr.ContentSHA256 != "" && prev.ContentSHA256 != curr.ContentSHA256 {
		return true
	}
	if prev.ExternalRevision != "" && curr.ExternalRevision != "" && prev.ExternalRevision != curr.ExternalRevision {
		return true
	}
	return false
}

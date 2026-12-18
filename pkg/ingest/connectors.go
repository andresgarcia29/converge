package ingest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

const defaultMaxFetchBytes = 256 * 1024

// UploadConnector ingests operator-uploaded text, specs, or raster PNG/WebP mockups.
type UploadConnector struct {
	MaxBytes int
}

func (c *UploadConnector) ID() string        { return "builtin-upload" }
func (c *UploadConnector) Kind() SourceKind  { return SourceUpload }
func (c *UploadConnector) CanHandle(u string) bool {
	return u == "" || strings.HasPrefix(strings.ToLower(strings.TrimSpace(u)), "upload://")
}

func (c *UploadConnector) FetchSnapshot(_ context.Context, req FetchRequest) (SourceSnapshot, error) {
	maxBytes := c.MaxBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxFetchBytes
	}
	if len(req.Content) > maxBytes || len(req.Data) > maxBytes {
		return SourceSnapshot{}, fmt.Errorf("ingest/upload: payload exceeds %d bytes", maxBytes)
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "Uploaded Context"
	}
	ct := strings.ToLower(strings.TrimSpace(req.ContentType))
	if len(req.Data) > 0 && ct != "" {
		media, _, err := mime.ParseMediaType(ct)
		if err != nil {
			return SourceSnapshot{}, fmt.Errorf("ingest/upload: invalid content type %q", ct)
		}
		switch media {
		case "image/png", "image/webp", "text/plain", "text/markdown", "application/json":
			ct = media
		default:
			return SourceSnapshot{}, fmt.Errorf("ingest/upload: disallowed content type %q", media)
		}
	}
	body := strings.TrimSpace(req.Content)
	if body == "" && len(req.Data) > 0 && strings.HasPrefix(ct, "text/") {
		body = string(req.Data)
	}
	summary := body
	if len(summary) > 512 {
		summary = summary[:512]
	}
	rev := strings.TrimSpace(req.Revision)
	if rev == "" {
		rev = "upload-v1"
	}
	uri := strings.TrimSpace(req.URL)
	if uri == "" {
		uri = "upload://" + title
	}
	return SourceSnapshot{
		Kind:                SourceUpload,
		CanonicalURI:        uri,
		ExternalRevision:    rev,
		Title:               title,
		SanitizedSummary:    summary,
		RawFramedText:       body,
		ArtifactData:        req.Data,
		ArtifactContentType: ct,
	}, nil
}

// VCSChangeConnector fetches read-only pull/merge request context from configured VCS hosts.
type VCSChangeConnector struct {
	Client            *http.Client
	AllowPrivateHosts bool
	AllowedHosts      []string
	MaxBytes          int
}

func (c *VCSChangeConnector) ID() string       { return "builtin-vcs-change" }
func (c *VCSChangeConnector) Kind() SourceKind { return SourceVCSChange }
func (c *VCSChangeConnector) CanHandle(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func (c *VCSChangeConnector) FetchSnapshot(ctx context.Context, req FetchRequest) (SourceSnapshot, error) {
	body, resolvedRev, err := fetchSSRFGuardedText(ctx, c.Client, req.URL, c.AllowPrivateHosts, c.AllowedHosts, c.MaxBytes)
	if err != nil {
		return SourceSnapshot{}, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "VCS Change Reference"
	}
	rev := strings.TrimSpace(req.Revision)
	if rev == "" {
		rev = resolvedRev
	}
	summary := body
	if len(summary) > 512 {
		summary = summary[:512]
	}
	return SourceSnapshot{
		Kind:             SourceVCSChange,
		CanonicalURI:     strings.TrimSpace(req.URL),
		ExternalRevision: rev,
		Title:            title,
		SanitizedSummary: summary,
		RawFramedText:    body,
	}, nil
}

// APIContractConnector fetches OpenAPI, Protobuf, or schema documents with strict SSRF protection.
type APIContractConnector struct {
	Client            *http.Client
	AllowPrivateHosts bool
	AllowedHosts      []string
	MaxBytes          int
}

func (c *APIContractConnector) ID() string       { return "builtin-api-contract" }
func (c *APIContractConnector) Kind() SourceKind { return SourceAPIContract }
func (c *APIContractConnector) CanHandle(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func (c *APIContractConnector) FetchSnapshot(ctx context.Context, req FetchRequest) (SourceSnapshot, error) {
	body, resolvedRev, err := fetchSSRFGuardedText(ctx, c.Client, req.URL, c.AllowPrivateHosts, c.AllowedHosts, c.MaxBytes)
	if err != nil {
		return SourceSnapshot{}, err
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "API Contract Specification"
	}
	rev := strings.TrimSpace(req.Revision)
	if rev == "" {
		rev = resolvedRev
	}
	summary := body
	if len(summary) > 512 {
		summary = summary[:512]
	}
	return SourceSnapshot{
		Kind:             SourceAPIContract,
		CanonicalURI:     strings.TrimSpace(req.URL),
		ExternalRevision: rev,
		Title:            title,
		SanitizedSummary: summary,
		RawFramedText:    body,
	}, nil
}

func fetchSSRFGuardedText(ctx context.Context, hc *http.Client, rawURL string, allowPrivate bool, allowedHosts []string, maxBytes int) (string, string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return "", "", errors.New("ingest: invalid HTTP(S) URL")
	}
	host := strings.ToLower(u.Hostname())
	explicitAllowed := false
	for _, ah := range allowedHosts {
		if strings.EqualFold(strings.TrimSpace(ah), host) {
			explicitAllowed = true
			break
		}
	}
	if !allowPrivate && !explicitAllowed {
		if err := validatePublicHost(ctx, host); err != nil {
			return "", "", err
		}
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxFetchBytes
	}
	if hc == nil {
		hc = &http.Client{}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("ingest: remote fetch HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
	if err != nil {
		return "", "", err
	}
	if len(data) > maxBytes {
		return "", "", fmt.Errorf("ingest: remote payload exceeds %d bytes", maxBytes)
	}
	rev := strings.TrimSpace(resp.Header.Get("ETag"))
	if rev == "" {
		rev = "fetched"
	}
	return string(data), rev, nil
}

func validatePublicHost(ctx context.Context, host string) error {
	if host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return fmt.Errorf("ingest: blocked private host %q", host)
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		if isDisallowedAddr(addr) {
			return fmt.Errorf("ingest: blocked private/loopback IP %s", addr)
		}
		return nil
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return fmt.Errorf("ingest: resolve host %q: %w", host, err)
	}
	for _, ip := range ips {
		if isDisallowedAddr(ip) {
			return fmt.Errorf("ingest: resolved disallowed IP %s for %q", ip, host)
		}
	}
	return nil
}

func isDisallowedAddr(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified()
}

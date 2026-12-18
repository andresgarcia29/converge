package vcs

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

	"github.com/divergedev/converge/pkg/activities"
)

const defaultNoteHeaderTitle = "Converge Software Factory"

// ChangeNotePoster publishes zero-snippet escalation and failure receipts onto pull/merge requests.
type ChangeNotePoster interface {
	PostAuditReceipt(ctx context.Context, rec activities.AuditRecord) error
}

// GitLabNotePoster publishes concise zero-snippet escalation and failure receipts as GitLab MR notes.
type GitLabNotePoster struct {
	baseURL     string
	token       string
	headerTitle string
	client      *http.Client
}

// NewGitLabNotePoster validates baseURL/token and constructs a GitLabNotePoster.
func NewGitLabNotePoster(baseURL, token, headerTitle string, httpClient *http.Client) (*GitLabNotePoster, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("mrnote BaseURL must be a valid HTTP(S) URL")
	}
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil, errors.New("mrnote Token is required")
	}
	title := strings.TrimSpace(headerTitle)
	if title == "" {
		title = defaultNoteHeaderTitle
	}
	hc := httpClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &GitLabNotePoster{
		baseURL:     base,
		token:       tok,
		headerTitle: title,
		client:      hc,
	}, nil
}

func shouldPostAuditReceipt(rec activities.AuditRecord) (outcome, repoPath, changeID string, ok bool) {
	outcome = strings.ToUpper(strings.TrimSpace(rec.Outcome))
	if outcome != "ESCALATED" && outcome != "FAILED" {
		return "", "", "", false
	}
	repoPath = strings.Trim(strings.TrimSpace(rec.Proof.RepoPath), "/")
	changeID = strings.TrimSpace(rec.ChangeID)
	if repoPath == "" || changeID == "" {
		return "", "", "", false
	}
	return outcome, repoPath, changeID, true
}

func formatAuditReceiptMarkdown(headerTitle, outcome string, rec activities.AuditRecord) string {
	reason := strings.TrimSpace(rec.ReasonCode)
	if reason == "" {
		reason = strings.TrimSpace(rec.Reason)
	}
	if reason == "" {
		reason = "unspecified"
	}
	headSHA := strings.TrimSpace(rec.Proof.HeadSHA)
	if headSHA == "" {
		headSHA = "n/a"
	}
	return fmt.Sprintf(
		"## %s — `%s`\n\n"+
			"- **Run ID:** `%s`\n"+
			"- **Head SHA:** `%s`\n"+
			"- **Codemod Only:** `%t`\n"+
			"- **Reason:** `%s`\n\n"+
			"_Zero-snippet provenance receipt archived to WORM audit storage._",
		headerTitle,
		outcome,
		sanitizeInlineCode(rec.Order.RunID),
		sanitizeInlineCode(headSHA),
		rec.Proof.CodemodOnly,
		sanitizeInlineCode(reason),
	)
}

// PostAuditReceipt posts a zero-snippet markdown receipt on the MR when rec ended in
// ESCALATED or FAILED with a target repository path and MR IID.
func (p *GitLabNotePoster) PostAuditReceipt(ctx context.Context, rec activities.AuditRecord) error {
	if p == nil {
		return nil
	}
	outcome, repoPath, changeID, ok := shouldPostAuditReceipt(rec)
	if !ok {
		return nil
	}
	if err := validateVCSRepoPath(repoPath); err != nil {
		return err
	}
	if err := validateVCSChangeID(changeID); err != nil {
		return err
	}
	normRepo := stripHostPrefix(repoPath, p.baseURL, "gitlab.com")
	bodyText := formatAuditReceiptMarkdown(p.headerTitle, outcome, rec)

	payload, err := json.Marshal(map[string]string{
		"body": bodyText,
	})
	if err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s/api/v4/projects/%s/merge_requests/%s/notes",
		p.baseURL,
		url.PathEscape(normRepo),
		url.PathEscape(changeID),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("create mr note request: %w", err)
	}
	req.Header.Set("PRIVATE-TOKEN", p.token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("post mr escalation receipt: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("post mr escalation receipt HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	return nil
}

// GitHubNotePoster publishes concise zero-snippet escalation and failure receipts as GitHub PR comments.
type GitHubNotePoster struct {
	baseURL     string
	token       string
	headerTitle string
	client      *http.Client
}

// NewGitHubNotePoster validates baseURL/token and constructs a GitHubNotePoster.
func NewGitHubNotePoster(baseURL, token, headerTitle string, httpClient *http.Client) (*GitHubNotePoster, error) {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://api.github.com"
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("github note poster BaseURL must be a valid HTTP(S) URL")
	}
	tok := strings.TrimSpace(token)
	if tok == "" {
		return nil, errors.New("github note poster Token is required")
	}
	title := strings.TrimSpace(headerTitle)
	if title == "" {
		title = defaultNoteHeaderTitle
	}
	hc := httpClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &GitHubNotePoster{
		baseURL:     base,
		token:       tok,
		headerTitle: title,
		client:      hc,
	}, nil
}

// PostAuditReceipt posts a zero-snippet markdown receipt on the PR when rec ended in ESCALATED or FAILED.
func (p *GitHubNotePoster) PostAuditReceipt(ctx context.Context, rec activities.AuditRecord) error {
	if p == nil {
		return nil
	}
	outcome, repoPath, changeID, ok := shouldPostAuditReceipt(rec)
	if !ok {
		return nil
	}
	if err := validateVCSRepoPath(repoPath); err != nil {
		return err
	}
	if err := validateVCSChangeID(changeID); err != nil {
		return err
	}
	normRepo := stripHostPrefix(repoPath, p.baseURL, "github.com")
	payload := map[string]string{
		"body": formatAuditReceiptMarkdown(p.headerTitle, outcome, rec),
	}
	endpoint := fmt.Sprintf("%s/repos/%s/issues/%s/comments",
		p.baseURL, escapeRepoPathSegments(normRepo), url.PathEscape(changeID))
	headers := map[string]string{
		"Authorization": "Bearer " + p.token,
		"Accept":        "application/vnd.github+json",
	}
	return doJSONRequest(ctx, p.client, "github", http.MethodPost, endpoint, headers, payload, nil)
}

func sanitizeInlineCode(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, "`", "'")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	if s == "" {
		return "n/a"
	}
	return s
}

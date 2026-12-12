package vcs

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/divergedev/converge/pkg/converge"
)

// GitHubConfig configures a GitHub REST API VCS adapter.
type GitHubConfig struct {
	BaseURL       string
	Token         string
	DefaultBranch string
	MergeMethod   string
	HTTPClient    *http.Client
}

// GitHubProvider implements converge.VCSProvider against GitHub's REST v3 API.
type GitHubProvider struct {
	baseURL       string
	token         string
	defaultBranch string
	mergeMethod   string
	client        *http.Client
}

// NewGitHubProvider constructs a validated GitHubProvider.
func NewGitHubProvider(cfg GitHubConfig) (*GitHubProvider, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" {
		base = "https://api.github.com"
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("github Token is required")
	}
	branch := strings.TrimSpace(cfg.DefaultBranch)
	if branch == "" {
		branch = "main"
	}
	method := strings.TrimSpace(cfg.MergeMethod)
	if method == "" {
		method = "squash"
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	return &GitHubProvider{
		baseURL:       base,
		token:         cfg.Token,
		defaultBranch: branch,
		mergeMethod:   method,
		client:        hc,
	}, nil
}

func (g *GitHubProvider) headers() map[string]string {
	return map[string]string{
		"Authorization": "Bearer " + g.token,
		"Accept":        "application/vnd.github+json",
	}
}

func (g *GitHubProvider) repoAPI(repoPath, suffix string) string {
	return fmt.Sprintf("%s/repos/%s%s", g.baseURL, strings.Trim(repoPath, "/"), suffix)
}

// GetMainHeadSHA returns the current HEAD commit SHA of the repository's default branch.
func (g *GitHubProvider) GetMainHeadSHA(ctx context.Context, repoPath string) (string, error) {
	endpoint := g.repoAPI(repoPath, "/git/ref/heads/"+url.PathEscape(g.defaultBranch))
	var out struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := doJSONRequest(ctx, g.client, "github", http.MethodGet, endpoint, g.headers(), nil, &out); err != nil {
		return "", err
	}
	return out.Object.SHA, nil
}

// GetLiveMergeState reads current PR head SHA, check-suite head SHA, and default branch HEAD SHA.
func (g *GitHubProvider) GetLiveMergeState(ctx context.Context, repoPath, changeID string) (converge.MergeState, error) {
	prEndpoint := g.repoAPI(repoPath, "/pulls/"+url.PathEscape(changeID))
	var pr struct {
		Head struct {
			SHA string `json:"sha"`
		} `json:"head"`
	}
	if err := doJSONRequest(ctx, g.client, "github", http.MethodGet, prEndpoint, g.headers(), nil, &pr); err != nil {
		return converge.MergeState{}, err
	}

	checksEndpoint := g.repoAPI(repoPath, "/commits/"+url.PathEscape(pr.Head.SHA)+"/check-suites")
	var suites struct {
		CheckSuites []struct {
			HeadSHA    string `json:"head_sha"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
		} `json:"check_suites"`
	}
	if err := doJSONRequest(ctx, g.client, "github", http.MethodGet, checksEndpoint, g.headers(), nil, &suites); err != nil {
		return converge.MergeState{}, err
	}

	mainSHA, err := g.GetMainHeadSHA(ctx, repoPath)
	if err != nil {
		return converge.MergeState{}, err
	}

	ciSHA := ""
	for _, s := range suites.CheckSuites {
		if s.Conclusion == "success" || s.Status == "completed" {
			ciSHA = s.HeadSHA
			if s.Conclusion == "success" {
				break
			}
		}
	}
	return converge.MergeState{
		ChangeHeadSHA:   pr.Head.SHA,
		CISourceSHA:     ciSHA,
		LiveMainHeadSHA: mainSHA,
	}, nil
}

// OpenDraftChange opens a silent draft pull request.
func (g *GitHubProvider) OpenDraftChange(ctx context.Context, repoPath, branch, title, body string) (string, error) {
	endpoint := g.repoAPI(repoPath, "/pulls")
	var out struct {
		Number int64 `json:"number"`
	}
	err := doJSONRequest(ctx, g.client, "github", http.MethodPost, endpoint, g.headers(), map[string]interface{}{
		"head":  branch,
		"base":  g.defaultBranch,
		"title": title,
		"body":  body,
		"draft": true,
	}, &out)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(out.Number, 10), nil
}

// MarkChangeReady requests reviews on a pull request when reviewerIDs are provided.
func (g *GitHubProvider) MarkChangeReady(ctx context.Context, repoPath, changeID string, reviewerIDs []string) error {
	if len(reviewerIDs) == 0 {
		return nil
	}
	endpoint := g.repoAPI(repoPath, "/pulls/"+url.PathEscape(changeID)+"/requested_reviewers")
	return doJSONRequest(ctx, g.client, "github", http.MethodPost, endpoint, g.headers(), map[string]interface{}{
		"reviewers": reviewerIDs,
	}, nil)
}

// AtomicMerge merges a PR iff remote head matches expectedHeadSHA.
func (g *GitHubProvider) AtomicMerge(ctx context.Context, repoPath, changeID, expectedHeadSHA string) error {
	endpoint := g.repoAPI(repoPath, "/pulls/"+url.PathEscape(changeID)+"/merge")
	err := doJSONRequest(ctx, g.client, "github", http.MethodPut, endpoint, g.headers(), map[string]interface{}{
		"sha":          expectedHeadSHA,
		"merge_method": g.mergeMethod,
	}, nil)
	if err == nil {
		return nil
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict {
		return fmt.Errorf("%w: %s", ErrSHAMismatch, apiErr.Message)
	}
	return err
}

package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"

	"github.com/divergedev/converge/pkg/activities"
	"github.com/divergedev/converge/pkg/converge"
)

// PolicyConfig defines repository automation gates, team ownership mappings, and
// high-assurance exclusion patterns loaded fail-closed by Store.
type PolicyConfig struct {
	HighAssurancePatterns []string                       `json:"highAssurancePatterns"`
	Teams                 map[string][]string            `json:"teams"`
	Repos                 map[string]converge.RepoPolicy `json:"repos"`
}

// Store implements converge.PolicyLoader backed by an immutable validated PolicyConfig.
type Store struct {
	cfg PolicyConfig
}

// LoadFromReader decodes JSON policy configuration from r.
func LoadFromReader(r io.Reader) (*Store, error) {
	var cfg PolicyConfig
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("decode policy config: %w", err)
	}
	if cfg.Teams == nil {
		cfg.Teams = make(map[string][]string)
	}
	if cfg.Repos == nil {
		cfg.Repos = make(map[string]converge.RepoPolicy)
	}
	return &Store{cfg: cfg}, nil
}

// LoadFromFile reads and decodes JSON policy configuration from path.
func LoadFromFile(filePath string) (*Store, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open policy file %q: %w", filePath, err)
	}
	defer func() { _ = f.Close() }()
	return LoadFromReader(f)
}

// ResolveRepoPolicy resolves repository automation policy fail-closed:
// high-assurance pattern matches always force HighAssuranceExcluded and disable auto-merge,
// and unknown repositories default to AllowAutoMerge=false and AllowLLMAutoMerge=false.
func (s *Store) ResolveRepoPolicy(ctx context.Context, repoPath string) (converge.RepoPolicy, error) {
	cleanRepo := strings.TrimSpace(repoPath)
	pol := converge.RepoPolicy{RepoPath: cleanRepo}
	if s != nil {
		if configured, ok := s.cfg.Repos[cleanRepo]; ok {
			pol = configured
			if pol.RepoPath == "" {
				pol.RepoPath = cleanRepo
			}
		}
		if matchesAnyPattern(cleanRepo, s.cfg.HighAssurancePatterns) {
			pol.HighAssuranceExcluded = true
			pol.AllowAutoMerge = false
			pol.AllowLLMAutoMerge = false
		}
	}
	if pol.HighAssuranceExcluded {
		pol.AllowAutoMerge = false
		pol.AllowLLMAutoMerge = false
	}
	return pol, nil
}

// ListTargetRepos returns a sorted defensive copy of the enrolled repositories for team.
func (s *Store) ListTargetRepos(ctx context.Context, team string) ([]string, error) {
	if s == nil {
		return nil, nil
	}
	repos := s.cfg.Teams[strings.TrimSpace(team)]
	if len(repos) == 0 {
		return nil, nil
	}
	out := make([]string, len(repos))
	copy(out, repos)
	sort.Strings(out)
	return out, nil
}

func matchesAnyPattern(repoPath string, patterns []string) bool {
	lowerRepo := strings.ToLower(strings.TrimSpace(repoPath))
	if lowerRepo == "" {
		return false
	}
	base := path.Base(lowerRepo)
	for _, raw := range patterns {
		pat := strings.ToLower(strings.TrimSpace(raw))
		if pat == "" {
			continue
		}
		if strings.HasSuffix(pat, "/") && strings.HasPrefix(lowerRepo, pat) {
			return true
		}
		if pat == lowerRepo || pat == base {
			return true
		}
		if ok, err := path.Match(pat, lowerRepo); err == nil && ok {
			return true
		}
		if ok, err := path.Match(pat, base); err == nil && ok {
			return true
		}
	}
	return false
}

// FileControlFlagsProvider reads fleet kill-switch flags from a JSON file on disk.
type FileControlFlagsProvider struct {
	Path                string
	FailClosedOnMissing bool
}

// GetControlFlags reads activities.ControlFlags from Path. When the file is missing,
// FailClosedOnMissing pauses mutations rather than proceeding silently.
func (p FileControlFlagsProvider) GetControlFlags(ctx context.Context) (activities.ControlFlags, error) {
	if strings.TrimSpace(p.Path) == "" {
		if p.FailClosedOnMissing {
			return activities.ControlFlags{Paused: true, AutoMergePaused: true}, nil
		}
		return activities.ControlFlags{}, nil
	}
	data, err := os.ReadFile(p.Path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if p.FailClosedOnMissing {
				return activities.ControlFlags{Paused: true, AutoMergePaused: true}, nil
			}
			return activities.ControlFlags{}, nil
		}
		return activities.ControlFlags{}, fmt.Errorf("read control flags %q: %w", p.Path, err)
	}
	var flags activities.ControlFlags
	if err := json.Unmarshal(data, &flags); err != nil {
		return activities.ControlFlags{}, fmt.Errorf("decode control flags %q: %w", p.Path, err)
	}
	return flags, nil
}

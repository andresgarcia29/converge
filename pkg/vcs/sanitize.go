package vcs

import (
	"errors"
	"net/url"
	"strings"
)

func hasControlOrDel(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func validateVCSRepoPath(repoPath string) error {
	trimmed := strings.Trim(strings.TrimSpace(repoPath), "/")
	if trimmed == "" {
		return errors.New("vcs: repoPath is required")
	}
	if strings.ContainsAny(trimmed, "?#\\") || hasControlOrDel(trimmed) {
		return errors.New("vcs: repoPath contains forbidden characters")
	}
	if strings.Contains(strings.ToLower(trimmed), "%2e") {
		return errors.New("vcs: repoPath contains encoded traversal sequence")
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return errors.New("vcs: repoPath contains invalid path segment")
		}
	}
	return nil
}

func validateVCSChangeID(changeID string) error {
	trimmed := strings.TrimSpace(changeID)
	if trimmed == "" {
		return errors.New("vcs: changeID is required")
	}
	if strings.ContainsAny(trimmed, "/\\?#") || hasControlOrDel(trimmed) || strings.Contains(trimmed, "..") || strings.Contains(strings.ToLower(trimmed), "%2e") {
		return errors.New("vcs: changeID contains forbidden characters")
	}
	return nil
}

func stripHostPrefix(repoPath, baseURL, defaultHost string) string {
	trimmed := strings.Trim(strings.TrimSpace(repoPath), "/")
	if trimmed == "" {
		return ""
	}
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) == 2 {
		first := strings.ToLower(parts[0])
		if defaultHost != "" && strings.EqualFold(first, defaultHost) {
			return parts[1]
		}
		if baseURL != "" {
			if u, err := url.Parse(baseURL); err == nil && u.Host != "" {
				if strings.EqualFold(first, u.Host) || strings.EqualFold(first, u.Hostname()) {
					return parts[1]
				}
			}
		}
	}
	return trimmed
}

func escapeRepoPathSegments(repoPath string) string {
	segs := strings.Split(strings.Trim(repoPath, "/"), "/")
	for i := range segs {
		segs[i] = url.PathEscape(segs[i])
	}
	return strings.Join(segs, "/")
}

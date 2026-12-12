package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// TarballStager produces sanitized source archive bytes (without .git metadata or credentials)
// for the requested repository and commit SHA.
type TarballStager func(ctx context.Context, runID, repoPath, baseSHA string) ([]byte, error)

// GitArchiveTarballStager clones repoURLFor(repoPath) into an isolated temp directory and
// exports a credential-free .tar.gz via git archive for baseSHA.
func GitArchiveTarballStager(repoURLFor func(repoPath string) string) TarballStager {
	return GitArchiveTarballStagerWithAuth(repoURLFor, "")
}

// GitArchiveTarballStagerWithAuth clones repoURLFor(repoPath) using env-only HTTP
// authorization headers (zero credentials in URLs or argv) and exports a credential-free
// .tar.gz via git archive for baseSHA.
func GitArchiveTarballStagerWithAuth(repoURLFor func(repoPath string) string, httpAuthHeader string) TarballStager {
	return func(ctx context.Context, runID, repoPath, baseSHA string) ([]byte, error) {
		if repoURLFor == nil {
			return nil, errors.New("repoURLFor resolver is required")
		}
		repoURL := strings.TrimSpace(repoURLFor(repoPath))
		if repoURL == "" {
			return nil, fmt.Errorf("empty repository URL for %q", repoPath)
		}
		if strings.TrimSpace(baseSHA) == "" {
			return nil, errors.New("baseSHA is required for tarball staging")
		}

		tmpDir, err := os.MkdirTemp("", "converge-stage-*")
		if err != nil {
			return nil, fmt.Errorf("create staging temp dir: %w", err)
		}
		defer func() { _ = os.RemoveAll(tmpDir) }()

		cloneCmd := exec.CommandContext(ctx, "git", "clone", "--no-tags", repoURL, tmpDir)
		cloneCmd.Env = gitAuthEnv(os.Environ(), httpAuthHeader)
		if out, err := cloneCmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("git clone %q: %w (%s)", repoPath, err, strings.TrimSpace(string(out)))
		}

		archCmd := exec.CommandContext(ctx, "git", "archive", "--format=tar.gz", baseSHA)
		archCmd.Dir = tmpDir
		archCmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		var stdout, stderr bytes.Buffer
		archCmd.Stdout = &stdout
		archCmd.Stderr = &stderr
		if err := archCmd.Run(); err != nil {
			return nil, fmt.Errorf("git archive %s: %w (%s)", baseSHA, err, strings.TrimSpace(stderr.String()))
		}
		return stdout.Bytes(), nil
	}
}

func gitAuthEnv(baseEnv []string, httpAuthHeader string) []string {
	env := append(append([]string(nil), baseEnv...), "GIT_TERMINAL_PROMPT=0")
	if auth := strings.TrimSpace(httpAuthHeader); auth != "" {
		env = append(env,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.extraheader",
			"GIT_CONFIG_VALUE_0=Authorization: "+auth,
		)
	}
	return env
}

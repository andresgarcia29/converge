package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGitAuthEnv(t *testing.T) {
	noAuth := gitAuthEnv([]string{"PATH=/usr/bin"}, " ")
	if slices.ContainsFunc(noAuth, func(s string) bool { return strings.HasPrefix(s, "GIT_CONFIG_") }) {
		t.Fatalf("did not expect GIT_CONFIG_* entries when header is empty: %v", noAuth)
	}

	withAuth := gitAuthEnv([]string{"PATH=/usr/bin"}, "Bearer test-token")
	for _, want := range []string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_COUNT=1",
		"GIT_CONFIG_KEY_0=http.extraheader",
		"GIT_CONFIG_VALUE_0=Authorization: Bearer test-token",
	} {
		if !slices.Contains(withAuth, want) {
			t.Fatalf("expected %q in gitAuthEnv: %v", want, withAuth)
		}
	}
}

func TestGitArchiveTarballStagerWithAuth(t *testing.T) {
	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "origin.git")
	seedDir := filepath.Join(tmp, "seed")

	mustGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_TERMINAL_PROMPT=0",
			"GIT_AUTHOR_NAME=tester",
			"GIT_COMMITTER_NAME=tester",
			"GIT_AUTHOR_EMAIL=tester@example.invalid",
			"GIT_COMMITTER_EMAIL=tester@example.invalid",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	mustGit(tmp, "init", "--bare", bareDir)
	mustGit(tmp, "clone", bareDir, seedDir)
	if err := os.WriteFile(filepath.Join(seedDir, "app.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(seedDir, "add", "app.txt")
	mustGit(seedDir, "commit", "-m", "init")
	sha := mustGit(seedDir, "rev-parse", "HEAD")
	mustGit(seedDir, "push", "origin", "HEAD:refs/heads/main")

	stager := GitArchiveTarballStagerWithAuth(func(string) string { return bareDir }, "Basic dGVzdA==")
	rawTarGz, err := stager(context.Background(), "run-1", "org/app", sha)
	if err != nil {
		t.Fatalf("stage tarball: %v", err)
	}

	gz, err := gzip.NewReader(bytes.NewReader(rawTarGz))
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var files []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar next: %v", err)
		}
		if strings.HasPrefix(hdr.Name, ".git") {
			t.Fatalf("tarball must exclude .git metadata, found %q", hdr.Name)
		}
		files = append(files, hdr.Name)
	}
	if !slices.Contains(files, "app.txt") {
		t.Fatalf("expected app.txt in staged tarball, got %v", files)
	}
}

package storage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/divergedev/converge/pkg/inspector"
)

func TestSignedLocalStore_EndToEndAndSecurityGuards(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	store, err := NewSignedLocalStore(Config{
		RootDir:        t.TempDir(),
		SigningSecret:  "super-secret-hmac",
		URLTTL:         5 * time.Minute,
		MaxUploadBytes: 64,
		Now:            func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewSignedLocalStore failed: %v", err)
	}

	srv := httptest.NewServer(store)
	defer srv.Close()
	store.SetBaseURL(srv.URL)

	ctx := t.Context()

	// Stage and fetch source tarball using signed URL.
	if err := store.PutTarball("run-1", "team/app", "abc123", []byte("tarball-bytes")); err != nil {
		t.Fatalf("PutTarball failed: %v", err)
	}
	dlURL, err := store.MintTarballDownloadURL(ctx, "run-1", "team/app", "abc123")
	if err != nil {
		t.Fatalf("MintTarballDownloadURL failed: %v", err)
	}
	resp, err := http.Get(dlURL)
	if err != nil {
		t.Fatalf("GET tarball failed: %v", err)
	}
	gotTar, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(gotTar) != "tarball-bytes" {
		t.Fatalf("unexpected tarball GET: code=%d body=%q", resp.StatusCode, string(gotTar))
	}

	// Upload patch via signed PUT URL, then read back via FetchPatch.
	patchPutURL, _, err := store.MintArtifactUploadURLs(ctx, "run-1")
	if err != nil {
		t.Fatalf("MintArtifactUploadURLs failed: %v", err)
	}
	putReq, _ := http.NewRequest(http.MethodPut, patchPutURL, strings.NewReader("diff --git a/x b/x\n"))
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatalf("PUT patch failed: %v", err)
	}
	_ = putResp.Body.Close()
	if putResp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 on patch upload, got %d", putResp.StatusCode)
	}

	artGetURL, err := store.MintArtifactDownloadURL("run-1", "patch.diff")
	if err != nil {
		t.Fatalf("MintArtifactDownloadURL failed: %v", err)
	}
	fetched, err := store.FetchPatch(ctx, artGetURL, 1024)
	if err != nil || string(fetched) != "diff --git a/x b/x\n" {
		t.Fatalf("FetchPatch HTTP failed: data=%q err=%v", string(fetched), err)
	}

	// Oversized fetch fails closed with ErrPatchTooLarge.
	if _, err := store.FetchPatch(ctx, artGetURL, 5); !errors.Is(err, inspector.ErrPatchTooLarge) {
		t.Fatalf("expected ErrPatchTooLarge, got %v", err)
	}

	// Method mismatch (PUT URL replayed as GET) -> 401.
	badMethodResp, err := http.Get(patchPutURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = badMethodResp.Body.Close()
	if badMethodResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when PUT signature replayed as GET, got %d", badMethodResp.StatusCode)
	}

	// Tampered signature -> 401.
	tamperedURL := strings.Replace(dlURL, "sig=", "sig=00", 1)
	tamperedResp, err := http.Get(tamperedURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = tamperedResp.Body.Close()
	if tamperedResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for tampered sig, got %d", tamperedResp.StatusCode)
	}

	// Oversized upload -> 413.
	bigReq, _ := http.NewRequest(http.MethodPut, patchPutURL, bytes.NewReader(bytes.Repeat([]byte("a"), 128)))
	bigResp, err := http.DefaultClient.Do(bigReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = bigResp.Body.Close()
	if bigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for oversized upload, got %d", bigResp.StatusCode)
	}

	// Traversal path -> 400.
	travResp, err := http.Get(srv.URL + "/tarballs/run-1/../secret.tar.gz?exp=9999999999&sig=abc")
	if err != nil {
		t.Fatal(err)
	}
	_ = travResp.Body.Close()
	if travResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for path traversal, got %d", travResp.StatusCode)
	}

	// Expired URL -> 401.
	now = now.Add(10 * time.Minute)
	expResp, err := http.Get(dlURL)
	if err != nil {
		t.Fatal(err)
	}
	_ = expResp.Body.Close()
	if expResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for expired URL, got %d", expResp.StatusCode)
	}
}

func TestGitArchiveTarballStager_AutoStageOnMint(t *testing.T) {
	tmp := t.TempDir()
	bareDir := filepath.Join(tmp, "repo.git")
	seedDir := filepath.Join(tmp, "seed")
	mustGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_TERMINAL_PROMPT=0",
			"GIT_AUTHOR_NAME=seed",
			"GIT_COMMITTER_NAME=seed",
			"GIT_AUTHOR_EMAIL=seed@example.invalid",
			"GIT_COMMITTER_EMAIL=seed@example.invalid",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	mustGit(tmp, "init", "--bare", bareDir)
	mustGit(tmp, "clone", bareDir, seedDir)
	if err := os.WriteFile(filepath.Join(seedDir, "README.txt"), []byte("hello archive\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(seedDir, "add", "README.txt")
	mustGit(seedDir, "commit", "-m", "init")
	baseSHA := mustGit(seedDir, "rev-parse", "HEAD")
	mustGit(seedDir, "push", "origin", "HEAD:refs/heads/main")

	store, err := NewSignedLocalStore(Config{
		RootDir:       filepath.Join(tmp, "store"),
		SigningSecret: "stager-secret",
		StageTarball: GitArchiveTarballStager(func(repoPath string) string {
			return bareDir
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(store)
	defer srv.Close()
	store.SetBaseURL(srv.URL)

	dlURL, err := store.MintTarballDownloadURL(t.Context(), "run-stage-1", "team/repo", baseSHA)
	if err != nil {
		t.Fatalf("MintTarballDownloadURL failed: %v", err)
	}

	resp, err := http.Get(dlURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 downloading auto-staged tarball, got %d", resp.StatusCode)
	}

	gz, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	var seenFiles []string
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(hdr.Name, ".git") || strings.Contains(hdr.Name, "/.git") {
			t.Fatalf("tarball must not contain .git metadata, saw %q", hdr.Name)
		}
		seenFiles = append(seenFiles, hdr.Name)
	}
	if len(seenFiles) == 0 || !strings.Contains(strings.Join(seenFiles, ","), "README.txt") {
		t.Fatalf("expected README.txt in auto-staged archive, got %v", seenFiles)
	}
}

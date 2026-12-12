package storage

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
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

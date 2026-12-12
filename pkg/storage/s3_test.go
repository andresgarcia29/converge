package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/divergedev/converge/pkg/activities"
	"github.com/divergedev/converge/pkg/inspector"
)

func TestNewS3Store_Validation(t *testing.T) {
	valid := S3Config{
		Endpoint:        "https://storage.googleapis.com",
		Bucket:          "factory-artifacts",
		Region:          "us-central1",
		AccessKeyID:     "test-access-key",
		SecretAccessKey: "test-secret-key",
	}

	if _, err := NewS3Store(valid); err != nil {
		t.Fatalf("expected valid config to succeed, got: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*S3Config)
	}{
		{"empty endpoint", func(c *S3Config) { c.Endpoint = "" }},
		{"invalid endpoint", func(c *S3Config) { c.Endpoint = "ftp://example.com" }},
		{"empty bucket", func(c *S3Config) { c.Bucket = "" }},
		{"nested bucket", func(c *S3Config) { c.Bucket = "a/b" }},
		{"empty access key", func(c *S3Config) { c.AccessKeyID = "" }},
		{"empty secret key", func(c *S3Config) { c.SecretAccessKey = "" }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid
			tc.mutate(&cfg)
			if _, err := NewS3Store(cfg); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestS3Store_PresignURL_Deterministic(t *testing.T) {
	fixedNow := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	store, err := NewS3Store(S3Config{
		Endpoint:        "https://storage.googleapis.com",
		Bucket:          "factory-artifacts",
		Region:          "us-central1",
		Prefix:          "env/prod",
		AccessKeyID:     "test-access-key",
		SecretAccessKey: "test-secret-key",
		URLTTL:          10 * time.Minute,
		Now:             func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	u1, err := store.PresignURL(http.MethodPut, "env/prod/runs/r-1/patch.diff")
	if err != nil {
		t.Fatalf("PresignURL: %v", err)
	}
	u2, err := store.PresignURL(http.MethodPut, "env/prod/runs/r-1/patch.diff")
	if err != nil {
		t.Fatalf("PresignURL repeat: %v", err)
	}
	if u1 != u2 {
		t.Fatalf("expected deterministic presigned URL, got %q != %q", u1, u2)
	}

	parsed, err := url.Parse(u1)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	if parsed.Path != "/factory-artifacts/env/prod/runs/r-1/patch.diff" {
		t.Fatalf("unexpected path %q", parsed.Path)
	}
	q := parsed.Query()
	if q.Get("X-Amz-Algorithm") != "AWS4-HMAC-SHA256" {
		t.Fatalf("unexpected algorithm %q", q.Get("X-Amz-Algorithm"))
	}
	if q.Get("X-Amz-Credential") != "test-access-key/20260415/us-central1/s3/aws4_request" {
		t.Fatalf("unexpected credential %q", q.Get("X-Amz-Credential"))
	}
	if q.Get("X-Amz-Date") != "20260415T120000Z" {
		t.Fatalf("unexpected date %q", q.Get("X-Amz-Date"))
	}
	if q.Get("X-Amz-Expires") != "600" {
		t.Fatalf("unexpected expires %q", q.Get("X-Amz-Expires"))
	}
	if q.Get("X-Amz-SignedHeaders") != "host" {
		t.Fatalf("unexpected signed headers %q", q.Get("X-Amz-SignedHeaders"))
	}
	if len(q.Get("X-Amz-Signature")) != 64 {
		t.Fatalf("expected 64-char hex signature, got %q", q.Get("X-Amz-Signature"))
	}

	patchURL, metaURL, err := store.MintArtifactUploadURLs(context.Background(), "run-123")
	if err != nil {
		t.Fatalf("MintArtifactUploadURLs: %v", err)
	}
	if !strings.Contains(patchURL, "/factory-artifacts/env/prod/runs/run-123/patch.diff?") {
		t.Fatalf("unexpected patch URL %q", patchURL)
	}
	if !strings.Contains(metaURL, "/factory-artifacts/env/prod/runs/run-123/meta.json?") {
		t.Fatalf("unexpected meta URL %q", metaURL)
	}
}

func TestS3Store_AutoStageTarballAndFetchPatch(t *testing.T) {
	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("X-Amz-Signature") == "" {
			http.Error(w, "missing signature", http.StatusForbidden)
			return
		}

		switch r.Method {
		case http.MethodHead:
			mu.Lock()
			_, ok := objects[r.URL.Path]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		case http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			objects[r.URL.Path] = body
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			mu.Lock()
			data, ok := objects[r.URL.Path]
			mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	stageCalls := 0
	store, err := NewS3Store(S3Config{
		Endpoint:        srv.URL,
		Bucket:          "factory-artifacts",
		Region:          "us-east-1",
		Prefix:          "ci",
		AccessKeyID:     "test-access-key",
		SecretAccessKey: "test-secret-key",
		StageTarball: func(_ context.Context, runID, repoPath, baseSHA string) ([]byte, error) {
			stageCalls++
			return []byte("tarball:" + runID + ":" + baseSHA), nil
		},
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	dlURL, err := store.MintTarballDownloadURL(context.Background(), "run-1", "/repo", "deadbeef")
	if err != nil {
		t.Fatalf("MintTarballDownloadURL: %v", err)
	}
	if stageCalls != 1 {
		t.Fatalf("expected 1 stage call, got %d", stageCalls)
	}

	// Verify the minted GET URL downloads the staged tarball.
	resp, err := http.Get(dlURL)
	if err != nil {
		t.Fatalf("GET tarball: %v", err)
	}
	gotTarball, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(gotTarball) != "tarball:run-1:deadbeef" {
		t.Fatalf("unexpected tarball body %q", string(gotTarball))
	}

	// Second call hits HEAD 200 and does not re-stage.
	if _, err := store.MintTarballDownloadURL(context.Background(), "run-1", "/repo", "deadbeef"); err != nil {
		t.Fatalf("second MintTarballDownloadURL: %v", err)
	}
	if stageCalls != 1 {
		t.Fatalf("expected cached tarball without re-staging, got %d stage calls", stageCalls)
	}

	// Upload a patch via PUT presigned URL and fetch via relative key, bucket-prefixed key, and full URL.
	patchPutURL, _, err := store.MintArtifactUploadURLs(context.Background(), "run-1")
	if err != nil {
		t.Fatalf("MintArtifactUploadURLs: %v", err)
	}
	patchPayload := "diff --git a/a.txt b/a.txt\n+ok\n"
	putReq, _ := http.NewRequest(http.MethodPut, patchPutURL, strings.NewReader(patchPayload))
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil {
		t.Fatalf("PUT patch: %v", err)
	}
	_ = putResp.Body.Close()

	patchGetURL, err := store.PresignURL(http.MethodGet, "ci/runs/run-1/patch.diff")
	if err != nil {
		t.Fatalf("PresignURL GET: %v", err)
	}

	for _, target := range []string{
		"runs/run-1/patch.diff",
		"ci/runs/run-1/patch.diff",
		"factory-artifacts/ci/runs/run-1/patch.diff",
		patchGetURL,
	} {
		got, err := store.FetchPatch(context.Background(), target, 1024)
		if err != nil {
			t.Fatalf("FetchPatch(%q): %v", target, err)
		}
		if string(got) != patchPayload {
			t.Fatalf("FetchPatch(%q) = %q, want %q", target, string(got), patchPayload)
		}
	}

	// Verify ErrPatchTooLarge enforcement.
	if _, err := store.FetchPatch(context.Background(), "runs/run-1/patch.diff", 4); !errors.Is(err, inspector.ErrPatchTooLarge) {
		t.Fatalf("expected ErrPatchTooLarge, got %v", err)
	}
}

func TestS3Store_SweepExpiredObjects_DryRunAndDelete(t *testing.T) {
	now := time.Date(2026, 12, 11, 20, 0, 0, 0, time.UTC)
	var (
		mu      sync.Mutex
		deleted []string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("X-Amz-Signature") == "" {
			http.Error(w, "missing signature", http.StatusForbidden)
			return
		}
		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Get("list-type") != "2" || r.URL.Path != "/factory-artifacts" {
				http.Error(w, "unexpected list request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/xml")
			if r.URL.Query().Get("continuation-token") == "" {
				_, _ = fmt.Fprintf(w, `<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>page2</NextContinuationToken><Contents><Key>ci/runs/old-1/patch.diff</Key><LastModified>%s</LastModified></Contents></ListBucketResult>`,
					now.Add(-48*time.Hour).Format(time.RFC3339))
				return
			}
			_, _ = fmt.Fprintf(w, `<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>ci/tarballs/old-2/sha.tar.gz</Key><LastModified>%s</LastModified></Contents><Contents><Key>ci/runs/fresh-1/patch.diff</Key><LastModified>%s</LastModified></Contents></ListBucketResult>`,
				now.Add(-30*time.Hour).Format(time.RFC3339),
				now.Add(-1*time.Hour).Format(time.RFC3339))
		case http.MethodDelete:
			mu.Lock()
			deleted = append(deleted, r.URL.Path)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	store, err := NewS3Store(S3Config{
		Endpoint:        srv.URL,
		Bucket:          "factory-artifacts",
		Region:          "us-east-1",
		Prefix:          "ci",
		AccessKeyID:     "test-access-key",
		SecretAccessKey: "test-secret-key",
		Now:             func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	dryRes, err := store.SweepExpiredObjects(context.Background(), activities.JanitorSweepRequest{
		MaxAge: 24 * time.Hour,
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("dry sweep failed: %v", err)
	}
	if dryRes.Scanned != 3 || dryRes.Cleaned != 2 || dryRes.Skipped != 1 || len(deleted) != 0 {
		t.Fatalf("unexpected dry sweep result: %+v deleted=%v", dryRes, deleted)
	}

	realRes, err := store.SweepExpiredObjects(context.Background(), activities.JanitorSweepRequest{
		MaxAge: 24 * time.Hour,
	})
	if err != nil {
		t.Fatalf("real sweep failed: %v", err)
	}
	wantDeleted := []string{
		"/factory-artifacts/ci/runs/old-1/patch.diff",
		"/factory-artifacts/ci/tarballs/old-2/sha.tar.gz",
	}
	if realRes.Cleaned != 2 || !slices.Equal(deleted, wantDeleted) {
		t.Fatalf("unexpected real sweep result: %+v deleted=%v", realRes, deleted)
	}
}

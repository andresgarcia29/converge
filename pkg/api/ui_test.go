package api

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

var (
	builtJSRefRe  = regexp.MustCompile(`src="(\./assets/[^"]+\.js)"`)
	builtCSSRefRe = regexp.MustCompile(`href="(\./assets/[^"]+\.css)"`)
)

func TestUIHandler_ServesEmbeddedAssetsWithStrictSecurityHeaders(t *testing.T) {
	srv := NewServer(Config{})
	mux := http.NewServeMux()
	srv.Register(mux)

	// /ui redirects to /ui/ cleanly under http.ServeMux.
	redirReq := httptest.NewRequest(http.MethodGet, "/ui", nil)
	redirRec := httptest.NewRecorder()
	mux.ServeHTTP(redirRec, redirReq)
	if redirRec.Code != http.StatusTemporaryRedirect || redirRec.Header().Get("Location") != "/ui/" {
		t.Fatalf("expected /ui to redirect with 307 to /ui/, got code=%d location=%q", redirRec.Code, redirRec.Header().Get("Location"))
	}

	// GET /ui/ returns built index.html + strict security headers.
	req := httptest.NewRequest(http.MethodGet, "/ui/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for /ui/, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("unexpected Content-Type: %q", ct)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	for _, directive := range []string{
		"default-src 'none'",
		"script-src 'self'",
		"style-src 'self'",
		"connect-src 'self'",
		"img-src 'self' data:",
		"frame-ancestors 'none'",
		"require-trusted-types-for 'script'",
	} {
		if !strings.Contains(csp, directive) {
			t.Fatalf("CSP missing %q: %q", directive, csp)
		}
	}
	for header, want := range map[string]string{
		"X-Content-Type-Options":       "nosniff",
		"X-Frame-Options":              "DENY",
		"Referrer-Policy":              "no-referrer",
		"Cross-Origin-Opener-Policy":   "same-origin",
		"Cross-Origin-Resource-Policy": "same-origin",
		"Cache-Control":                "no-store",
	} {
		if got := rec.Header().Get(header); got != want {
			t.Fatalf("header %s = %q, want %q", header, got, want)
		}
	}
	if rec.Header().Get("Permissions-Policy") == "" {
		t.Fatal("expected non-empty Permissions-Policy header")
	}

	htmlBody := rec.Body.String()
	if !strings.Contains(htmlBody, `<meta name="color-scheme" content="light dark"`) {
		t.Fatalf("built index.html missing color-scheme meta: %s", htmlBody)
	}
	jsMatch := builtJSRefRe.FindStringSubmatch(htmlBody)
	cssMatch := builtCSSRefRe.FindStringSubmatch(htmlBody)
	if len(jsMatch) != 2 || len(cssMatch) != 2 {
		t.Fatalf("expected ./assets/*.js and ./assets/*.css references in index.html, got:\n%s", htmlBody)
	}

	// HEAD /ui/ returns 200 with empty body.
	headRec := httptest.NewRecorder()
	mux.ServeHTTP(headRec, httptest.NewRequest(http.MethodHead, "/ui/", nil))
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 {
		t.Fatalf("expected 200 with empty body for HEAD /ui/, got %d len=%d", headRec.Code, headRec.Body.Len())
	}

	// Built CSS asset has immutable cache & text/css content-type.
	cssPath := "/ui/" + strings.TrimPrefix(cssMatch[1], "./")
	cssRec := httptest.NewRecorder()
	mux.ServeHTTP(cssRec, httptest.NewRequest(http.MethodGet, cssPath, nil))
	if cssRec.Code != http.StatusOK || !strings.Contains(cssRec.Header().Get("Content-Type"), "text/css") {
		t.Fatalf("unexpected %s response: code=%d ct=%q", cssPath, cssRec.Code, cssRec.Header().Get("Content-Type"))
	}
	if cc := cssRec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("expected immutable Cache-Control on %s, got %q", cssPath, cc)
	}

	// Built JS asset has immutable cache, text/javascript, and zero browser storage or document.write sinks.
	jsPath := "/ui/" + strings.TrimPrefix(jsMatch[1], "./")
	jsRec := httptest.NewRecorder()
	mux.ServeHTTP(jsRec, httptest.NewRequest(http.MethodGet, jsPath, nil))
	if jsRec.Code != http.StatusOK || !strings.Contains(jsRec.Header().Get("Content-Type"), "text/javascript") {
		t.Fatalf("unexpected %s response: code=%d ct=%q", jsPath, jsRec.Code, jsRec.Header().Get("Content-Type"))
	}
	if cc := jsRec.Header().Get("Cache-Control"); cc != "public, max-age=31536000, immutable" {
		t.Fatalf("expected immutable Cache-Control on %s, got %q", jsPath, cc)
	}
	jsBody := jsRec.Body.String()
	for _, forbidden := range []string{"localStorage", "sessionStorage", "indexedDB", "document.write"} {
		if strings.Contains(jsBody, forbidden) {
			t.Fatalf("built studio JS bundle must not reference %q", forbidden)
		}
	}

	// POST /ui/ -> 405 Method Not Allowed with Allow: GET, HEAD; unknown & traversal -> 404.
	postRec := httptest.NewRecorder()
	mux.ServeHTTP(postRec, httptest.NewRequest(http.MethodPost, "/ui/", nil))
	if postRec.Code != http.StatusMethodNotAllowed || postRec.Header().Get("Allow") != "GET, HEAD" {
		t.Fatalf("expected 405 Allow: GET, HEAD on POST /ui/, got %d allow=%q", postRec.Code, postRec.Header().Get("Allow"))
	}

	for _, badPath := range []string{"/ui/does-not-exist.js", "/ui/assets/"} {
		missRec := httptest.NewRecorder()
		mux.ServeHTTP(missRec, httptest.NewRequest(http.MethodGet, badPath, nil))
		if missRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 on %q, got %d", badPath, missRec.Code)
		}
	}
	travRec := httptest.NewRecorder()
	srv.UIHandler().ServeHTTP(travRec, httptest.NewRequest(http.MethodGet, "/assets/../index.html", nil))
	if travRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on UIHandler direct traversal path, got %d", travRec.Code)
	}
}

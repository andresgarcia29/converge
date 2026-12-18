package api

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"
)

//go:embed all:ui/dist
var uiAssets embed.FS

const uiCSP = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' data:; font-src 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'; require-trusted-types-for 'script'"

func contentTypeForUIPath(cleanPath string) string {
	switch strings.ToLower(filepath.Ext(cleanPath)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".json":
		return "application/json; charset=utf-8"
	default:
		if ct := mime.TypeByExtension(filepath.Ext(cleanPath)); ct != "" {
			return ct
		}
		return "application/octet-stream"
	}
}

// UIHandler serves the embedded Converge Studio production bundle with strict CSP,
// anti-framing, Trusted Types, and same-origin isolation headers.
func (s *Server) UIHandler() http.Handler {
	distFS, err := fs.Sub(uiAssets, "ui/dist")
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.NotFound(w, nil)
		})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}

		rawPath := strings.TrimSpace(r.URL.Path)
		var relPath string
		var cacheControl string
		switch rawPath {
		case "", "/", "/index.html":
			relPath = "index.html"
			cacheControl = "no-store"
		default:
			if strings.Contains(rawPath, "..") || !strings.HasPrefix(rawPath, "/assets/") {
				http.NotFound(w, r)
				return
			}
			cleaned := strings.TrimPrefix(path.Clean(rawPath), "/")
			if !strings.HasPrefix(cleaned, "assets/") || strings.Contains(cleaned, "..") {
				http.NotFound(w, r)
				return
			}
			relPath = cleaned
			cacheControl = "public, max-age=31536000, immutable"
		}

		info, statErr := fs.Stat(distFS, relPath)
		if statErr != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		data, readErr := fs.ReadFile(distFS, relPath)
		if readErr != nil {
			http.NotFound(w, r)
			return
		}

		h := w.Header()
		h.Set("Content-Security-Policy", uiCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cache-Control", cacheControl)
		h.Set("Content-Type", contentTypeForUIPath(relPath))

		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(data)
	})
}

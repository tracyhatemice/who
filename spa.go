package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/tracyhatemice/who/ui"
)

var reservedBasePrefixes = []string{
	"/whoami",
	"/iam",
	"/whois",
	"/healthz",
}

// normalizeBasePath validates and normalizes a sub-path prefix.
// Empty input or "/" returns ""; "who" or "/who/" returns "/who".
// Paths containing "..", dot segments, empty internal segments, backslashes,
// whitespace, query/fragment characters, or colliding with public routes are rejected.
func normalizeBasePath(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "/" {
		return "", nil
	}
	if strings.ContainsAny(trimmed, "?#\\ \t\r\n") || strings.Contains(trimmed, "..") {
		return "", fmt.Errorf("invalid base path %q", raw)
	}

	stripped := strings.Trim(trimmed, "/")
	if stripped == "" {
		return "", fmt.Errorf("invalid base path %q", raw)
	}

	for _, seg := range strings.Split(stripped, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("invalid base path %q", raw)
		}
	}

	normalized := "/" + stripped
	for _, reserved := range reservedBasePrefixes {
		if strings.HasPrefix(normalized, reserved) {
			return "", fmt.Errorf("base path %q collides with reserved prefix %q", normalized, reserved)
		}
	}
	return normalized, nil
}

// buildHTTPHandler mounts public root endpoints (/whoami*, /iam/*, /whois/*, /healthz)
// alongside {basePath} OIDC auth routes, /api/v1/* management routes, and the embedded SPA.
func buildHTTPHandler(srv *Server, basePath string, spaFS fs.FS) http.Handler {
	cleanBase := cleanHandlerBasePath(basePath)
	if spaFS == nil {
		if embedded, err := ui.FS(); err == nil {
			spaFS = embedded
		}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /whoami", srv.WrapPublic("whoami", srv.whoamiHandler))
	mux.HandleFunc("GET /whoami/headers", srv.WrapPublic("whoami_headers", srv.whoamiHeadersHandler))
	mux.HandleFunc("GET /iam/{name}", srv.WrapPublic("iam", srv.iamHandler))
	mux.HandleFunc("GET /iam/{name}/{ip}", srv.WrapPublic("iam", srv.iamHandler))
	mux.HandleFunc("GET /whois/{name}", srv.WrapPublic("whois", srv.whoisHandler))
	mux.HandleFunc("GET /healthz", handleHealthz)

	if srv.auth != nil {
		srv.auth.RegisterRoutes(mux)
	}
	mux.Handle(cleanBase+"/api/v1/", srv.AdminAPIHandler(cleanBase))

	gatedSPA := srv.authGatedSPAHandler(cleanBase, spaFS)
	if cleanBase != "" {
		mux.HandleFunc("GET "+cleanBase, func(w http.ResponseWriter, r *http.Request) {
			target := cleanBase + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusFound)
		})
		mux.Handle(cleanBase+"/", http.StripPrefix(cleanBase, gatedSPA))
	} else {
		mux.Handle("/", gatedSPA)
	}

	return mux
}

func (s *Server) authGatedSPAHandler(basePath string, spaFS fs.FS) http.Handler {
	spaHandler := newSPAHandler(spaFS)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s != nil && s.auth != nil && s.auth.IsAuthenticatedRequest(w, r) {
			spaHandler.ServeHTTP(w, r)
			return
		}

		reqPath := r.URL.Path
		if reqPath == "" || reqPath == "/" || reqPath == "/index.html" {
			if !allowReadOnlyMethod(w, r) {
				return
			}
			oidcEnabled := s != nil && s.auth != nil && s.auth.Enabled()
			body := renderPreAuthHTML(basePath, oidcEnabled, r.URL.Query().Get("auth_error"))
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "same-origin")
			w.WriteHeader(http.StatusOK)
			if r.Method != http.MethodHead {
				_, _ = w.Write(body)
			}
			return
		}

		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusUnauthorized)
		if r.Method != http.MethodHead {
			_, _ = w.Write([]byte("authentication required\n"))
		}
	})
}

func cleanHandlerBasePath(raw string) string {
	stripped := strings.Trim(strings.TrimSpace(raw), "/")
	if stripped == "" {
		return ""
	}
	return "/" + stripped
}

func handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func newSPAHandler(spaFS fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if spaFS == nil {
			http.NotFound(w, r)
			return
		}

		reqPath := r.URL.Path
		if reqPath == "" || reqPath == "/" || reqPath == "/index.html" {
			serveSPAIndex(w, r, spaFS)
			return
		}

		if strings.HasSuffix(reqPath, "/") {
			http.NotFound(w, r)
			return
		}
		relPath := strings.TrimPrefix(reqPath, "/")
		if !fs.ValidPath(relPath) {
			http.NotFound(w, r)
			return
		}

		serveSPAStaticFile(w, r, spaFS, relPath)
	})
}

func serveSPAIndex(w http.ResponseWriter, r *http.Request, spaFS fs.FS) {
	info, data, err := readRegularFSFile(spaFS, "index.html")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !allowReadOnlyMethod(w, r) {
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	http.ServeContent(w, r, "index.html", info.ModTime(), bytes.NewReader(data))
}

func serveSPAStaticFile(w http.ResponseWriter, r *http.Request, spaFS fs.FS, relPath string) {
	info, data, err := readRegularFSFile(spaFS, relPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !allowReadOnlyMethod(w, r) {
		return
	}

	if ct := detectStaticContentType(relPath); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Vary", "Cookie")
	if strings.HasPrefix(relPath, "assets/") {
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "private, no-cache")
	}
	http.ServeContent(w, r, path.Base(relPath), info.ModTime(), bytes.NewReader(data))
}

func readRegularFSFile(spaFS fs.FS, name string) (fs.FileInfo, []byte, error) {
	info, err := fs.Stat(spaFS, name)
	if err != nil {
		return nil, nil, err
	}
	if info.IsDir() {
		return nil, nil, errors.New("path is a directory")
	}
	data, err := fs.ReadFile(spaFS, name)
	if err != nil {
		return nil, nil, err
	}
	return info, data, nil
}

func allowReadOnlyMethod(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", "GET, HEAD")
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func detectStaticContentType(relPath string) string {
	ext := strings.ToLower(path.Ext(relPath))
	switch ext {
	case ".woff2":
		return "font/woff2"
	case ".woff":
		return "font/woff"
	case ".ico":
		return "image/x-icon"
	case ".txt":
		return "text/plain; charset=utf-8"
	default:
		return mime.TypeByExtension(ext)
	}
}

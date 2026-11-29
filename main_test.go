package main

import (
	"context"
	"encoding/json"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/tracyhatemice/who/internal/auth"
	"github.com/tracyhatemice/who/internal/storage"
	"github.com/tracyhatemice/who/ui"
)

func TestNormalizeBasePathAndReservedCollisions(t *testing.T) {
	validCases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty string", raw: "", want: ""},
		{name: "whitespace only", raw: "   ", want: ""},
		{name: "single root slash", raw: "/", want: ""},
		{name: "bare segment", raw: "who", want: "/who"},
		{name: "leading and trailing slash", raw: "/who/", want: "/who"},
		{name: "admin segment", raw: "admin", want: "/admin"},
		{name: "nested sub-path", raw: "/ops/who/", want: "/ops/who"},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeBasePath(tc.raw)
			if err != nil {
				t.Fatalf("normalizeBasePath(%q) unexpected error: %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("normalizeBasePath(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{name: "reserved whoami", raw: "/whoami"},
		{name: "reserved whoami bare", raw: "whoami"},
		{name: "reserved whoami headers", raw: "/whoami/headers"},
		{name: "reserved whoami prefix", raw: "/whoami-extra"},
		{name: "reserved iam root", raw: "/iam"},
		{name: "reserved iam child", raw: "/iam/test"},
		{name: "reserved whois root", raw: "/whois"},
		{name: "reserved whois child", raw: "/whois/alice"},
		{name: "reserved healthz", raw: "/healthz"},
		{name: "reserved healthz child", raw: "/healthz/live"},
		{name: "dot-dot traversal", raw: "/who/../iam"},
		{name: "leading dot-dot", raw: "../who"},
		{name: "single dot segment", raw: "/."},
		{name: "query string", raw: "/who?foo=bar"},
		{name: "fragment", raw: "/who#overview"},
		{name: "double internal slash", raw: "/who//admin"},
		{name: "backslash", raw: `\who`},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := normalizeBasePath(tc.raw)
			if err == nil {
				t.Fatalf("normalizeBasePath(%q) = %q, expected error", tc.raw, got)
			}
		})
	}
}

func TestBasePathRoutingRedirectsAndPreservesRootPublicEndpoints(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)

	authMgr, err := auth.NewManager(auth.Config{BasePath: "/who"}, db, getClientIP)
	if err != nil {
		t.Fatalf("auth.NewManager: %v", err)
	}

	srv := &Server{
		db:        db,
		store:     NewStore(),
		accessLog: logger,
		auth:      authMgr,
	}
	if reloadErr := srv.ReloadFromDB(ctx); reloadErr != nil {
		t.Fatalf("ReloadFromDB: %v", reloadErr)
	}

	embeddedFS, err := ui.FS()
	if err != nil {
		t.Fatalf("ui.FS: %v", err)
	}
	_ = buildHTTPHandler(srv, "/who", embeddedFS)

	indexBytes, err := os.ReadFile(filepath.Join("ui", "placeholder.html"))
	if err != nil {
		t.Fatalf("read placeholder.html: %v", err)
	}
	spaFS := fstest.MapFS{
		"index.html":            {Data: indexBytes},
		"assets/app-abc123.js":  {Data: []byte("console.log('who');\n")},
		"assets/app-abc123.css": {Data: []byte("body { margin: 0; }\n")},
		"favicon.svg":           {Data: []byte("<svg></svg>")},
	}

	handler := buildHTTPHandler(srv, "/who", spaFS)

	assertRootPublicEndpoints(t, handler)
	assertBasePathSPARedirectAndPreAuth(t, handler)
	assertBasePathAuthAPIAnd404s(t, handler)
	assertHealthzExcludedFromAccessLogs(t, db, logger)
}

func assertRootPublicEndpoints(t *testing.T, handler http.Handler) {
	t.Helper()

	rWhoami := httptest.NewRequest(http.MethodGet, "/whoami", nil)
	rWhoami.Header.Set("X-Real-Ip", "198.51.100.77")
	wWhoami := httptest.NewRecorder()
	handler.ServeHTTP(wWhoami, rWhoami)
	if wWhoami.Code != http.StatusOK || strings.TrimSpace(wWhoami.Body.String()) != "198.51.100.77" {
		t.Fatalf("GET /whoami = %d %q, want 200 198.51.100.77", wWhoami.Code, wWhoami.Body.String())
	}

	rHeaders := httptest.NewRequest(http.MethodGet, "/whoami/headers", nil)
	rHeaders.Header.Set("X-Custom-Check", "hello")
	wHeaders := httptest.NewRecorder()
	handler.ServeHTTP(wHeaders, rHeaders)
	if wHeaders.Code != http.StatusOK || !strings.Contains(wHeaders.Body.String(), "X-Custom-Check: hello") {
		t.Fatalf("GET /whoami/headers = %d %q", wHeaders.Code, wHeaders.Body.String())
	}

	rIam := httptest.NewRequest(http.MethodGet, "/iam/alice/203.0.113.9", nil)
	rIam.RemoteAddr = "198.51.100.10:4321"
	wIam := httptest.NewRecorder()
	handler.ServeHTTP(wIam, rIam)
	if wIam.Code != http.StatusOK || strings.TrimSpace(wIam.Body.String()) != "203.0.113.9" {
		t.Fatalf("GET /iam/alice/203.0.113.9 = %d %q", wIam.Code, wIam.Body.String())
	}

	rWhois := httptest.NewRequest(http.MethodGet, "/whois/alice", nil)
	wWhois := httptest.NewRecorder()
	handler.ServeHTTP(wWhois, rWhois)
	if wWhois.Code != http.StatusOK || strings.TrimSpace(wWhois.Body.String()) != "203.0.113.9" {
		t.Fatalf("GET /whois/alice = %d %q", wWhois.Code, wWhois.Body.String())
	}

	rHealth := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	wHealth := httptest.NewRecorder()
	handler.ServeHTTP(wHealth, rHealth)
	if wHealth.Code != http.StatusOK || wHealth.Body.String() != "ok\n" {
		t.Fatalf("GET /healthz = %d %q, want 200 \"ok\\n\"", wHealth.Code, wHealth.Body.String())
	}
	if ct := wHealth.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		t.Fatalf("GET /healthz Content-Type = %q, want text/plain; charset=utf-8", ct)
	}
}

func assertBasePathSPARedirectAndPreAuth(t *testing.T, handler http.Handler) {
	t.Helper()

	rBase := httptest.NewRequest(http.MethodGet, "/who", nil)
	wBase := httptest.NewRecorder()
	handler.ServeHTTP(wBase, rBase)
	if wBase.Code != http.StatusFound || wBase.Header().Get("Location") != "/who/" {
		t.Fatalf("GET /who = %d Location=%q, want 302 /who/", wBase.Code, wBase.Header().Get("Location"))
	}

	rBaseQuery := httptest.NewRequest(http.MethodGet, "/who?auth_error=access_denied", nil)
	wBaseQuery := httptest.NewRecorder()
	handler.ServeHTTP(wBaseQuery, rBaseQuery)
	if wBaseQuery.Code != http.StatusFound || wBaseQuery.Header().Get("Location") != "/who/?auth_error=access_denied" {
		t.Fatalf("GET /who?auth_error=... = %d Location=%q", wBaseQuery.Code, wBaseQuery.Header().Get("Location"))
	}

	for _, p := range []string{"/who/", "/who/index.html"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", p, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("GET %s Cache-Control = %q, want no-store", p, got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("GET %s X-Content-Type-Options = %q, want nosniff", p, got)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Fatalf("GET %s X-Frame-Options = %q, want DENY", p, got)
		}
		body := rec.Body.String()
		if strings.Contains(body, "/api/v1/") || strings.Contains(body, "/assets/") {
			t.Fatalf("GET %s leaked SPA/API path in pre-auth HTML", p)
		}
	}

	for _, gated := range []string{"/who/assets/app-abc123.js", "/who/assets/missing.js", "/who/assets/", "/who/nonexistent"} {
		req := httptest.NewRequest(http.MethodGet, gated, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s = %d, want 401", gated, rec.Code)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("GET %s Cache-Control = %q, want no-store", gated, got)
		}
	}
}

func assertBasePathAuthAPIAnd404s(t *testing.T, handler http.Handler) {
	t.Helper()

	rStatus := httptest.NewRequest(http.MethodGet, "/who/auth/status", nil)
	wStatus := httptest.NewRecorder()
	handler.ServeHTTP(wStatus, rStatus)
	if wStatus.Code != http.StatusOK {
		t.Fatalf("GET /who/auth/status = %d, want 200", wStatus.Code)
	}
	var statusPayload map[string]any
	if decErr := json.Unmarshal(wStatus.Body.Bytes(), &statusPayload); decErr != nil {
		t.Fatalf("decode /who/auth/status JSON: %v", decErr)
	}
	if statusPayload["oidcEnabled"] != false {
		t.Fatalf("expected oidcEnabled=false, got %v", statusPayload["oidcEnabled"])
	}

	rAPI := httptest.NewRequest(http.MethodGet, "/who/api/v1/overview", nil)
	wAPI := httptest.NewRecorder()
	handler.ServeHTTP(wAPI, rAPI)
	if wAPI.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /who/api/v1/overview without OIDC = %d, want 503", wAPI.Code)
	}

	for _, unknown := range []string{"/", "/other"} {
		req := httptest.NewRequest(http.MethodGet, unknown, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", unknown, rec.Code)
		}
	}
}

func assertHealthzExcludedFromAccessLogs(t *testing.T, db *storage.DB, logger *AccessLogger) {
	t.Helper()
	ctx := context.Background()

	if closeErr := logger.Close(ctx); closeErr != nil {
		t.Fatalf("logger.Close: %v", closeErr)
	}
	page, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Limit: 50})
	if err != nil {
		t.Fatalf("QueryAccessLogs: %v", err)
	}
	if len(page.Items) != 4 {
		t.Fatalf("expected 4 access_logs entries (excluding /healthz), got %d", len(page.Items))
	}
	for _, item := range page.Items {
		if item.Path == "/healthz" {
			t.Fatalf("unexpected /healthz entry in access_logs: %+v", item)
		}
	}
}

func TestRootBasePathSPARoutingAndUnknownPath404(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)
	t.Cleanup(func() {
		_ = logger.Close(ctx)
	})

	authMgr, err := auth.NewManager(auth.Config{
		Issuer:        "https://idp.example.org",
		ClientID:      "who-admin",
		AllowedEmails: []string{"owner@example.org"},
	}, db, getClientIP)
	if err != nil {
		t.Fatalf("auth.NewManager: %v", err)
	}

	rawToken := "root-spa-session-token"
	now := time.Now().Unix()
	if sessErr := db.CreateSession(ctx, storage.Session{
		TokenHash:     sha256Hex(rawToken),
		Sub:           "sub-root",
		Email:         "owner@example.org",
		EmailVerified: true,
		CreatedAt:     now - 30,
		LastSeenAt:    now - 10,
		ExpiresAt:     now + 3600,
	}); sessErr != nil {
		t.Fatalf("CreateSession: %v", sessErr)
	}
	sessCookie := &http.Cookie{Name: "who_session", Value: rawToken}

	srv := &Server{
		db:        db,
		store:     NewStore(),
		accessLog: logger,
		auth:      authMgr,
	}
	if reloadErr := srv.ReloadFromDB(ctx); reloadErr != nil {
		t.Fatalf("ReloadFromDB: %v", reloadErr)
	}

	spaFS := fstest.MapFS{
		"index.html":     {Data: []byte("<!doctype html><title>root</title>")},
		"assets/main.js": {Data: []byte("export {};")},
		"manifest.json":  {Data: []byte(`{"name":"who"}`)},
	}

	handler := buildHTTPHandler(srv, "", spaFS)

	// Unauthenticated root returns sign-in HTML; static files return 401; POST / returns 405.
	rUnauth := httptest.NewRequest(http.MethodGet, "/", nil)
	wUnauth := httptest.NewRecorder()
	handler.ServeHTTP(wUnauth, rUnauth)
	if wUnauth.Code != http.StatusOK || strings.Contains(wUnauth.Body.String(), "<title>root</title>") || !strings.Contains(wUnauth.Body.String(), "./auth/oidc/login") {
		t.Fatalf("unauthenticated GET / = %d %q", wUnauth.Code, wUnauth.Body.String())
	}

	rUnauthManifest := httptest.NewRequest(http.MethodGet, "/manifest.json", nil)
	wUnauthManifest := httptest.NewRecorder()
	handler.ServeHTTP(wUnauthManifest, rUnauthManifest)
	if wUnauthManifest.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /manifest.json = %d, want 401", wUnauthManifest.Code)
	}

	rPostUnauth := httptest.NewRequest(http.MethodPost, "/", nil)
	wPostUnauth := httptest.NewRecorder()
	handler.ServeHTTP(wPostUnauth, rPostUnauth)
	if wPostUnauth.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unauthenticated POST / = %d, want 405", wPostUnauth.Code)
	}

	// Authenticated requests serve embedded SPA, manifest.json, 405 on POST /, and 404 on missing paths.
	assertAuthenticatedRootSPA(t, handler, sessCookie)
}

func assertAuthenticatedRootSPA(t *testing.T, handler http.Handler, sessCookie *http.Cookie) {
	t.Helper()

	rRoot := httptest.NewRequest(http.MethodGet, "/", nil)
	rRoot.AddCookie(sessCookie)
	wRoot := httptest.NewRecorder()
	handler.ServeHTTP(wRoot, rRoot)
	if wRoot.Code != http.StatusOK || !strings.Contains(wRoot.Body.String(), "<title>root</title>") {
		t.Fatalf("authenticated GET / = %d %q", wRoot.Code, wRoot.Body.String())
	}
	if got := wRoot.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("authenticated GET / Cache-Control = %q, want private, no-cache", got)
	}
	if got := wRoot.Header().Get("Vary"); got != "Cookie" {
		t.Fatalf("authenticated GET / Vary = %q, want Cookie", got)
	}

	rManifest := httptest.NewRequest(http.MethodGet, "/manifest.json", nil)
	rManifest.AddCookie(sessCookie)
	wManifest := httptest.NewRecorder()
	handler.ServeHTTP(wManifest, rManifest)
	if wManifest.Code != http.StatusOK || wManifest.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("authenticated GET /manifest.json = %d headers=%v", wManifest.Code, wManifest.Header())
	}

	rPost := httptest.NewRequest(http.MethodPost, "/", nil)
	rPost.AddCookie(sessCookie)
	wPost := httptest.NewRecorder()
	handler.ServeHTTP(wPost, rPost)
	if wPost.Code != http.StatusMethodNotAllowed {
		t.Fatalf("authenticated POST / = %d, want 405", wPost.Code)
	}

	rMissing := httptest.NewRequest(http.MethodGet, "/nonexistent", nil)
	rMissing.AddCookie(sessCookie)
	wMissing := httptest.NewRecorder()
	handler.ServeHTTP(wMissing, rMissing)
	if wMissing.Code != http.StatusNotFound {
		t.Fatalf("authenticated GET /nonexistent = %d, want 404", wMissing.Code)
	}
}

func TestSPAGatedBehindOIDC(t *testing.T) {
	spaFS := fstest.MapFS{
		"index.html":     {Data: []byte(`<!doctype html><script type="module" src="./assets/app.js"></script>`)},
		"assets/app.js":  {Data: []byte(`console.log("/api/v1/records");`)},
		"assets/app.css": {Data: []byte(`body{color:#000}`)},
	}

	t.Run("unconfigured OIDC serves setup HTML and 401s assets", func(t *testing.T) {
		assertUnconfiguredOIDCSPAGating(t, spaFS)
	})
	t.Run("configured OIDC gates unauthenticated callers and serves authenticated SPA", func(t *testing.T) {
		assertConfiguredOIDCSPAGating(t, spaFS)
	})
}

func assertUnconfiguredOIDCSPAGating(t *testing.T, spaFS fstest.MapFS) {
	t.Helper()

	db, _ := openAccessLogTestDB(t)
	authMgr, err := auth.NewManager(auth.Config{BasePath: "/who"}, db, getClientIP)
	if err != nil {
		t.Fatalf("auth.NewManager: %v", err)
	}
	srv := &Server{db: db, store: NewStore(), auth: authMgr}
	handler := buildHTTPHandler(srv, "/who", spaFS)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/who/", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /who/ = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "WHO_OIDC_ISSUER") || !strings.Contains(body, "WHO_OIDC_CLIENT_ID") {
		t.Fatalf("expected OIDC setup guidance in body, got %q", body)
	}
	if strings.Contains(body, "/api/v1/") || strings.Contains(body, "/assets/") {
		t.Fatalf("pre-auth setup HTML leaked /api/v1/ or /assets/: %s", body)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	for _, assetPath := range []string{"/who/assets/app.js", "/who/assets/nonexistent.js"} {
		assetRec := httptest.NewRecorder()
		handler.ServeHTTP(assetRec, httptest.NewRequest(http.MethodGet, assetPath, nil))
		if assetRec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s = %d, want 401", assetPath, assetRec.Code)
		}
		if got := assetRec.Header().Get("Cache-Control"); got != "no-store" {
			t.Fatalf("GET %s Cache-Control = %q, want no-store", assetPath, got)
		}
	}
}

func assertConfiguredOIDCSPAGating(t *testing.T, spaFS fstest.MapFS) {
	t.Helper()

	db, _ := openAccessLogTestDB(t)
	authMgr, err := auth.NewManager(auth.Config{
		Issuer:        "https://idp.example.org",
		ClientID:      "who-admin",
		BasePath:      "/who",
		AllowedEmails: []string{"owner@example.org"},
	}, db, getClientIP)
	if err != nil {
		t.Fatalf("auth.NewManager: %v", err)
	}
	srv := &Server{db: db, store: NewStore(), auth: authMgr}
	handler := buildHTTPHandler(srv, "/who", spaFS)

	assertPreAuthSignInResponse(t, handler)
	assertUnverifiedSessionRejectedAtSPAGate(t, db, handler)
	assertAuthenticatedSPAServing(t, db, handler)
}

func assertPreAuthSignInResponse(t *testing.T, handler http.Handler) {
	t.Helper()

	loginRec := httptest.NewRecorder()
	handler.ServeHTTP(loginRec, httptest.NewRequest(http.MethodGet, "/who/?auth_error=access_denied", nil))
	if loginRec.Code != http.StatusOK {
		t.Fatalf("GET /who/?auth_error=access_denied = %d, want 200", loginRec.Code)
	}
	loginBody := loginRec.Body.String()
	if !strings.Contains(loginBody, "./auth/oidc/login") {
		t.Fatalf("expected ./auth/oidc/login link in sign-in HTML, got %q", loginBody)
	}
	if !strings.Contains(loginBody, "allowlist") {
		t.Fatalf("expected access_denied error banner in sign-in HTML, got %q", loginBody)
	}
	if strings.Contains(loginBody, "/api/v1/") || strings.Contains(loginBody, "/assets/") {
		t.Fatalf("pre-auth sign-in HTML leaked /api/v1/ or /assets/: %s", loginBody)
	}
	if got := loginRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	unauthAssetRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthAssetRec, httptest.NewRequest(http.MethodGet, "/who/assets/app.js", nil))
	if unauthAssetRec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /who/assets/app.js = %d, want 401", unauthAssetRec.Code)
	}

	// Unknown/XSS auth_error values must never be reflected unescaped or raw.
	xssRec := httptest.NewRecorder()
	handler.ServeHTTP(xssRec, httptest.NewRequest(http.MethodGet, "/who/?auth_error=%3Cscript%3Ealert(1)%3C%2Fscript%3E", nil))
	if xssRec.Code != http.StatusOK || strings.Contains(xssRec.Body.String(), "<script>alert(1)</script>") {
		t.Fatalf("expected sanitized auth_error fallback without raw reflection, got %d %q", xssRec.Code, xssRec.Body.String())
	}

	// Known session_revoked error renders friendly banner and HEAD returns empty body with no-store.
	revokedBannerRec := httptest.NewRecorder()
	handler.ServeHTTP(revokedBannerRec, httptest.NewRequest(http.MethodGet, "/who/?auth_error=session_revoked", nil))
	if revokedBannerRec.Code != http.StatusOK || !strings.Contains(revokedBannerRec.Body.String(), "no longer valid") {
		t.Fatalf("expected session_revoked message, got %d %q", revokedBannerRec.Code, revokedBannerRec.Body.String())
	}

	headRec := httptest.NewRecorder()
	handler.ServeHTTP(headRec, httptest.NewRequest(http.MethodHead, "/who/", nil))
	if headRec.Code != http.StatusOK || headRec.Body.Len() != 0 || headRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("HEAD /who/ = %d len=%d cc=%q", headRec.Code, headRec.Body.Len(), headRec.Header().Get("Cache-Control"))
	}
}

func assertUnverifiedSessionRejectedAtSPAGate(t *testing.T, db *storage.DB, handler http.Handler) {
	t.Helper()

	now := time.Now().Unix()
	unverifiedToken := "unverified-spa-token"
	if sessErr := db.CreateSession(context.Background(), storage.Session{
		TokenHash:     sha256Hex(unverifiedToken),
		Sub:           "sub-unverified",
		Email:         "owner@example.org",
		EmailVerified: false,
		CreatedAt:     now - 10,
		LastSeenAt:    now - 10,
		ExpiresAt:     now + 3600,
	}); sessErr != nil {
		t.Fatalf("CreateSession unverified: %v", sessErr)
	}
	revokedReq := httptest.NewRequest(http.MethodGet, "/who/assets/app.js", nil)
	revokedReq.AddCookie(&http.Cookie{Name: "who_session", Value: unverifiedToken})
	revokedRec := httptest.NewRecorder()
	handler.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("unverified session GET /who/assets/app.js = %d, want 401", revokedRec.Code)
	}
}

func assertAuthenticatedSPAServing(t *testing.T, db *storage.DB, handler http.Handler) {
	t.Helper()

	now := time.Now().Unix()
	validToken := "verified-spa-token"
	if sessErr := db.CreateSession(context.Background(), storage.Session{
		TokenHash:     sha256Hex(validToken),
		Sub:           "sub-owner",
		Email:         "owner@example.org",
		EmailVerified: true,
		CreatedAt:     now - 10,
		LastSeenAt:    now - 10,
		ExpiresAt:     now + 3600,
	}); sessErr != nil {
		t.Fatalf("CreateSession verified: %v", sessErr)
	}
	validCookie := &http.Cookie{Name: "who_session", Value: validToken}

	idxReq := httptest.NewRequest(http.MethodGet, "/who/", nil)
	idxReq.AddCookie(validCookie)
	idxRec := httptest.NewRecorder()
	handler.ServeHTTP(idxRec, idxReq)
	if idxRec.Code != http.StatusOK || !strings.Contains(idxRec.Body.String(), "./assets/app.js") {
		t.Fatalf("authenticated GET /who/ = %d %q", idxRec.Code, idxRec.Body.String())
	}
	if got := idxRec.Header().Get("Cache-Control"); got != "private, no-cache" {
		t.Fatalf("authenticated index Cache-Control = %q, want private, no-cache", got)
	}
	if got := idxRec.Header().Get("Vary"); got != "Cookie" {
		t.Fatalf("authenticated index Vary = %q, want Cookie", got)
	}

	jsReq := httptest.NewRequest(http.MethodGet, "/who/assets/app.js", nil)
	jsReq.AddCookie(validCookie)
	jsRec := httptest.NewRecorder()
	handler.ServeHTTP(jsRec, jsReq)
	if jsRec.Code != http.StatusOK || !strings.Contains(jsRec.Body.String(), "/api/v1/records") {
		t.Fatalf("authenticated GET /who/assets/app.js = %d %q", jsRec.Code, jsRec.Body.String())
	}
	if got := jsRec.Header().Get("Cache-Control"); got != "private, max-age=31536000, immutable" {
		t.Fatalf("authenticated asset Cache-Control = %q, want private, max-age=31536000, immutable", got)
	}
	if got := jsRec.Header().Get("Vary"); got != "Cookie" {
		t.Fatalf("authenticated asset Vary = %q, want Cookie", got)
	}

	missingReq := httptest.NewRequest(http.MethodGet, "/who/assets/nonexistent.js", nil)
	missingReq.AddCookie(validCookie)
	missingRec := httptest.NewRecorder()
	handler.ServeHTTP(missingRec, missingReq)
	if missingRec.Code != http.StatusNotFound {
		t.Fatalf("authenticated GET /who/assets/nonexistent.js = %d, want 404", missingRec.Code)
	}
}

func TestParseRuntimeOptionsPrecedence(t *testing.T) {
	t.Run("defaults match spec without mutating global CommandLine", assertRuntimeOptionDefaults)
	t.Run("environment variables and CLI flag precedence", assertRuntimeOptionEnvAndCLIPrecedence)
	t.Run("verbose env truthy values and base-path errors", assertRuntimeOptionVerboseAndValidation)
}

func assertRuntimeOptionDefaults(t *testing.T) {
	t.Helper()

	origCommandLine := flag.CommandLine
	defaults, err := parseRuntimeOptions(nil, func(string) string { return "" })
	if err != nil {
		t.Fatalf("parseRuntimeOptions defaults error: %v", err)
	}
	if flag.CommandLine != origCommandLine {
		t.Fatal("parseRuntimeOptions mutated global flag.CommandLine")
	}

	want := RuntimeOptions{
		Port:    "80",
		DataDir: "./data",
	}
	if !reflect.DeepEqual(defaults, want) {
		t.Fatalf("defaults = %#v, want %#v", defaults, want)
	}
}

func assertRuntimeOptionEnvAndCLIPrecedence(t *testing.T) {
	t.Helper()

	envMap := map[string]string{
		"WHO_PORT":                "8080",
		"WHO_VERBOSE":             "YES",
		"WHO_CONFIG":              "/etc/who/config.json",
		"WHO_DATA_DIR":            "/var/lib/who",
		"WHO_BASE_PATH":           "/who/",
		"WHO_OIDC_ISSUER":         "https://idp.example.org",
		"WHO_OIDC_CLIENT_ID":      "env-client",
		"WHO_OIDC_CLIENT_SECRET":  "env-secret",
		"WHO_OIDC_REDIRECT_URL":   "https://example.org/who/auth/oidc/callback",
		"WHO_OIDC_ALLOWED_EMAILS": " admin@example.org , , ops@example.org ",
		"WHO_OIDC_ALLOWED_SUBS":   " sub-1 , , sub-2 ",
	}
	getenv := func(k string) string { return envMap[k] }

	fromEnv, err := parseRuntimeOptions(nil, getenv)
	if err != nil {
		t.Fatalf("parseRuntimeOptions from env error: %v", err)
	}
	wantEnv := RuntimeOptions{
		Port:              "8080",
		Verbose:           true,
		ConfigPath:        "/etc/who/config.json",
		DataDir:           "/var/lib/who",
		BasePath:          "/who",
		OIDCIssuer:        "https://idp.example.org",
		OIDCClientID:      "env-client",
		OIDCClientSecret:  "env-secret",
		OIDCRedirectURL:   "https://example.org/who/auth/oidc/callback",
		OIDCAllowedEmails: []string{"admin@example.org", "ops@example.org"},
		OIDCAllowedSubs:   []string{"sub-1", "sub-2"},
	}
	if !reflect.DeepEqual(fromEnv, wantEnv) {
		t.Fatalf("fromEnv = %#v, want %#v", fromEnv, wantEnv)
	}

	cliArgs := []string{
		"--port", "9090",
		"--verbose=false",
		"--config", "/tmp/override.json",
		"--data-dir", "/tmp/data",
		"--base-path", "admin",
		"--oidc-issuer", "https://override.example.org",
		"--oidc-client-id", "cli-client",
		"--oidc-client-secret", "cli-secret",
		"--oidc-redirect-url", "https://override.example.org/admin/auth/oidc/callback",
		"--oidc-allowed-emails", "owner@example.org, ,sec@example.org",
		"--oidc-allowed-subs", "cli-sub",
	}
	overridden, err := parseRuntimeOptions(cliArgs, getenv)
	if err != nil {
		t.Fatalf("parseRuntimeOptions CLI override error: %v", err)
	}
	wantCLI := RuntimeOptions{
		Port:              "9090",
		Verbose:           false,
		ConfigPath:        "/tmp/override.json",
		DataDir:           "/tmp/data",
		BasePath:          "/admin",
		OIDCIssuer:        "https://override.example.org",
		OIDCClientID:      "cli-client",
		OIDCClientSecret:  "cli-secret",
		OIDCRedirectURL:   "https://override.example.org/admin/auth/oidc/callback",
		OIDCAllowedEmails: []string{"owner@example.org", "sec@example.org"},
		OIDCAllowedSubs:   []string{"cli-sub"},
	}
	if !reflect.DeepEqual(overridden, wantCLI) {
		t.Fatalf("overridden = %#v, want %#v", overridden, wantCLI)
	}
}

func assertRuntimeOptionVerboseAndValidation(t *testing.T) {
	t.Helper()

	for _, rawVal := range []string{"1", "true", "TRUE", "yes", "Yes", "on", "ON"} {
		opts, err := parseRuntimeOptions(nil, func(k string) string {
			if k == "WHO_VERBOSE" {
				return rawVal
			}
			return ""
		})
		if err != nil || !opts.Verbose {
			t.Fatalf("WHO_VERBOSE=%q expected Verbose=true, got %+v err=%v", rawVal, opts, err)
		}
	}

	if _, err := parseRuntimeOptions([]string{"--base-path", "/whoami"}, nil); err == nil {
		t.Fatal("expected error for colliding --base-path /whoami")
	}
}

func TestParseRuntimeOptionsDDNSEndpoint(t *testing.T) {
	defaults, err := parseRuntimeOptions(nil, func(string) string { return "" })
	if err != nil {
		t.Fatalf("parseRuntimeOptions defaults error: %v", err)
	}
	if defaults.DDNSEndpoint != "" {
		t.Fatalf("default DDNSEndpoint = %q, want empty string", defaults.DDNSEndpoint)
	}

	getenv := func(k string) string {
		if k == "WHO_DDNS_ENDPOINT" {
			return "  http://mock-sink:9999  "
		}
		return ""
	}
	fromEnv, err := parseRuntimeOptions(nil, getenv)
	if err != nil {
		t.Fatalf("parseRuntimeOptions env error: %v", err)
	}
	if fromEnv.DDNSEndpoint != "http://mock-sink:9999" {
		t.Fatalf("env DDNSEndpoint = %q, want %q", fromEnv.DDNSEndpoint, "http://mock-sink:9999")
	}

	overridden, err := parseRuntimeOptions([]string{"--ddns-endpoint", " http://override:8080 "}, getenv)
	if err != nil {
		t.Fatalf("parseRuntimeOptions CLI override error: %v", err)
	}
	if overridden.DDNSEndpoint != "http://override:8080" {
		t.Fatalf("CLI override DDNSEndpoint = %q, want %q", overridden.DDNSEndpoint, "http://override:8080")
	}

	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)
	t.Cleanup(func() {
		_ = logger.Close(context.Background())
	})
	srv, initErr := initServer(context.Background(), &fromEnv, db, logger)
	if initErr != nil {
		t.Fatalf("initServer: %v", initErr)
	}
	if srv.ddnsEndpoint != "http://mock-sink:9999" {
		t.Fatalf("srv.ddnsEndpoint = %q, want %q", srv.ddnsEndpoint, "http://mock-sink:9999")
	}
}

func TestRetentionPassPrunesLogsAndExpiredSessions(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)

	seeded, seedErr := seedDatabaseFromConfig(ctx, db, filepath.Join(t.TempDir(), "missing.json"))
	if seedErr != nil || seeded {
		t.Fatalf("missing config seed = (%v, %v), want (false, nil)", seeded, seedErr)
	}

	now := time.Now()
	oldMs := now.Add(-40 * 24 * time.Hour).UnixMilli()
	freshMs := now.Add(-1 * time.Hour).UnixMilli()
	if batchErr := db.BatchInsertAccessLogs(ctx, []storage.AccessLogEntry{
		{Kind: "whoami", Method: http.MethodGet, Path: "/whoami", StatusCode: http.StatusOK, CreatedAt: oldMs},
		{Kind: "whoami", Method: http.MethodGet, Path: "/whoami", StatusCode: http.StatusOK, CreatedAt: freshMs},
	}); batchErr != nil {
		t.Fatalf("BatchInsertAccessLogs: %v", batchErr)
	}
	if expErr := db.CreateSession(ctx, storage.Session{
		TokenHash:  "expired-hash",
		Sub:        "sub-old",
		CreatedAt:  now.Unix() - 7200,
		LastSeenAt: now.Unix() - 3600,
		ExpiresAt:  now.Unix() - 10,
	}); expErr != nil {
		t.Fatalf("CreateSession expired: %v", expErr)
	}
	if actErr := db.CreateSession(ctx, storage.Session{
		TokenHash:  "active-hash",
		Sub:        "sub-active",
		CreatedAt:  now.Unix() - 60,
		LastSeenAt: now.Unix() - 30,
		ExpiresAt:  now.Unix() + 3600,
	}); actErr != nil {
		t.Fatalf("CreateSession active: %v", actErr)
	}

	runRetentionPass(ctx, db)

	accessPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Limit: 10})
	if err != nil || len(accessPage.Items) != 1 {
		t.Fatalf("expected 1 fresh access log after retention, got %d (err=%v)", len(accessPage.Items), err)
	}
	sessions, err := db.ListSessions(ctx)
	if err != nil || len(sessions) != 1 || sessions[0].TokenHash != "active-hash" {
		t.Fatalf("expected only active session after retention, got %+v (err=%v)", sessions, err)
	}
}

func TestRunBootstrapSeedAndGracefulShutdown(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()

	touchPath := filepath.Join(tmpDir, "router.json")
	seedPath := filepath.Join(tmpDir, "config.json")
	seedJSON := `{
  "who": [
    {"iam": "router", "ip": "198.51.100.1", "last_update": 1700000000}
  ],
  "touch": [
    {"iam": "router", "path": "` + filepath.ToSlash(touchPath) + `"}
  ]
}`
	if writeErr := os.WriteFile(seedPath, []byte(seedJSON), 0o600); writeErr != nil {
		t.Fatalf("write seed config: %v", writeErr)
	}

	dataDir := filepath.Join(tmpDir, "live-data")
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	ready := make(chan string, 1)
	done := make(chan error, 1)
	opts := RuntimeOptions{
		Port:       "0",
		ConfigPath: seedPath,
		DataDir:    dataDir,
		BasePath:   "/who",
	}
	go func() {
		done <- run(runCtx, &opts, ready)
	}()

	addr := waitServerReady(t, ready, done)

	if _, statErr := os.Stat(touchPath); statErr != nil {
		t.Fatalf("expected startup touch file at %s: %v", touchPath, statErr)
	}

	assertLiveWhoisResponse(t, addr, "router", "198.51.100.1")

	cancelRun()
	select {
	case shutdownErr := <-done:
		if shutdownErr != nil {
			t.Fatalf("graceful shutdown returned error: %v", shutdownErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for graceful shutdown")
	}

	verifyFlushedAccessLogAndIdempotentSeed(t, dataDir, seedPath, "router")
}

func waitServerReady(t *testing.T, ready <-chan string, done <-chan error) string {
	t.Helper()
	select {
	case addr := <-ready:
		return addr
	case runErr := <-done:
		t.Fatalf("run exited early before listening: %v", runErr)
		return ""
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for server to listen")
		return ""
	}
}

func assertLiveWhoisResponse(t *testing.T, addr, name, wantIP string) {
	t.Helper()
	httpClient := &http.Client{Timeout: 3 * time.Second}
	resp, err := httpClient.Get("http://" + addr + "/whois/" + name)
	if err != nil {
		t.Fatalf("GET /whois/%s: %v", name, err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != wantIP {
		t.Fatalf("GET /whois/%s = %d %q, want 200 %s", name, resp.StatusCode, string(body), wantIP)
	}
}

func verifyFlushedAccessLogAndIdempotentSeed(t *testing.T, dataDir, seedPath, wantIAM string) {
	t.Helper()
	ctx := context.Background()

	reopened, err := storage.Open(dataDir)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	logs, err := reopened.QueryAccessLogs(ctx, storage.AccessLogFilter{Limit: 10})
	if err != nil || len(logs.Items) != 1 || logs.Items[0].IAM != wantIAM {
		t.Fatalf("expected flushed access log for %s after shutdown, got %+v (err=%v)", wantIAM, logs.Items, err)
	}

	seededAgain, err := seedDatabaseFromConfig(ctx, reopened, seedPath)
	if err != nil || seededAgain {
		t.Fatalf("second seedDatabaseFromConfig = (%v, %v), want (false, nil)", seededAgain, err)
	}
}

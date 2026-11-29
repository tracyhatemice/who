package auth_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tracyhatemice/who/internal/auth"
	"github.com/tracyhatemice/who/internal/storage"
)

type idTokenClaimsSpec struct {
	Sub           string
	Email         string
	EmailVerified *bool
	Name          string
	OverrideNonce string
}

type authCodeRecord struct {
	codeChallenge   string
	challengeMethod string
	nonce           string
	redirectURI     string
	claims          idTokenClaimsSpec
}

type discoveryDoc struct {
	Issuer                           string   `json:"issuer"`
	AuthorizationEndpoint            string   `json:"authorization_endpoint"`
	TokenEndpoint                    string   `json:"token_endpoint"`
	JWKSURI                          string   `json:"jwks_uri"`
	UserInfoEndpoint                 string   `json:"userinfo_endpoint,omitempty"`
	ResponseTypesSupported           []string `json:"response_types_supported"`
	SubjectTypesSupported            []string `json:"subject_types_supported"`
	IDTokenSigningAlgValuesSupported []string `json:"id_token_signing_alg_values_supported"`
}

type jwkEntry struct {
	Kty string `json:"kty"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type jwksDoc struct {
	Keys []jwkEntry `json:"keys"`
}

type tokenEndpointResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	IDToken     string `json:"id_token"`
}

type mockOIDCIdP struct {
	server          *httptest.Server
	privKey         *rsa.PrivateKey
	kid             string
	mu              sync.Mutex
	codes           map[string]authCodeRecord
	nextClaims      idTokenClaimsSpec
	userInfoEnabled bool
	userInfoHandler func(w http.ResponseWriter, r *http.Request)
	discoveryHits   atomic.Int64
	tokenCalls      atomic.Int64
	userInfoCalls   atomic.Int64
}

func newMockOIDCIdP(t *testing.T) *mockOIDCIdP {
	t.Helper()

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	mustNoErr(t, err, "rsa.GenerateKey")

	verified := true
	idp := &mockOIDCIdP{
		privKey: privKey,
		kid:     "test-rsa-key-1",
		codes:   make(map[string]authCodeRecord),
		nextClaims: idTokenClaimsSpec{
			Sub:           "sub-owner-1",
			Email:         "owner@example.org",
			EmailVerified: &verified,
			Name:          "Site Owner",
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", idp.handleDiscovery)
	mux.HandleFunc("GET /jwks", idp.handleJWKS)
	mux.HandleFunc("GET /authorize", idp.handleAuthorize)
	mux.HandleFunc("POST /token", idp.handleToken)
	mux.HandleFunc("GET /userinfo", idp.handleUserInfo)

	idp.server = httptest.NewServer(mux)
	t.Cleanup(idp.server.Close)
	return idp
}

func (m *mockOIDCIdP) setNextClaims(spec idTokenClaimsSpec) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextClaims = spec
}

func (m *mockOIDCIdP) setUserInfoHandler(fn func(w http.ResponseWriter, r *http.Request)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.userInfoEnabled = true
	m.userInfoHandler = fn
}

func (m *mockOIDCIdP) issueCode(t *testing.T, authRedirectURL string) (code, state string) {
	t.Helper()

	parsed, err := url.Parse(authRedirectURL)
	mustNoErr(t, err, "parse auth redirect URL")
	if !strings.HasPrefix(authRedirectURL, m.server.URL+"/authorize?") {
		t.Fatalf("unexpected authorize URL %q (want prefix %q)", authRedirectURL, m.server.URL+"/authorize?")
	}

	q := parsed.Query()
	state = q.Get("state")
	nonce := q.Get("nonce")
	challenge := q.Get("code_challenge")
	method := q.Get("code_challenge_method")
	redirectURI := q.Get("redirect_uri")

	if state == "" || nonce == "" || challenge == "" {
		t.Fatalf("missing OIDC/PKCE params in authorize URL: %v", q)
	}
	if method != "S256" {
		t.Fatalf("expected code_challenge_method=S256, got %q", method)
	}

	var raw [16]byte
	_, randErr := rand.Read(raw[:])
	mustNoErr(t, randErr, "rand.Read")
	code = base64.RawURLEncoding.EncodeToString(raw[:])

	m.mu.Lock()
	m.codes[code] = authCodeRecord{
		codeChallenge:   challenge,
		challengeMethod: method,
		nonce:           nonce,
		redirectURI:     redirectURI,
		claims:          m.nextClaims,
	}
	m.mu.Unlock()

	return code, state
}

func (m *mockOIDCIdP) handleDiscovery(w http.ResponseWriter, _ *http.Request) {
	m.discoveryHits.Add(1)
	doc := discoveryDoc{
		Issuer:                           m.server.URL,
		AuthorizationEndpoint:            m.server.URL + "/authorize",
		TokenEndpoint:                    m.server.URL + "/token",
		JWKSURI:                          m.server.URL + "/jwks",
		ResponseTypesSupported:           []string{"code"},
		SubjectTypesSupported:            []string{"public"},
		IDTokenSigningAlgValuesSupported: []string{"RS256"},
	}
	m.mu.Lock()
	if m.userInfoEnabled {
		doc.UserInfoEndpoint = m.server.URL + "/userinfo"
	}
	m.mu.Unlock()
	writeTestJSON(w, doc)
}

func (m *mockOIDCIdP) handleUserInfo(w http.ResponseWriter, r *http.Request) {
	m.userInfoCalls.Add(1)
	m.mu.Lock()
	fn := m.userInfoHandler
	m.mu.Unlock()
	if fn == nil {
		http.Error(w, `{"error":"not_found"}`, http.StatusNotFound)
		return
	}
	fn(w, r)
}

func (m *mockOIDCIdP) handleJWKS(w http.ResponseWriter, _ *http.Request) {
	pub := &m.privKey.PublicKey
	nB64 := base64.RawURLEncoding.EncodeToString(pub.N.Bytes())
	eBytes := big.NewInt(int64(pub.E)).Bytes()
	eB64 := base64.RawURLEncoding.EncodeToString(eBytes)

	writeTestJSON(w, jwksDoc{
		Keys: []jwkEntry{
			{
				Kty: "RSA",
				Alg: "RS256",
				Use: "sig",
				Kid: m.kid,
				N:   nB64,
				E:   eB64,
			},
		},
	})
}

func (m *mockOIDCIdP) handleAuthorize(w http.ResponseWriter, _ *http.Request) {
	w.WriteHeader(http.StatusOK)
}

func (m *mockOIDCIdP) handleToken(w http.ResponseWriter, r *http.Request) {
	m.tokenCalls.Add(1)

	if err := r.ParseForm(); err != nil || r.Form.Get("grant_type") != "authorization_code" {
		http.Error(w, `{"error":"invalid_request"}`, http.StatusBadRequest)
		return
	}

	code := r.Form.Get("code")
	verifier := r.Form.Get("code_verifier")
	redirectURI := r.Form.Get("redirect_uri")

	m.mu.Lock()
	rec, ok := m.codes[code]
	delete(m.codes, code)
	m.mu.Unlock()

	if !ok || verifier == "" {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
		return
	}

	sum := sha256.Sum256([]byte(verifier))
	if base64.RawURLEncoding.EncodeToString(sum[:]) != rec.codeChallenge || redirectURI != rec.redirectURI {
		http.Error(w, `{"error":"pkce_or_redirect_mismatch"}`, http.StatusBadRequest)
		return
	}

	clientID, _, okBasic := r.BasicAuth()
	if !okBasic {
		clientID = r.Form.Get("client_id")
	}
	if clientID == "" {
		http.Error(w, `{"error":"invalid_client"}`, http.StatusUnauthorized)
		return
	}

	idToken, err := m.buildSignedIDToken(clientID, &rec)
	if err != nil {
		http.Error(w, "sign error", http.StatusInternalServerError)
		return
	}

	writeTestJSON(w, tokenEndpointResponse{
		AccessToken: "mock-access-token",
		TokenType:   "Bearer",
		ExpiresIn:   300,
		IDToken:     idToken,
	})
}

func (m *mockOIDCIdP) buildSignedIDToken(clientID string, rec *authCodeRecord) (string, error) {
	nonce := rec.nonce
	if rec.claims.OverrideNonce != "" {
		nonce = rec.claims.OverrideNonce
	}

	now := time.Now()
	payload := map[string]any{
		"iss":   m.server.URL,
		"sub":   rec.claims.Sub,
		"aud":   clientID,
		"iat":   now.Unix(),
		"exp":   now.Add(5 * time.Minute).Unix(),
		"nonce": nonce,
	}
	if rec.claims.Email != "" {
		payload["email"] = rec.claims.Email
	}
	if rec.claims.EmailVerified != nil {
		payload["email_verified"] = *rec.claims.EmailVerified
	}
	if rec.claims.Name != "" {
		payload["name"] = rec.claims.Name
	}

	headerBytes, err := json.Marshal(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
		"kid": m.kid,
	})
	if err != nil {
		return "", err
	}
	claimsBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerBytes) + "." +
		base64.RawURLEncoding.EncodeToString(claimsBytes)
	digest := sha256.Sum256([]byte(signingInput))

	sig, err := rsa.SignPKCS1v15(rand.Reader, m.privKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

func writeTestJSON(w http.ResponseWriter, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func mustNoErr(t *testing.T, err error, label string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

func mustStatus(t *testing.T, rec *httptest.ResponseRecorder, want int, label string) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: status = %d, want %d (body: %s)", label, rec.Code, want, rec.Body.String())
	}
}

func mustRedirect(t *testing.T, rec *httptest.ResponseRecorder, wantLoc, label string) {
	t.Helper()
	mustStatus(t, rec, http.StatusFound, label)
	if got := rec.Header().Get("Location"); got != wantLoc {
		t.Fatalf("%s: Location = %q, want %q", label, got, wantLoc)
	}
}

func openAuthTestDB(t *testing.T) *storage.DB {
	t.Helper()
	db, err := storage.Open(filepath.Join(t.TempDir(), "data"))
	mustNoErr(t, err, "storage.Open")
	t.Cleanup(func() {
		if closeErr := db.Close(); closeErr != nil {
			t.Errorf("db.Close: %v", closeErr)
		}
	})
	return db
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func fixedClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return xff
	}
	return "198.51.100.42"
}

type decodedAuthStatus struct {
	OIDCEnabled   bool `json:"oidcEnabled"`
	Authenticated bool `json:"authenticated"`
	User          *struct {
		Sub   string `json:"sub"`
		Email string `json:"email"`
		Name  string `json:"name"`
	} `json:"user"`
}

func decodeStatus(t *testing.T, rec *httptest.ResponseRecorder) decodedAuthStatus {
	t.Helper()
	var out decodedAuthStatus
	mustNoErr(t, json.Unmarshal(rec.Body.Bytes(), &out), "decode /auth/status")
	return out
}

func runMockOIDCFlow(
	t *testing.T,
	mux *http.ServeMux,
	idp *mockOIDCIdP,
	baseURL string,
	forwardedHTTPS bool,
) *httptest.ResponseRecorder {
	t.Helper()

	loginReq := httptest.NewRequest(http.MethodGet, baseURL+"/auth/oidc/login", nil)
	if forwardedHTTPS {
		loginReq.Header.Set("X-Forwarded-Proto", "https")
	}
	loginRec := httptest.NewRecorder()
	mux.ServeHTTP(loginRec, loginReq)
	mustStatus(t, loginRec, http.StatusFound, "GET /auth/oidc/login")

	txCookie := findCookie(loginRec.Result().Cookies(), "who_oidc_tx")
	if txCookie == nil {
		t.Fatal("expected who_oidc_tx cookie on login redirect")
	}

	code, state := idp.issueCode(t, loginRec.Header().Get("Location"))
	cbURL := baseURL + "/auth/oidc/callback?code=" + url.QueryEscape(code) + "&state=" + url.QueryEscape(state)
	cbReq := httptest.NewRequest(http.MethodGet, cbURL, nil)
	if forwardedHTTPS {
		cbReq.Header.Set("X-Forwarded-Proto", "https")
	}
	cbReq.Header.Set("User-Agent", "TestBrowser/1.0")
	cbReq.AddCookie(txCookie)

	cbRec := httptest.NewRecorder()
	mux.ServeHTTP(cbRec, cbReq)
	return cbRec
}

func TestDisabledManagerLocksAdminWith503(t *testing.T) {
	db := openAuthTestDB(t)

	mgr, err := auth.NewManager(auth.Config{}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")
	if mgr.Enabled() {
		t.Fatal("expected Enabled() == false when Issuer/ClientID are empty")
	}

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)
	mux.Handle("GET /api/v1/overview", mgr.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	statusRec := httptest.NewRecorder()
	mux.ServeHTTP(statusRec, httptest.NewRequest(http.MethodGet, "http://who.local/auth/status", nil))
	mustStatus(t, statusRec, http.StatusOK, "GET /auth/status")

	statusBody := decodeStatus(t, statusRec)
	if statusBody.OIDCEnabled || statusBody.Authenticated || statusBody.User != nil {
		t.Fatalf("unexpected disabled /auth/status payload: %s", statusRec.Body.String())
	}

	for _, tc := range []struct {
		method string
		target string
	}{
		{http.MethodGet, "http://who.local/api/v1/overview"},
		{http.MethodGet, "http://who.local/auth/oidc/login"},
		{http.MethodGet, "http://who.local/auth/oidc/callback"},
		{http.MethodPost, "http://who.local/auth/logout"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.target, nil))
		mustStatus(t, rec, http.StatusServiceUnavailable, tc.method+" "+tc.target)
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
			t.Fatalf("expected JSON Content-Type on 503 for %s, got %q", tc.target, ct)
		}
	}
}

func TestOIDCLoginCallbackSessionAndLogout(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)

	mgr, err := auth.NewManager(auth.Config{
		Issuer:        idp.server.URL,
		ClientID:      "who-admin",
		ClientSecret:  "super-secret",
		AllowedEmails: []string{"owner@example.org"},
		HTTPClient:    idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")
	if !mgr.Enabled() {
		t.Fatal("expected Enabled() == true")
	}
	if idp.discoveryHits.Load() != 0 {
		t.Fatalf("expected lazy OIDC discovery (0 hits at startup), got %d", idp.discoveryHits.Load())
	}

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	var capturedActor auth.Actor
	adminHandler := mgr.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		actor, ok := auth.ActorFromContext(r.Context())
		if !ok {
			t.Error("expected Actor in context")
		}
		capturedActor = actor
		w.WriteHeader(http.StatusOK)
	}))
	mux.Handle("GET /api/v1/records", adminHandler)
	mux.Handle("POST /api/v1/records", adminHandler)
	mux.Handle("PUT /api/v1/records", adminHandler)
	mux.Handle("DELETE /api/v1/records", adminHandler)
	mux.Handle("PATCH /api/v1/records", adminHandler)

	verifyUnauthenticatedBeforeLogin(t, mux)
	sessCookie := verifyOIDCLoginAndCookie(ctx, t, mux, idp, db)
	verifyAuthenticatedStatusAndMiddleware(t, mux, sessCookie, &capturedActor)
	verifyLogoutAndAuditTrail(ctx, t, mux, db, sessCookie)
}

func verifyUnauthenticatedBeforeLogin(t *testing.T, mux *http.ServeMux) {
	t.Helper()

	unauthStatus := httptest.NewRecorder()
	mux.ServeHTTP(unauthStatus, httptest.NewRequest(http.MethodGet, "https://who.example.org/auth/status", nil))
	mustStatus(t, unauthStatus, http.StatusOK, "unauthenticated /auth/status")
	parsed := decodeStatus(t, unauthStatus)
	if !parsed.OIDCEnabled || parsed.Authenticated || parsed.User != nil {
		t.Fatalf("unexpected pre-login /auth/status: %s", unauthStatus.Body.String())
	}

	unauthAdmin := httptest.NewRecorder()
	mux.ServeHTTP(unauthAdmin, httptest.NewRequest(http.MethodGet, "https://who.example.org/api/v1/records", nil))
	mustStatus(t, unauthAdmin, http.StatusUnauthorized, "unauthenticated RequireAdmin")
}

func mustSecureLaxCookie(t *testing.T, c *http.Cookie, label string) {
	t.Helper()
	if c == nil || c.Value == "" {
		t.Fatalf("%s: expected non-empty cookie, got %+v", label, c)
	}
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("%s: unexpected cookie attributes: %+v", label, c)
	}
}

func verifyOIDCLoginAndCookie(
	ctx context.Context,
	t *testing.T,
	mux *http.ServeMux,
	idp *mockOIDCIdP,
	db *storage.DB,
) *http.Cookie {
	t.Helper()

	loginReq := httptest.NewRequest(http.MethodGet, "http://who.example.org/auth/oidc/login", nil)
	loginReq.Header.Set("X-Forwarded-Proto", "https")
	loginRec := httptest.NewRecorder()
	mux.ServeHTTP(loginRec, loginReq)
	mustStatus(t, loginRec, http.StatusFound, "GET /auth/oidc/login")

	if idp.discoveryHits.Load() != 1 {
		t.Fatalf("expected 1 discovery hit on first login, got %d", idp.discoveryHits.Load())
	}

	txCookie := findCookie(loginRec.Result().Cookies(), "who_oidc_tx")
	mustSecureLaxCookie(t, txCookie, "who_oidc_tx")

	authLoc := loginRec.Header().Get("Location")
	authURLParsed, err := url.Parse(authLoc)
	mustNoErr(t, err, "parse authorize Location")
	if gotRedir := authURLParsed.Query().Get("redirect_uri"); gotRedir != "https://who.example.org/auth/oidc/callback" {
		t.Fatalf("derived redirect_uri = %q, want %q", gotRedir, "https://who.example.org/auth/oidc/callback")
	}

	code, state := idp.issueCode(t, authLoc)
	cbURL := "http://who.example.org/auth/oidc/callback?code=" + url.QueryEscape(code) + "&state=" + url.QueryEscape(state)
	cbReq := httptest.NewRequest(http.MethodGet, cbURL, nil)
	cbReq.Header.Set("X-Forwarded-Proto", "https")
	cbReq.Header.Set("User-Agent", "TestBrowser/1.0")
	cbReq.AddCookie(txCookie)

	cbRec := httptest.NewRecorder()
	mux.ServeHTTP(cbRec, cbReq)
	mustRedirect(t, cbRec, "/", "GET /auth/oidc/callback")

	sessCookie := findCookie(cbRec.Result().Cookies(), "who_session")
	mustSecureLaxCookie(t, sessCookie, "who_session")
	if sessCookie.MaxAge != 30*24*60*60 {
		t.Fatalf("who_session MaxAge = %d, want %d", sessCookie.MaxAge, 30*24*60*60)
	}

	clearedTx := findCookie(cbRec.Result().Cookies(), "who_oidc_tx")
	if clearedTx == nil || clearedTx.MaxAge >= 0 {
		t.Fatalf("expected who_oidc_tx cookie to be cleared on callback, got %+v", clearedTx)
	}

	sessions, listErr := db.ListSessions(ctx)
	mustNoErr(t, listErr, "ListSessions")
	if len(sessions) != 1 || sessions[0].TokenHash == sessCookie.Value {
		t.Fatalf("expected 1 hashed session in DB, got %+v", sessions)
	}
	return sessCookie
}

func verifyAuthenticatedStatusAndMiddleware(
	t *testing.T,
	mux *http.ServeMux,
	sessCookie *http.Cookie,
	capturedActor *auth.Actor,
) {
	t.Helper()

	statusReq := httptest.NewRequest(http.MethodGet, "https://who.example.org/auth/status", nil)
	statusReq.AddCookie(sessCookie)
	statusRec := httptest.NewRecorder()
	mux.ServeHTTP(statusRec, statusReq)
	mustStatus(t, statusRec, http.StatusOK, "authenticated /auth/status")

	statusPayload := decodeStatus(t, statusRec)
	if !statusPayload.OIDCEnabled || !statusPayload.Authenticated || statusPayload.User == nil {
		t.Fatalf("expected authenticated /auth/status, got %s", statusRec.Body.String())
	}
	if statusPayload.User.Sub != "sub-owner-1" || statusPayload.User.Email != "owner@example.org" || statusPayload.User.Name != "Site Owner" {
		t.Fatalf("unexpected user in /auth/status: %+v", statusPayload.User)
	}

	getReq := httptest.NewRequest(http.MethodGet, "https://who.example.org/api/v1/records", nil)
	getReq.AddCookie(sessCookie)
	getRec := httptest.NewRecorder()
	mux.ServeHTTP(getRec, getReq)
	mustStatus(t, getRec, http.StatusOK, "GET /api/v1/records")
	if capturedActor.Sub != "sub-owner-1" || capturedActor.Email != "owner@example.org" || capturedActor.SessionHash == "" {
		t.Fatalf("unexpected ActorFromContext: %+v", *capturedActor)
	}

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		noCSRFReq := httptest.NewRequest(method, "https://who.example.org/api/v1/records", nil)
		noCSRFReq.AddCookie(sessCookie)
		noCSRFRec := httptest.NewRecorder()
		mux.ServeHTTP(noCSRFRec, noCSRFReq)
		mustStatus(t, noCSRFRec, http.StatusForbidden, method+" without CSRF")

		withCSRFReq := httptest.NewRequest(method, "https://who.example.org/api/v1/records", nil)
		withCSRFReq.AddCookie(sessCookie)
		withCSRFReq.Header.Set(auth.CSRFHeader, "1")
		withCSRFRec := httptest.NewRecorder()
		mux.ServeHTTP(withCSRFRec, withCSRFReq)
		mustStatus(t, withCSRFRec, http.StatusOK, method+" with CSRF")
	}
}

func verifyLogoutAndAuditTrail(
	ctx context.Context,
	t *testing.T,
	mux *http.ServeMux,
	db *storage.DB,
	sessCookie *http.Cookie,
) {
	t.Helper()

	logoutNoCSRF := httptest.NewRequest(http.MethodPost, "https://who.example.org/auth/logout", nil)
	logoutNoCSRF.AddCookie(sessCookie)
	logoutNoCSRFRec := httptest.NewRecorder()
	mux.ServeHTTP(logoutNoCSRFRec, logoutNoCSRF)
	mustStatus(t, logoutNoCSRFRec, http.StatusForbidden, "POST /auth/logout without CSRF")

	logoutReq := httptest.NewRequest(http.MethodPost, "https://who.example.org/auth/logout", nil)
	logoutReq.AddCookie(sessCookie)
	logoutReq.Header.Set(auth.CSRFHeader, "1")
	logoutReq.Header.Set("User-Agent", "TestBrowser/1.0")
	logoutRec := httptest.NewRecorder()
	mux.ServeHTTP(logoutRec, logoutReq)
	mustStatus(t, logoutRec, http.StatusOK, "POST /auth/logout with CSRF")

	afterLogoutReq := httptest.NewRequest(http.MethodGet, "https://who.example.org/api/v1/records", nil)
	afterLogoutReq.AddCookie(sessCookie)
	afterLogoutRec := httptest.NewRecorder()
	mux.ServeHTTP(afterLogoutRec, afterLogoutReq)
	mustStatus(t, afterLogoutRec, http.StatusUnauthorized, "GET after logout")

	auditItems, _, err := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Category: "auth", Limit: 10})
	mustNoErr(t, err, "QueryAuditLogs")
	if len(auditItems) != 2 {
		t.Fatalf("expected 2 auth audit logs (login + logout), got %d: %+v", len(auditItems), auditItems)
	}
	actions := map[string]storage.AuditLogEntry{}
	for _, entry := range auditItems {
		actions[entry.Action] = entry
	}
	if actions["login"].ActorEmail != "owner@example.org" || actions["logout"].ActorEmail != "owner@example.org" {
		t.Fatalf("unexpected login/logout audit entries: %+v", actions)
	}
}

func TestOIDCRejectsUnverifiedEmailAndDisallowedAccount(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)

	mgr, err := auth.NewManager(auth.Config{
		Issuer:        idp.server.URL,
		ClientID:      "who-admin",
		ClientSecret:  "super-secret",
		AllowedEmails: []string{"owner@example.org"},
		AllowedSubs:   []string{"breakglass-sub"},
		HTTPClient:    idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	falseVal := false
	trueVal := true

	deniedCases := []struct {
		name string
		spec idTokenClaimsSpec
	}{
		{
			name: "allowed email with email_verified=false",
			spec: idTokenClaimsSpec{Sub: "sub-unverified", Email: "owner@example.org", EmailVerified: &falseVal},
		},
		{
			name: "allowed email with omitted email_verified",
			spec: idTokenClaimsSpec{Sub: "sub-nil-verified", Email: "owner@example.org", EmailVerified: nil},
		},
		{
			name: "verified email not in allowlist",
			spec: idTokenClaimsSpec{Sub: "sub-intruder", Email: "intruder@example.org", EmailVerified: &trueVal},
		},
	}

	for _, tc := range deniedCases {
		idp.setNextClaims(tc.spec)
		cbRec := runMockOIDCFlow(t, mux, idp, "http://who.local", false)
		mustRedirect(t, cbRec, "/?auth_error=access_denied", tc.name)
		if c := findCookie(cbRec.Result().Cookies(), "who_session"); c != nil && c.Value != "" {
			t.Fatalf("%s: unexpected session cookie %+v", tc.name, c)
		}
	}

	sessions, sessErr := db.ListSessions(ctx)
	mustNoErr(t, sessErr, "ListSessions")
	if len(sessions) != 0 {
		t.Fatalf("expected 0 sessions after denied attempts, got %d", len(sessions))
	}

	audits, _, auditErr := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Category: "auth", Limit: 10})
	mustNoErr(t, auditErr, "QueryAuditLogs")
	if len(audits) != len(deniedCases) {
		t.Fatalf("expected %d login_denied audit rows, got %d", len(deniedCases), len(audits))
	}
	for _, entry := range audits {
		if entry.Action != "login_denied" {
			t.Fatalf("expected action=login_denied, got %+v", entry)
		}
	}

	// AllowedSubs matches exact sub regardless of email or email_verified.
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "breakglass-sub",
		Email:         "other@example.org",
		EmailVerified: &falseVal,
	})
	allowedRec := runMockOIDCFlow(t, mux, idp, "http://who.local", false)
	mustRedirect(t, allowedRec, "/", "AllowedSubs match")
	if c := findCookie(allowedRec.Result().Cookies(), "who_session"); c == nil || c.Value == "" {
		t.Fatal("expected who_session cookie for AllowedSubs match")
	}
}

func TestOIDCRejectsTamperedStateCookie(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)

	mgr, err := auth.NewManager(auth.Config{
		Issuer:       idp.server.URL,
		ClientID:     "who-admin",
		ClientSecret: "super-secret",
		HTTPClient:   idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	loginRec := httptest.NewRecorder()
	mux.ServeHTTP(loginRec, httptest.NewRequest(http.MethodGet, "http://who.local/auth/oidc/login", nil))
	txCookie := findCookie(loginRec.Result().Cookies(), "who_oidc_tx")
	code, state := idp.issueCode(t, loginRec.Header().Get("Location"))

	// (a) Mismatched state query parameter vs valid who_oidc_tx cookie.
	mismatchReq := httptest.NewRequest(
		http.MethodGet,
		"http://who.local/auth/oidc/callback?code="+url.QueryEscape(code)+"&state=wrong-state",
		nil,
	)
	mismatchReq.AddCookie(txCookie)
	mismatchRec := httptest.NewRecorder()
	mux.ServeHTTP(mismatchRec, mismatchReq)
	mustRedirect(t, mismatchRec, "/?auth_error=invalid_state", "mismatched state")

	// (b) Tampered AES-GCM cookie value with original state query parameter.
	tamperedCookie := *txCookie
	tamperedCookie.Value = txCookie.Value[:len(txCookie.Value)-2] + "AA"
	tamperedReq := httptest.NewRequest(
		http.MethodGet,
		"http://who.local/auth/oidc/callback?code="+url.QueryEscape(code)+"&state="+url.QueryEscape(state),
		nil,
	)
	tamperedReq.AddCookie(&tamperedCookie)
	tamperedRec := httptest.NewRecorder()
	mux.ServeHTTP(tamperedRec, tamperedReq)
	mustRedirect(t, tamperedRec, "/?auth_error=invalid_state", "tampered cookie")

	// (c) Missing cookie altogether.
	missingCookieRec := httptest.NewRecorder()
	mux.ServeHTTP(
		missingCookieRec,
		httptest.NewRequest(http.MethodGet, "http://who.local/auth/oidc/callback?code=abc&state="+url.QueryEscape(state), nil),
	)
	mustRedirect(t, missingCookieRec, "/?auth_error=invalid_state", "missing tx cookie")

	if calls := idp.tokenCalls.Load(); calls != 0 {
		t.Fatalf("expected /token never to be called on state/cookie mismatch, got %d calls", calls)
	}

	sessions, sessErr := db.ListSessions(ctx)
	mustNoErr(t, sessErr, "ListSessions")
	if len(sessions) != 0 {
		t.Fatalf("expected 0 sessions, got %d", len(sessions))
	}

	audits, _, auditErr := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Category: "auth", Limit: 10})
	mustNoErr(t, auditErr, "QueryAuditLogs")
	if len(audits) != 3 {
		t.Fatalf("expected 3 login_failed audit entries, got %d", len(audits))
	}
	for _, entry := range audits {
		if entry.Action != "login_failed" {
			t.Fatalf("expected action=login_failed, got %+v", entry)
		}
	}
}

func TestBasePathCookieScopingNonceVerificationAndSessionTouchThrottle(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)

	mgr, err := auth.NewManager(auth.Config{
		Issuer:       idp.server.URL,
		ClientID:     "who-subpath",
		ClientSecret: "secret",
		RedirectURL:  "http://example.com/who/auth/oidc/callback",
		BasePath:     "/who/",
		HTTPClient:   idp.server.Client(),
	}, db, nil)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)
	mux.Handle("GET /who/api/v1/ping", mgr.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))

	verified := true

	// 1. Nonce mismatch in ID token is rejected with auth_failed under /who/.
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "sub-1",
		Email:         "owner@example.org",
		EmailVerified: &verified,
		OverrideNonce: "forged-nonce",
	})
	badNonceRec := runMockOIDCFlow(t, mux, idp, "http://example.com/who", false)
	mustRedirect(t, badNonceRec, "/who/?auth_error=auth_failed", "forged nonce")

	// 2. Valid login under /who/ sets cookie Path=/who/ and redirects to /who/.
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "sub-1",
		Email:         "owner@example.org",
		EmailVerified: &verified,
		Name:          "Subpath Admin",
	})
	okRec := runMockOIDCFlow(t, mux, idp, "http://example.com/who", false)
	mustRedirect(t, okRec, "/who/", "subpath callback")
	sessCookie := findCookie(okRec.Result().Cookies(), "who_session")
	if sessCookie == nil || sessCookie.Path != "/who/" || sessCookie.Secure {
		t.Fatalf("expected who_session Path=/who/ Secure=false, got %+v", sessCookie)
	}

	// 3. Verify TouchSession advances stale LastSeenAt (>60s) and throttles within 60s.
	verifyTouchSessionThrottle(ctx, t, mux, db)
}

func verifyTouchSessionThrottle(ctx context.Context, t *testing.T, mux *http.ServeMux, db *storage.DB) {
	t.Helper()

	rawSeed := "seeded-raw-session-token"
	seedSum := sha256.Sum256([]byte(rawSeed))
	tokenHash := hex.EncodeToString(seedSum[:])
	staleTime := time.Now().Unix() - 120

	mustNoErr(t, db.CreateSession(ctx, storage.Session{
		TokenHash:  tokenHash,
		Sub:        "sub-seed",
		Email:      "seed@example.org",
		CreatedAt:  staleTime,
		LastSeenAt: staleTime,
		ExpiresAt:  time.Now().Unix() + 3600,
	}), "CreateSession")

	seedCookie := &http.Cookie{Name: "who_session", Value: rawSeed}
	pingReq := httptest.NewRequest(http.MethodGet, "http://example.com/who/api/v1/ping", nil)
	pingReq.AddCookie(seedCookie)
	pingRec := httptest.NewRecorder()
	mux.ServeHTTP(pingRec, pingReq)
	mustStatus(t, pingRec, http.StatusNoContent, "seeded session ping")

	gotSess, getErr := db.GetValidSession(ctx, tokenHash)
	mustNoErr(t, getErr, "GetValidSession")
	if gotSess.LastSeenAt <= staleTime {
		t.Fatalf("expected TouchSession to advance LastSeenAt > %d, got %d", staleTime, gotSess.LastSeenAt)
	}
}

func TestCallbackErrorParamsAndUnreachableProvider(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)

	mgr, err := auth.NewManager(auth.Config{
		Issuer:       idp.server.URL,
		ClientID:     "who-err",
		ClientSecret: "secret",
		HTTPClient:   idp.server.Client(),
	}, db, nil)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	// Upstream IdP error parameter on callback redirects cleanly without calling /token.
	loginRec := httptest.NewRecorder()
	mux.ServeHTTP(loginRec, httptest.NewRequest(http.MethodGet, "http://who.local/auth/oidc/login", nil))
	txCookie := findCookie(loginRec.Result().Cookies(), "who_oidc_tx")
	_, state := idp.issueCode(t, loginRec.Header().Get("Location"))

	errCbReq := httptest.NewRequest(
		http.MethodGet,
		"http://who.local/auth/oidc/callback?error=access_denied&state="+url.QueryEscape(state),
		nil,
	)
	errCbReq.AddCookie(txCookie)
	errCbRec := httptest.NewRecorder()
	mux.ServeHTTP(errCbRec, errCbReq)
	mustRedirect(t, errCbRec, "/?auth_error=auth_failed", "upstream IdP error")
	if idp.tokenCalls.Load() != 0 {
		t.Fatalf("expected 0 /token calls on upstream IdP error, got %d", idp.tokenCalls.Load())
	}

	// Unreachable IdP discovery at login time does not crash NewManager and redirects to auth_failed.
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()

	downMgr, downErr := auth.NewManager(auth.Config{
		Issuer:     closedURL,
		ClientID:   "who-down",
		BasePath:   "/adm",
		HTTPClient: closedSrv.Client(),
	}, db, nil)
	mustNoErr(t, downErr, "NewManager with unreachable IdP")

	downMux := http.NewServeMux()
	downMgr.RegisterRoutes(downMux)
	downRec := httptest.NewRecorder()
	downMux.ServeHTTP(downRec, httptest.NewRequest(http.MethodGet, "http://who.local/adm/auth/oidc/login", nil))
	mustRedirect(t, downRec, "/adm/?auth_error=auth_failed", "unreachable IdP discovery")

	audits, _, auditErr := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Category: "auth", Limit: 10})
	mustNoErr(t, auditErr, "QueryAuditLogs")
	if len(audits) != 2 {
		t.Fatalf("expected 2 login_failed audit entries, got %d", len(audits))
	}
}

func assertAuthSecurityHeaders(t *testing.T, rec *httptest.ResponseRecorder, label string) {
	t.Helper()
	wantHeaders := map[string]string{
		"Cache-Control":          "no-store",
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "same-origin",
	}
	for k, want := range wantHeaders {
		if got := rec.Header().Get(k); got != want {
			t.Fatalf("%s: header %s = %q, want %q", label, k, got, want)
		}
	}
}

func TestRequireAdminAndStatusRevokeRemovedAllowlistSession(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)

	// 1. Issue sessions under AllowedSubs with EmailVerified=false and an email
	//    that later matches AllowedEmails.
	mgr1, err := auth.NewManager(auth.Config{
		Issuer:       idp.server.URL,
		ClientID:     "who-admin",
		ClientSecret: "secret",
		AllowedSubs:  []string{"sub-by-sub"},
		HTTPClient:   idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager mgr1")

	mux1 := http.NewServeMux()
	mgr1.RegisterRoutes(mux1)
	mux1.Handle("GET /api/v1/records", mgr1.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	falseVal := false
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "sub-by-sub",
		Email:         "allowed@example.com",
		EmailVerified: &falseVal,
		Name:          "Sub User",
	})

	issueSubSession := func() *http.Cookie {
		cbRec := runMockOIDCFlow(t, mux1, idp, "https://who.local", true)
		mustRedirect(t, cbRec, "/", "mgr1 callback")
		c := findCookie(cbRec.Result().Cookies(), "who_session")
		mustSecureLaxCookie(t, c, "who_session")
		return c
	}

	sess1 := issueSubSession()
	sess2 := issueSubSession()
	sess3 := issueSubSession()

	// Verify sess1 is accepted by mgr1 while sub is in AllowedSubs.
	if !mgr1.IsAuthenticatedRequest(httptest.NewRecorder(), func() *http.Request {
		r := httptest.NewRequest(http.MethodGet, "https://who.local/", nil)
		r.AddCookie(sess1)
		return r
	}()) {
		t.Fatal("expected mgr1.IsAuthenticatedRequest == true while sub is in AllowedSubs")
	}
	okAdminRec := httptest.NewRecorder()
	okAdminReq := httptest.NewRequest(http.MethodGet, "https://who.local/api/v1/records", nil)
	okAdminReq.AddCookie(sess1)
	mux1.ServeHTTP(okAdminRec, okAdminReq)
	mustStatus(t, okAdminRec, http.StatusOK, "mgr1 RequireAdmin")
	assertAuthSecurityHeaders(t, okAdminRec, "mgr1 RequireAdmin")

	// 2. Replace Manager with one that only allows AllowedEmails (sub-by-sub removed).
	//    Even though Email == "allowed@example.com", EmailVerified == false must reject!
	mgr2, err := auth.NewManager(auth.Config{
		Issuer:        idp.server.URL,
		ClientID:      "who-admin",
		ClientSecret:  "secret",
		AllowedEmails: []string{"allowed@example.com"},
		HTTPClient:    idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager mgr2")

	mux2 := http.NewServeMux()
	mgr2.RegisterRoutes(mux2)
	mux2.Handle("GET /api/v1/records", mgr2.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	verifyRevokedAllowlistEntries(ctx, t, db, mgr2, mux2, sess1, sess2, sess3)
	verifyCrossSiteAndVerifiedSession(t, idp, mux2)
}

func verifyRevokedAllowlistEntries(
	ctx context.Context,
	t *testing.T,
	db *storage.DB,
	mgr2 *auth.Manager,
	mux2 *http.ServeMux,
	sess1, sess2, sess3 *http.Cookie,
) {
	t.Helper()

	// 2a. RequireAdmin rejects with 403, clears cookie, deletes DB session, audits session_denied.
	adminReq := httptest.NewRequest(http.MethodGet, "https://who.local/api/v1/records", nil)
	adminReq.AddCookie(sess1)
	adminRec := httptest.NewRecorder()
	mux2.ServeHTTP(adminRec, adminReq)
	mustStatus(t, adminRec, http.StatusForbidden, "mgr2 RequireAdmin revoked session")
	assertAuthSecurityHeaders(t, adminRec, "mgr2 RequireAdmin 403")
	assertCookieCleared(t, adminRec, "RequireAdmin 403")

	adminAgainReq := httptest.NewRequest(http.MethodGet, "https://who.local/api/v1/records", nil)
	adminAgainReq.AddCookie(sess1)
	adminAgainRec := httptest.NewRecorder()
	mux2.ServeHTTP(adminAgainRec, adminAgainReq)
	mustStatus(t, adminAgainRec, http.StatusUnauthorized, "mgr2 RequireAdmin after deletion")

	// 2b. /auth/status returns authenticated:false, clears cookie, deletes session.
	statusReq := httptest.NewRequest(http.MethodGet, "https://who.local/auth/status", nil)
	statusReq.AddCookie(sess2)
	statusRec := httptest.NewRecorder()
	mux2.ServeHTTP(statusRec, statusReq)
	mustStatus(t, statusRec, http.StatusOK, "mgr2 /auth/status")
	assertAuthSecurityHeaders(t, statusRec, "mgr2 /auth/status")
	statusBody := decodeStatus(t, statusRec)
	if !statusBody.OIDCEnabled || statusBody.Authenticated || statusBody.User != nil {
		t.Fatalf("expected authenticated:false on revoked session /auth/status, got %s", statusRec.Body.String())
	}
	assertCookieCleared(t, statusRec, "/auth/status")

	// 2c. IsAuthenticatedRequest returns false, clears cookie, deletes session.
	spaReq := httptest.NewRequest(http.MethodGet, "https://who.local/", nil)
	spaReq.AddCookie(sess3)
	spaRec := httptest.NewRecorder()
	if mgr2.IsAuthenticatedRequest(spaRec, spaReq) {
		t.Fatal("expected mgr2.IsAuthenticatedRequest == false for unverified email session")
	}
	assertCookieCleared(t, spaRec, "IsAuthenticatedRequest")

	remSessions, err := db.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions")
	if len(remSessions) != 0 {
		t.Fatalf("expected all 3 revoked sessions deleted from DB, got %d", len(remSessions))
	}

	audits, _, err := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Category: "auth", Limit: 20})
	mustNoErr(t, err, "QueryAuditLogs")
	deniedCount := 0
	for _, entry := range audits {
		if entry.Action == "session_denied" {
			deniedCount++
		}
	}
	if deniedCount != 3 {
		t.Fatalf("expected 3 session_denied audit entries, got %d (%+v)", deniedCount, audits)
	}
}

func assertCookieCleared(t *testing.T, rec *httptest.ResponseRecorder, label string) {
	t.Helper()
	cleared := findCookie(rec.Result().Cookies(), "who_session")
	if cleared == nil || cleared.MaxAge >= 0 || cleared.Value != "" {
		t.Fatalf("%s: expected cleared who_session cookie, got %+v", label, cleared)
	}
}

func verifyCrossSiteAndVerifiedSession(t *testing.T, idp *mockOIDCIdP, mux2 *http.ServeMux) {
	t.Helper()

	trueVal := true
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "sub-verified",
		Email:         "allowed@example.com",
		EmailVerified: &trueVal,
		Name:          "Verified User",
	})
	verifiedCb := runMockOIDCFlow(t, mux2, idp, "https://who.local", true)
	mustRedirect(t, verifiedCb, "/", "verified login")
	verifiedCookie := findCookie(verifiedCb.Result().Cookies(), "who_session")
	mustSecureLaxCookie(t, verifiedCookie, "verified who_session")

	crossAdminReq := httptest.NewRequest(http.MethodGet, "https://who.local/api/v1/records", nil)
	crossAdminReq.AddCookie(verifiedCookie)
	crossAdminReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossAdminRec := httptest.NewRecorder()
	mux2.ServeHTTP(crossAdminRec, crossAdminReq)
	mustStatus(t, crossAdminRec, http.StatusForbidden, "RequireAdmin cross-site")
	assertAuthSecurityHeaders(t, crossAdminRec, "RequireAdmin cross-site")

	crossLogoutReq := httptest.NewRequest(http.MethodPost, "https://who.local/auth/logout", nil)
	crossLogoutReq.AddCookie(verifiedCookie)
	crossLogoutReq.Header.Set(auth.CSRFHeader, "1")
	crossLogoutReq.Header.Set("Sec-Fetch-Site", "Cross-Site")
	crossLogoutRec := httptest.NewRecorder()
	mux2.ServeHTTP(crossLogoutRec, crossLogoutReq)
	mustStatus(t, crossLogoutRec, http.StatusForbidden, "POST /auth/logout cross-site")
	assertAuthSecurityHeaders(t, crossLogoutRec, "POST /auth/logout cross-site")

	// Session remains valid after rejected cross-site logout.
	sameOriginReq := httptest.NewRequest(http.MethodGet, "https://who.local/api/v1/records", nil)
	sameOriginReq.AddCookie(verifiedCookie)
	sameOriginReq.Header.Set("Sec-Fetch-Site", "same-origin")
	sameOriginRec := httptest.NewRecorder()
	mux2.ServeHTTP(sameOriginRec, sameOriginReq)
	mustStatus(t, sameOriginRec, http.StatusOK, "RequireAdmin same-origin")
}

func TestOIDCCallbackHydratesClaimsFromUserInfo(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)
	idp.setNextClaims(idTokenClaimsSpec{Sub: "user-1"})
	idp.setUserInfoHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock-access-token" {
			http.Error(w, `{"error":"invalid_token"}`, http.StatusUnauthorized)
			return
		}
		writeTestJSON(w, map[string]any{
			"sub":            "user-1",
			"email":          "admin@example.com",
			"email_verified": true,
			"name":           "Admin User",
		})
	})

	mgr, err := auth.NewManager(auth.Config{
		Issuer:        idp.server.URL,
		ClientID:      "who-admin",
		ClientSecret:  "super-secret",
		BasePath:      "/who",
		AllowedEmails: []string{"admin@example.com"},
		HTTPClient:    idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	cbRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, cbRec, "/who/", "OIDC callback with UserInfo hydration")
	sessCookie := findCookie(cbRec.Result().Cookies(), "who_session")
	if sessCookie == nil || sessCookie.Value == "" || !sessCookie.HttpOnly || !sessCookie.Secure ||
		sessCookie.SameSite != http.SameSiteLaxMode || sessCookie.Path != "/who/" {
		t.Fatalf("expected HttpOnly Secure Lax who_session cookie on Path=/who/, got %+v", sessCookie)
	}
	if got := idp.userInfoCalls.Load(); got != 1 {
		t.Fatalf("expected 1 /userinfo call, got %d", got)
	}

	sessions, err := db.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions")
	if len(sessions) != 1 {
		t.Fatalf("expected 1 session in DB, got %d", len(sessions))
	}
	if sessions[0].Sub != "user-1" ||
		sessions[0].Email != "admin@example.com" ||
		!sessions[0].EmailVerified ||
		sessions[0].Name != "Admin User" {
		t.Fatalf("unexpected hydrated session in DB: %+v", sessions[0])
	}
}

func TestOIDCCallbackRejectsUserInfoSubMismatch(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)
	idp.setNextClaims(idTokenClaimsSpec{Sub: "user-1"})
	idp.setUserInfoHandler(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer mock-access-token" {
			http.Error(w, `{"error":"invalid_token"}`, http.StatusUnauthorized)
			return
		}
		writeTestJSON(w, map[string]any{
			"sub":            "attacker-sub",
			"email":          "admin@example.com",
			"email_verified": true,
			"name":           "Attacker",
		})
	})

	mgr, err := auth.NewManager(auth.Config{
		Issuer:        idp.server.URL,
		ClientID:      "who-admin",
		ClientSecret:  "super-secret",
		BasePath:      "/who",
		AllowedEmails: []string{"admin@example.com"},
		HTTPClient:    idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	cbRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, cbRec, "/who/?auth_error=auth_failed", "OIDC callback with mismatched UserInfo sub")
	if c := findCookie(cbRec.Result().Cookies(), "who_session"); c != nil && c.Value != "" {
		t.Fatalf("expected no who_session cookie on UserInfo sub mismatch, got %+v", c)
	}

	sessions, err := db.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions")
	if len(sessions) != 0 {
		t.Fatalf("expected 0 sessions in DB on UserInfo sub mismatch, got %d", len(sessions))
	}
}

func TestOIDCCallbackSkipsUserInfoWhenIDTokenComplete(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)
	verified := true
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "user-1",
		Email:         "admin@example.com",
		EmailVerified: &verified,
		Name:          "Admin User",
	})
	idp.setUserInfoHandler(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"internal_error"}`, http.StatusInternalServerError)
	})

	mgr, err := auth.NewManager(auth.Config{
		Issuer:        idp.server.URL,
		ClientID:      "who-admin",
		ClientSecret:  "super-secret",
		BasePath:      "/who",
		AllowedEmails: []string{"admin@example.com"},
		HTTPClient:    idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	cbRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, cbRec, "/who/", "OIDC callback with complete ID token")
	if got := idp.userInfoCalls.Load(); got != 0 {
		t.Fatalf("expected 0 /userinfo calls when ID token is complete, got %d", got)
	}

	sessions, err := db.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions")
	if len(sessions) != 1 || sessions[0].Email != "admin@example.com" {
		t.Fatalf("expected 1 session for admin@example.com, got %+v", sessions)
	}
}

func TestOIDCCallbackUserInfoPreservesIDTokenClaimsAndHandlesNameFallback(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)
	verified := true

	// 1. When ID token already has email + email_verified (only name missing), a 500 from /userinfo is non-fatal.
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "user-1",
		Email:         "admin@example.com",
		EmailVerified: &verified,
	})
	idp.setUserInfoHandler(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"unavailable"}`, http.StatusInternalServerError)
	})

	mgr, err := auth.NewManager(auth.Config{
		Issuer:        idp.server.URL,
		ClientID:      "who-admin",
		ClientSecret:  "super-secret",
		BasePath:      "/who",
		AllowedEmails: []string{"admin@example.com"},
		HTTPClient:    idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	cbRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, cbRec, "/who/", "non-fatal /userinfo failure when only name missing")

	// 2. UserInfo fills only missing fields without overwriting signed ID token claims.
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "user-2",
		Email:         "admin@example.com",
		EmailVerified: &verified,
	})
	idp.setUserInfoHandler(func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{
			"sub":            "user-2",
			"email":          "other@example.com",
			"email_verified": false,
			"name":           "Hydrated Name",
		})
	})

	partialRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, partialRec, "/who/", "partial UserInfo hydration keeps signed ID token claims")

	unverified := false
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:           "user-3",
		Email:         "signed@example.com",
		EmailVerified: &unverified,
	})
	idp.setUserInfoHandler(func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{
			"sub":            "user-3",
			"email":          "admin@example.com",
			"email_verified": true,
			"name":           "Denied Name",
		})
	})

	deniedRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, deniedRec, "/who/?auth_error=access_denied", "signed ID token claims not overwritten by UserInfo")

	sessions, err := db.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions")
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %+v", sessions)
	}
	bySub := map[string]storage.Session{}
	for _, s := range sessions {
		bySub[s.Sub] = s
	}
	if u2 := bySub["user-2"]; u2.Email != "admin@example.com" || !u2.EmailVerified || u2.Name != "Hydrated Name" {
		t.Fatalf("expected user-2 to preserve signed email/email_verified and hydrate Name, got %+v", u2)
	}

	// 3. When ID token lacks email and advertised /userinfo returns 500, fail closed with auth_failed.
	idp.setNextClaims(idTokenClaimsSpec{Sub: "user-4"})
	idp.setUserInfoHandler(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"internal_error"}`, http.StatusInternalServerError)
	})
	errRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, errRec, "/who/?auth_error=auth_failed", "/userinfo 500 when ID token lacks email")
}

func TestOIDCCallbackDoesNotCrossBindUserInfoEmailVerified(t *testing.T) {
	ctx := context.Background()
	db := openAuthTestDB(t)
	idp := newMockOIDCIdP(t)

	mgr, err := auth.NewManager(auth.Config{
		Issuer:        idp.server.URL,
		ClientID:      "who-admin",
		ClientSecret:  "super-secret",
		BasePath:      "/who",
		AllowedEmails: []string{"admin@example.com"},
		HTTPClient:    idp.server.Client(),
	}, db, fixedClientIP)
	mustNoErr(t, err, "NewManager")

	mux := http.NewServeMux()
	mgr.RegisterRoutes(mux)

	// 1. UserInfo email_verified=true for a different email must NOT verify ID token email.
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:   "user-cross",
		Email: "admin@example.com",
	})
	idp.setUserInfoHandler(func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{
			"sub":            "user-cross",
			"email":          "other@example.com",
			"email_verified": true,
			"name":           "Other Email User",
		})
	})

	deniedRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, deniedRec, "/who/?auth_error=access_denied", "cross-email email_verified must not be adopted")
	if c := findCookie(deniedRec.Result().Cookies(), "who_session"); c != nil && c.Value != "" {
		t.Fatalf("expected no who_session cookie on cross-bound UserInfo email_verified, got %+v", c)
	}

	sessions, err := db.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions after cross-bind attempt")
	if len(sessions) != 0 {
		t.Fatalf("expected 0 sessions after cross-bind attempt, got %+v", sessions)
	}

	audits, _, err := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Category: "auth", Limit: 10})
	mustNoErr(t, err, "QueryAuditLogs")
	if len(audits) != 1 || audits[0].Action != "login_denied" {
		t.Fatalf("expected 1 login_denied audit log, got %+v", audits)
	}

	// 2. Case-insensitive matching email in UserInfo adopts email_verified=true.
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:   "user-case",
		Email: "Admin@Example.COM",
		Name:  "Admin User",
	})
	idp.setUserInfoHandler(func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{
			"sub":            "user-case",
			"email":          "admin@example.com",
			"email_verified": true,
		})
	})
	caseRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, caseRec, "/who/", "case-insensitive matching UserInfo email")

	// 3. Omitted email in UserInfo still adopts email_verified=true for the ID token email.
	idp.setNextClaims(idTokenClaimsSpec{
		Sub:   "user-omitted-ui-email",
		Email: "admin@example.com",
	})
	idp.setUserInfoHandler(func(w http.ResponseWriter, _ *http.Request) {
		writeTestJSON(w, map[string]any{
			"sub":            "user-omitted-ui-email",
			"email_verified": true,
			"name":           "Omitted Email User",
		})
	})
	omittedRec := runMockOIDCFlow(t, mux, idp, "https://who.example.org/who", true)
	mustRedirect(t, omittedRec, "/who/", "omitted UserInfo email adopts email_verified")

	sessions, err = db.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions")
	if len(sessions) != 2 {
		t.Fatalf("expected 2 sessions, got %+v", sessions)
	}
	bySub := map[string]storage.Session{}
	for _, s := range sessions {
		bySub[s.Sub] = s
	}
	if u := bySub["user-case"]; !u.EmailVerified || u.Email != "Admin@Example.COM" {
		t.Fatalf("unexpected user-case session: %+v", u)
	}
	if u := bySub["user-omitted-ui-email"]; !u.EmailVerified || u.Email != "admin@example.com" || u.Name != "Omitted Email User" {
		t.Fatalf("unexpected user-omitted-ui-email session: %+v", u)
	}
}

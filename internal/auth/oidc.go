// Package auth implements OIDC PKCE login, SQLite-backed admin sessions, and CSRF middleware.
package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/tracyhatemice/who/internal/storage"
	"golang.org/x/oauth2"
)

// CSRFHeader is the custom request header required on mutating authenticated requests.
const CSRFHeader = "X-Who-CSRF"

const (
	txCookieName            = "who_oidc_tx"
	sessionCookieName       = "who_session"
	txMaxAgeSeconds         = 10 * 60
	txClockSkewSeconds      = 60
	sessionMaxAgeSeconds    = 30 * 24 * 60 * 60
	sessionTouchIntervalSec = 60
	discoveryTimeout        = 10 * time.Second
	tokenExchangeTimeout    = 15 * time.Second
	aesKeyBytes             = 32
	randomTokenBytes        = 32
	maxTrackedTouches       = 1024
)

type actorContextKey struct{}

// Config configures OIDC discovery, client credentials, callback routing, and allowlists.
type Config struct {
	Issuer        string
	ClientID      string
	ClientSecret  string
	RedirectURL   string
	BasePath      string
	AllowedEmails []string
	AllowedSubs   []string
	HTTPClient    *http.Client
}

// Actor represents the authenticated administrator attached to an HTTP request context.
type Actor struct {
	Sub         string
	Email       string
	Name        string
	SessionHash string
}

// ActorFromContext extracts the authenticated Actor from ctx, if present.
func ActorFromContext(ctx context.Context) (Actor, bool) {
	actor, ok := ctx.Value(actorContextKey{}).(Actor)
	return actor, ok
}

type oidcTransaction struct {
	State     string `json:"state"`
	Nonce     string `json:"nonce"`
	Verifier  string `json:"verifier"`
	CreatedAt int64  `json:"created_at"`
}

type idTokenClaims struct {
	Email         string `json:"email"`
	EmailVerified *bool  `json:"email_verified"`
	Name          string `json:"name"`
}

type statusUser struct {
	Sub   string `json:"sub"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

type statusResponse struct {
	OIDCEnabled   bool        `json:"oidcEnabled"`
	Authenticated bool        `json:"authenticated"`
	User          *statusUser `json:"user"`
}

// Manager coordinates OIDC PKCE authentication, encrypted state cookies, and admin sessions.
type Manager struct {
	cfg           Config
	db            *storage.DB
	clientIPFn    func(*http.Request) string
	gcm           cipher.AEAD
	basePath      string
	cookiePath    string
	enabled       bool
	allowedEmails map[string]struct{}
	allowedSubs   map[string]struct{}

	providerMu sync.RWMutex
	provider   *oidc.Provider
	verifier   *oidc.IDTokenVerifier

	touchMu   sync.Mutex
	lastTouch map[string]int64
}

// NewManager constructs a new OIDC auth Manager with an ephemeral AES-256-GCM cookie key.
//
//nolint:gocritic // hugeParam: value Config matches package API contract.
func NewManager(cfg Config, db *storage.DB, clientIPFn func(*http.Request) string) (*Manager, error) {
	var key [aesKeyBytes]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, fmt.Errorf("auth: generate cookie key: %w", err)
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, fmt.Errorf("auth: create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("auth: create gcm: %w", err)
	}

	cfg.Issuer = strings.TrimSpace(cfg.Issuer)
	cfg.ClientID = strings.TrimSpace(cfg.ClientID)
	cfg.RedirectURL = strings.TrimSpace(cfg.RedirectURL)

	basePath := normalizeBasePath(cfg.BasePath)
	cookiePath := basePath + "/"

	allowedEmails := make(map[string]struct{}, len(cfg.AllowedEmails))
	for _, raw := range cfg.AllowedEmails {
		if clean := strings.ToLower(strings.TrimSpace(raw)); clean != "" {
			allowedEmails[clean] = struct{}{}
		}
	}

	allowedSubs := make(map[string]struct{}, len(cfg.AllowedSubs))
	for _, raw := range cfg.AllowedSubs {
		if clean := strings.TrimSpace(raw); clean != "" {
			allowedSubs[clean] = struct{}{}
		}
	}

	enabled := cfg.Issuer != "" && cfg.ClientID != ""
	if enabled && len(allowedEmails) == 0 && len(allowedSubs) == 0 {
		log.Printf(
			"AUTH: warning: OIDC enabled without allowed_emails or allowed_subs; any account permitted by %s will be accepted",
			cfg.Issuer,
		)
	}

	if clientIPFn == nil {
		clientIPFn = defaultClientIP
	}

	return &Manager{
		cfg:           cfg,
		db:            db,
		clientIPFn:    clientIPFn,
		gcm:           gcm,
		basePath:      basePath,
		cookiePath:    cookiePath,
		enabled:       enabled,
		allowedEmails: allowedEmails,
		allowedSubs:   allowedSubs,
		lastTouch:     make(map[string]int64),
	}, nil
}

// Enabled reports whether OIDC authentication is configured.
func (m *Manager) Enabled() bool {
	return m != nil && m.enabled
}

// RegisterRoutes mounts /auth/status, /auth/oidc/login, /auth/oidc/callback, and /auth/logout under basePath.
func (m *Manager) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+m.basePath+"/auth/status", m.handleStatus)
	mux.HandleFunc("GET "+m.basePath+"/auth/oidc/login", m.handleLogin)
	mux.HandleFunc("GET "+m.basePath+"/auth/oidc/callback", m.handleCallback)
	mux.HandleFunc("POST "+m.basePath+"/auth/logout", m.handleLogout)
}

type sessionAuthResult int

const (
	sessionAuthOK sessionAuthResult = iota
	sessionAuthMissing
	sessionAuthDenied
)

// IsAuthenticatedRequest validates that OIDC is enabled and r carries an active,
// allowlist-permitted session cookie. Disallowed sessions are revoked, cleared
// via cookie, and audited as session_denied.
func (m *Manager) IsAuthenticatedRequest(w http.ResponseWriter, r *http.Request) bool {
	if !m.Enabled() {
		return false
	}
	sess, res := m.checkRequestSession(w, r)
	if res != sessionAuthOK {
		return false
	}
	m.maybeTouchSession(r.Context(), sess.TokenHash, sess.LastSeenAt)
	return true
}

// RequireAdmin enforces OIDC enablement, same-site fetch checks, a valid
// allowlist-permitted session cookie, and X-Who-CSRF: 1 on mutating requests.
func (m *Manager) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)
		if !m.Enabled() {
			writeJSONError(w, http.StatusServiceUnavailable, "oidc authentication is not configured")
			return
		}
		if isCrossSiteFetch(r) {
			writeJSONError(w, http.StatusForbidden, "cross-site request rejected")
			return
		}

		sess, res := m.checkRequestSession(w, r)
		switch res {
		case sessionAuthMissing:
			writeJSONError(w, http.StatusUnauthorized, "authentication required")
			return
		case sessionAuthDenied:
			writeJSONError(w, http.StatusForbidden, "account is not permitted by allowlist")
			return
		}

		if isMutatingMethod(r.Method) && r.Header.Get(CSRFHeader) != "1" {
			writeJSONError(w, http.StatusForbidden, "missing or invalid CSRF header")
			return
		}

		m.maybeTouchSession(r.Context(), sess.TokenHash, sess.LastSeenAt)

		actor := Actor{
			Sub:         sess.Sub,
			Email:       sess.Email,
			Name:        sess.Name,
			SessionHash: sess.TokenHash,
		}
		ctx := context.WithValue(r.Context(), actorContextKey{}, actor)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (m *Manager) handleStatus(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if !m.Enabled() {
		writeJSON(w, http.StatusOK, statusResponse{
			OIDCEnabled:   false,
			Authenticated: false,
			User:          nil,
		})
		return
	}

	sess, res := m.checkRequestSession(w, r)
	if res != sessionAuthOK {
		writeJSON(w, http.StatusOK, statusResponse{
			OIDCEnabled:   true,
			Authenticated: false,
			User:          nil,
		})
		return
	}

	m.maybeTouchSession(r.Context(), sess.TokenHash, sess.LastSeenAt)
	writeJSON(w, http.StatusOK, statusResponse{
		OIDCEnabled:   true,
		Authenticated: true,
		User: &statusUser{
			Sub:   sess.Sub,
			Email: sess.Email,
			Name:  sess.Name,
		},
	})
}

func (m *Manager) handleLogin(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if !m.Enabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "oidc authentication is not configured")
		return
	}

	provider, _, err := m.getProvider(r.Context())
	if err != nil {
		log.Printf("AUTH: OIDC provider discovery failed: %v", err)
		m.recordAudit(r, "", "", "login_failed", "OIDC login failed: provider discovery error")
		http.Redirect(w, r, m.errorRedirectURL("auth_failed"), http.StatusFound)
		return
	}

	state, err := randomBase64URL(randomTokenBytes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to generate login state")
		return
	}
	nonce, err := randomBase64URL(randomTokenBytes)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to generate login nonce")
		return
	}
	verifier := oauth2.GenerateVerifier()

	sealed, err := m.sealTransaction(oidcTransaction{
		State:     state,
		Nonce:     nonce,
		Verifier:  verifier,
		CreatedAt: time.Now().Unix(),
	})
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "failed to encode login transaction")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     txCookieName,
		Value:    sealed,
		Path:     m.cookiePath,
		MaxAge:   txMaxAgeSeconds,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
	})

	oauthCfg := m.oauth2Config(provider, r)
	authURL := oauthCfg.AuthCodeURL(
		state,
		oauth2.S256ChallengeOption(verifier),
		oidc.Nonce(nonce),
	)
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (m *Manager) handleCallback(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if !m.Enabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "oidc authentication is not configured")
		return
	}

	tx, err := m.validateCallbackTx(r)
	m.clearCookie(w, r, txCookieName)
	if err != nil {
		m.recordAudit(r, "", "", "login_failed", "OIDC callback rejected: "+err.Error())
		http.Redirect(w, r, m.errorRedirectURL("invalid_state"), http.StatusFound)
		return
	}

	if idpErr := r.URL.Query().Get("error"); idpErr != "" {
		m.recordAudit(r, "", "", "login_failed", "OIDC provider returned error")
		http.Redirect(w, r, m.errorRedirectURL("auth_failed"), http.StatusFound)
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		m.recordAudit(r, "", "", "login_failed", "OIDC callback missing authorization code")
		http.Redirect(w, r, m.errorRedirectURL("auth_failed"), http.StatusFound)
		return
	}

	idToken, claims, err := m.exchangeAndVerify(r, code, tx)
	if err != nil {
		log.Printf("AUTH: OIDC callback verification failed: %v", err)
		m.recordAudit(r, "", "", "login_failed", "OIDC token exchange or verification failed")
		http.Redirect(w, r, m.errorRedirectURL("auth_failed"), http.StatusFound)
		return
	}

	if !m.isAllowed(idToken.Subject, claims.Email, claims.EmailVerified) {
		m.recordAudit(
			r,
			idToken.Subject,
			claims.Email,
			"login_denied",
			"OIDC login denied: account not permitted by allowlist or email unverified",
		)
		http.Redirect(w, r, m.errorRedirectURL("access_denied"), http.StatusFound)
		return
	}

	if err := m.establishSession(w, r, idToken.Subject, claims); err != nil {
		log.Printf("AUTH: failed to persist session: %v", err)
		m.recordAudit(r, idToken.Subject, claims.Email, "login_failed", "OIDC session creation failed")
		http.Redirect(w, r, m.errorRedirectURL("auth_failed"), http.StatusFound)
		return
	}

	m.recordAudit(r, idToken.Subject, claims.Email, "login", "Signed in via OIDC")
	http.Redirect(w, r, m.cookiePath, http.StatusFound)
}

func (m *Manager) handleLogout(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if !m.Enabled() {
		writeJSONError(w, http.StatusServiceUnavailable, "oidc authentication is not configured")
		return
	}
	if isCrossSiteFetch(r) {
		writeJSONError(w, http.StatusForbidden, "cross-site request rejected")
		return
	}
	if r.Header.Get(CSRFHeader) != "1" {
		writeJSONError(w, http.StatusForbidden, "missing or invalid CSRF header")
		return
	}

	if cookie, err := r.Cookie(sessionCookieName); err == nil && cookie.Value != "" && m.db != nil {
		tokenHash := sha256Hex(cookie.Value)
		sess, sessErr := m.db.GetValidSession(r.Context(), tokenHash)
		_ = m.db.DeleteSession(r.Context(), tokenHash)
		m.forgetTouch(tokenHash)
		if sessErr == nil {
			m.recordAudit(r, sess.Sub, sess.Email, "logout", "Signed out")
		}
	}

	m.clearCookie(w, r, sessionCookieName)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (m *Manager) getProvider(ctx context.Context) (*oidc.Provider, *oidc.IDTokenVerifier, error) {
	m.providerMu.RLock()
	p, v := m.provider, m.verifier
	m.providerMu.RUnlock()
	if p != nil && v != nil {
		return p, v, nil
	}

	m.providerMu.Lock()
	defer m.providerMu.Unlock()
	if m.provider != nil && m.verifier != nil {
		return m.provider, m.verifier, nil
	}

	initCtx, cancel := context.WithTimeout(ctx, discoveryTimeout)
	defer cancel()
	initCtx = m.withHTTPClient(initCtx)

	provider, err := oidc.NewProvider(initCtx, m.cfg.Issuer)
	if err != nil {
		return nil, nil, fmt.Errorf("oidc discovery: %w", err)
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: m.cfg.ClientID})

	m.provider = provider
	m.verifier = verifier
	return provider, verifier, nil
}

func (m *Manager) withHTTPClient(ctx context.Context) context.Context {
	if m.cfg.HTTPClient != nil {
		return oidc.ClientContext(ctx, m.cfg.HTTPClient)
	}
	return ctx
}

func (m *Manager) oauth2Config(provider *oidc.Provider, r *http.Request) oauth2.Config {
	return oauth2.Config{
		ClientID:     m.cfg.ClientID,
		ClientSecret: m.cfg.ClientSecret,
		RedirectURL:  m.callbackRedirectURL(r),
		Endpoint:     provider.Endpoint(),
		Scopes:       []string{oidc.ScopeOpenID, oidc.ScopeProfile, oidc.ScopeEmail},
	}
}

func (m *Manager) callbackRedirectURL(r *http.Request) string {
	if m.cfg.RedirectURL != "" {
		return m.cfg.RedirectURL
	}
	scheme := "http"
	if isSecureRequest(r) {
		scheme = "https"
	}
	return scheme + "://" + r.Host + m.basePath + "/auth/oidc/callback"
}

func (m *Manager) errorRedirectURL(code string) string {
	return m.cookiePath + "?auth_error=" + code
}

func (m *Manager) validateCallbackTx(r *http.Request) (oidcTransaction, error) {
	cookie, err := r.Cookie(txCookieName)
	if err != nil || cookie.Value == "" {
		return oidcTransaction{}, errors.New("missing OIDC transaction cookie")
	}

	tx, err := m.openTransaction(cookie.Value)
	if err != nil {
		return oidcTransaction{}, errors.New("invalid OIDC transaction cookie")
	}

	now := time.Now().Unix()
	if now-tx.CreatedAt > txMaxAgeSeconds || tx.CreatedAt-now > txClockSkewSeconds {
		return oidcTransaction{}, errors.New("expired OIDC transaction cookie")
	}

	queryState := r.URL.Query().Get("state")
	if queryState == "" || tx.State == "" || subtle.ConstantTimeCompare([]byte(queryState), []byte(tx.State)) != 1 {
		return oidcTransaction{}, errors.New("state parameter mismatch")
	}
	return tx, nil
}

func (m *Manager) exchangeAndVerify(
	r *http.Request,
	code string,
	tx oidcTransaction,
) (*oidc.IDToken, idTokenClaims, error) {
	provider, verifier, err := m.getProvider(r.Context())
	if err != nil {
		return nil, idTokenClaims{}, err
	}

	exchangeCtx, cancel := context.WithTimeout(r.Context(), tokenExchangeTimeout)
	defer cancel()
	exchangeCtx = m.withHTTPClient(exchangeCtx)

	oauthCfg := m.oauth2Config(provider, r)
	token, err := oauthCfg.Exchange(exchangeCtx, code, oauth2.VerifierOption(tx.Verifier))
	if err != nil {
		return nil, idTokenClaims{}, fmt.Errorf("code exchange: %w", err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, idTokenClaims{}, errors.New("token response missing id_token")
	}

	idToken, err := verifier.Verify(exchangeCtx, rawIDToken)
	if err != nil {
		return nil, idTokenClaims{}, fmt.Errorf("verify id_token: %w", err)
	}

	if tx.Nonce == "" || subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(tx.Nonce)) != 1 {
		return nil, idTokenClaims{}, errors.New("id_token nonce mismatch")
	}
	if idToken.Subject == "" {
		return nil, idTokenClaims{}, errors.New("id_token subject empty")
	}

	var claims idTokenClaims
	if err := idToken.Claims(&claims); err != nil {
		return nil, idTokenClaims{}, fmt.Errorf("decode id_token claims: %w", err)
	}
	if claims.Email == "" || claims.EmailVerified == nil || claims.Name == "" {
		if hydrateErr := hydrateClaimsFromUserInfo(exchangeCtx, provider, token, idToken.Subject, &claims); hydrateErr != nil {
			return nil, idTokenClaims{}, hydrateErr
		}
	}
	return idToken, claims, nil
}

func hydrateClaimsFromUserInfo(
	ctx context.Context,
	provider *oidc.Provider,
	token *oauth2.Token,
	expectedSub string,
	claims *idTokenClaims,
) error {
	if provider.UserInfoEndpoint() == "" {
		return nil
	}
	ui, err := provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
	if err != nil {
		if claims.Email != "" && claims.EmailVerified != nil {
			log.Printf("AUTH: OIDC userinfo request failed; continuing with ID token claims: %v", err)
			return nil
		}
		return fmt.Errorf("fetch userinfo: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(ui.Subject), []byte(expectedSub)) != 1 {
		return errors.New("userinfo subject mismatch")
	}

	var uiClaims idTokenClaims
	if claimErr := ui.Claims(&uiClaims); claimErr != nil {
		return fmt.Errorf("decode userinfo claims: %w", claimErr)
	}
	if claims.Email == "" {
		claims.Email = uiClaims.Email
	}
	if claims.EmailVerified == nil &&
		(claims.Email == "" || uiClaims.Email == "" || strings.EqualFold(claims.Email, uiClaims.Email)) {
		claims.EmailVerified = uiClaims.EmailVerified
	}
	if claims.Name == "" {
		claims.Name = uiClaims.Name
	}
	return nil
}

func (m *Manager) isAllowed(sub, email string, emailVerified *bool) bool {
	return m.isIdentityAllowed(sub, email, emailVerified != nil && *emailVerified)
}

func (m *Manager) isSessionAllowed(sess *storage.Session) bool {
	if sess == nil {
		return false
	}
	return m.isIdentityAllowed(sess.Sub, sess.Email, sess.EmailVerified)
}

func (m *Manager) isIdentityAllowed(sub, email string, emailVerified bool) bool {
	if len(m.allowedEmails) == 0 && len(m.allowedSubs) == 0 {
		return true
	}
	if _, ok := m.allowedSubs[sub]; ok {
		return true
	}
	if emailVerified {
		cleanEmail := strings.ToLower(strings.TrimSpace(email))
		if _, ok := m.allowedEmails[cleanEmail]; ok {
			return true
		}
	}
	return false
}

func (m *Manager) establishSession(
	w http.ResponseWriter,
	r *http.Request,
	sub string,
	claims idTokenClaims,
) error {
	if m.db == nil {
		return errors.New("database is nil")
	}
	rawToken, tokenHash, err := generateSessionToken()
	if err != nil {
		return err
	}

	now := time.Now().Unix()
	expiresAt := now + sessionMaxAgeSeconds

	if err := m.db.CreateSession(r.Context(), storage.Session{
		TokenHash:     tokenHash,
		Sub:           sub,
		Email:         claims.Email,
		EmailVerified: claims.EmailVerified != nil && *claims.EmailVerified,
		Name:          claims.Name,
		IP:            m.clientIPFn(r),
		UserAgent:     r.UserAgent(),
		CreatedAt:     now,
		LastSeenAt:    now,
		ExpiresAt:     expiresAt,
	}); err != nil {
		return err
	}

	m.recordTouch(tokenHash, now)

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawToken,
		Path:     m.cookiePath,
		MaxAge:   sessionMaxAgeSeconds,
		Expires:  time.Unix(expiresAt, 0).UTC(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
	})
	return nil
}

func (m *Manager) checkRequestSession(w http.ResponseWriter, r *http.Request) (storage.Session, sessionAuthResult) {
	sess, ok := m.lookupRequestSession(r)
	if !ok {
		return storage.Session{}, sessionAuthMissing
	}
	if !m.isSessionAllowed(&sess) {
		m.revokeDisallowedSession(w, r, &sess)
		return storage.Session{}, sessionAuthDenied
	}
	return sess, sessionAuthOK
}

func (m *Manager) revokeDisallowedSession(w http.ResponseWriter, r *http.Request, sess *storage.Session) {
	if m.db != nil {
		_ = m.db.DeleteSession(r.Context(), sess.TokenHash)
	}
	m.forgetTouch(sess.TokenHash)
	if w != nil {
		m.clearCookie(w, r, sessionCookieName)
	}
	m.recordAudit(
		r,
		sess.Sub,
		sess.Email,
		"session_denied",
		"Session revoked: account no longer permitted by allowlist or email unverified",
	)
}

func (m *Manager) lookupRequestSession(r *http.Request) (storage.Session, bool) {
	if m.db == nil {
		return storage.Session{}, false
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil || cookie.Value == "" {
		return storage.Session{}, false
	}
	tokenHash := sha256Hex(cookie.Value)
	sess, err := m.db.GetValidSession(r.Context(), tokenHash)
	if err != nil {
		return storage.Session{}, false
	}
	return sess, true
}

func (m *Manager) maybeTouchSession(ctx context.Context, tokenHash string, lastSeenAt int64) {
	if m.db == nil {
		return
	}
	now := time.Now().Unix()

	m.touchMu.Lock()
	last, ok := m.lastTouch[tokenHash]
	if !ok {
		last = lastSeenAt
	}
	if now-last < sessionTouchIntervalSec {
		m.touchMu.Unlock()
		return
	}
	if len(m.lastTouch) >= maxTrackedTouches {
		clear(m.lastTouch)
	}
	m.lastTouch[tokenHash] = now
	m.touchMu.Unlock()

	_ = m.db.TouchSession(ctx, tokenHash)
}

func (m *Manager) recordTouch(tokenHash string, ts int64) {
	m.touchMu.Lock()
	defer m.touchMu.Unlock()
	if len(m.lastTouch) >= maxTrackedTouches {
		clear(m.lastTouch)
	}
	m.lastTouch[tokenHash] = ts
}

func (m *Manager) forgetTouch(tokenHash string) {
	m.touchMu.Lock()
	defer m.touchMu.Unlock()
	delete(m.lastTouch, tokenHash)
}

func (m *Manager) recordAudit(r *http.Request, sub, email, action, summary string) {
	if m.db == nil {
		return
	}
	if err := m.db.InsertAuditLog(r.Context(), storage.AuditLogEntry{
		ActorSub:   sub,
		ActorEmail: email,
		Category:   "auth",
		Action:     action,
		Summary:    summary,
		IP:         m.clientIPFn(r),
		UserAgent:  r.UserAgent(),
	}); err != nil {
		log.Printf("AUTH: failed to record audit log (%s): %v", action, err)
	}
}

func (m *Manager) clearCookie(w http.ResponseWriter, r *http.Request, name string) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    "",
		Path:     m.cookiePath,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isSecureRequest(r),
	})
}

func (m *Manager) sealTransaction(tx oidcTransaction) (string, error) {
	plaintext, err := json.Marshal(tx)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, m.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := m.gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func (m *Manager) openTransaction(encoded string) (oidcTransaction, error) {
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return oidcTransaction{}, err
	}
	nonceSize := m.gcm.NonceSize()
	if len(raw) < nonceSize {
		return oidcTransaction{}, errors.New("ciphertext too short")
	}
	plaintext, err := m.gcm.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return oidcTransaction{}, err
	}
	var tx oidcTransaction
	if err := json.Unmarshal(plaintext, &tx); err != nil {
		return oidcTransaction{}, err
	}
	return tx, nil
}

func normalizeBasePath(raw string) string {
	trimmed := strings.Trim(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return ""
	}
	return "/" + trimmed
}

func isSecureRequest(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func isCrossSiteFetch(r *http.Request) bool {
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site")
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch:
		return true
	default:
		return false
	}
}

func randomBase64URL(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func generateSessionToken() (rawToken, tokenHash string, err error) {
	buf := make([]byte, randomTokenBytes)
	if _, err = rand.Read(buf); err != nil {
		return "", "", err
	}
	rawToken = hex.EncodeToString(buf)
	tokenHash = sha256Hex(rawToken)
	return rawToken, tokenHash, nil
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func defaultClientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		log.Printf("AUTH: failed to marshal JSON response: %v", err)
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

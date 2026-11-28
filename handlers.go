package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tracyhatemice/who/ddns"
	"github.com/tracyhatemice/who/internal/auth"
	"github.com/tracyhatemice/who/internal/storage"
	"github.com/tracyhatemice/who/webhook"
)

// Server holds the application dependencies and runtime configuration snapshot.
type Server struct {
	db           *storage.DB
	store        *Store
	accessLog    *AccessLogger
	auth         *auth.Manager
	cfgMu        sync.RWMutex
	ddns         *ddns.Dispatcher
	ddnsEndpoint string
	webhook      *webhook.Dispatcher
	verbose      bool
	configPath   string
	configMu     sync.Mutex // protects config file writes
	whoNames     map[string]bool
	aliases      map[string][]string
	tokenHashes  map[string]string
	config       *Config
	touch        []TouchEntry
	touchMu      sync.Mutex // protects touch file writes
}

// WrapPublic wraps a public HTTP endpoint handler with sanitized verbose stdout
// logging (when enabled) and non-blocking AccessLogger recording.
func (s *Server) WrapPublic(kind string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rc := &responseCapture{ResponseWriter: w}
		next(rc, r)

		statusCode := rc.statusCode
		if statusCode == 0 {
			statusCode = http.StatusOK
		}

		cleanPath := sanitizeLogPath(r.URL.Path)
		clientIP := getClientIP(r)

		if s.verbose {
			responseText := strings.TrimSpace(string(rc.body))
			log.Printf("HTTP: %s - - [%s] \"%s %s %s\" - - [ClientIP:%s] [Response:%s]",
				r.RemoteAddr,
				time.Now().Format("02/Jan/2006:15:04:05 -0700"),
				r.Method, cleanPath, r.Proto,
				clientIP, responseText)
		}

		var resultIP string
		if statusCode >= http.StatusOK && statusCode < http.StatusMultipleChoices && kind != "whoami_headers" {
			if rc.resultIP != "" {
				resultIP = rc.resultIP
			} else {
				resultIP = strings.Join(strings.Fields(string(rc.body)), ",")
			}
		}

		s.accessLog.Record(storage.AccessLogEntry{
			Kind:       kind,
			Method:     r.Method,
			Path:       cleanPath,
			IAM:        r.PathValue("name"),
			ClientIP:   clientIP,
			ResultIP:   resultIP,
			StatusCode: statusCode,
			Changed:    rc.changed,
			DurationUs: time.Since(start).Microseconds(),
			UserAgent:  r.UserAgent(),
			CreatedAt:  time.Now().UnixMilli(),
		})
	}
}

func (s *Server) whoamiHandler(w http.ResponseWriter, r *http.Request) {
	if ip := getClientIP(r); ip != "" {
		if rc, ok := w.(*responseCapture); ok {
			rc.resultIP = ip
		}
		_, _ = fmt.Fprintln(w, ip)
	}
}

func (s *Server) whoamiHeadersHandler(w http.ResponseWriter, r *http.Request) {
	names := make([]string, 0, len(r.Header))
	for name := range r.Header {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		for _, value := range r.Header[name] {
			if value != "" {
				_, _ = fmt.Fprintf(w, "%s: %s\n", name, value)
			}
		}
	}
}

func (s *Server) iamHandler(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	isAlias, isPersisted, expectedHash := s.lookupIamConfig(name)
	if isAlias {
		http.Error(w, "cannot update alias", http.StatusBadRequest)
		return
	}
	if !verifyIamToken(expectedHash, extractIamToken(r)) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	ip, clientIP := resolveTargetIP(r)
	if ip == "" {
		http.Error(w, "valid IP required", http.StatusBadRequest)
		return
	}

	oldIP, lastUpdate, changed := s.store.SetWithPrev(name, ip)
	if rc, ok := w.(*responseCapture); ok {
		rc.changed = changed
		rc.resultIP = ip
	}

	if changed && name != "" {
		historyID := s.persistIamChange(context.WithoutCancel(r.Context()), name, oldIP, ip, clientIP, lastUpdate, isPersisted)
		s.dispatchSideEffects(historyID, name, ip) //nolint:contextcheck // side-effect goroutines outlive the HTTP request.
	}

	_, _ = fmt.Fprintln(w, ip)
}

func (s *Server) persistIamChange(
	ctx context.Context,
	name, oldIP, newIP, clientIP string,
	lastUpdate int64,
	isPersisted bool,
) int64 {
	if s.db == nil {
		if isPersisted && s.configPath != "" && s.config != nil {
			go s.saveWhoIP(name, newIP)
		}
		return 0
	}

	if isPersisted {
		s.persistWhoIP(ctx, name)
	}

	historyID, err := s.db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       name,
		OldIP:     oldIP,
		NewIP:     newIP,
		Source:    "iam",
		ClientIP:  clientIP,
		CreatedAt: lastUpdate,
	})
	if err != nil {
		log.Printf("WHO: failed to record IP history for %s: %v", name, err)
	}
	return historyID
}

func (s *Server) persistWhoIP(ctx context.Context, name string) {
	s.configMu.Lock()
	defer s.configMu.Unlock()

	if s.store == nil {
		return
	}
	curIP, curTS, ok := s.store.GetRecord(name)
	if !ok || curIP == "" {
		return
	}
	if err := s.db.UpdateWhoIP(ctx, name, curIP, curTS); err != nil && !errors.Is(err, storage.ErrNotFound) {
		log.Printf("WHO: failed to update persisted IP for %s: %v", name, err)
	}
}

// saveWhoIP updates the IP and last-change timestamp for a who entry
// in the config file.
func (s *Server) saveWhoIP(name, ip string) {
	s.configMu.Lock()
	defer s.configMu.Unlock()

	_, lastUpdate, _ := s.store.GetRecord(name)
	for i, entry := range s.config.Who {
		if entry.IAM == name {
			s.config.Who[i].IP = ip
			s.config.Who[i].LastUpdate = lastUpdate
			break
		}
	}

	if err := SaveConfig(s.configPath, s.config); err != nil {
		log.Printf("WHO: failed to save config for %s: %v", name, err)
	} else {
		log.Printf("WHO: saved %s -> %s to config", name, ip)
	}
}

func (s *Server) whoisHandler(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")

	// Check if this is an alias
	if aliasedNames, isAlias := s.aliasMembers(name); isAlias {
		var ips []string
		for _, aliasedName := range aliasedNames {
			if ip, ok := s.store.Get(aliasedName); ok {
				ips = append(ips, ip)
			}
		}
		if len(ips) == 0 {
			http.NotFound(w, r)
			return
		}
		if rc, ok := w.(*responseCapture); ok {
			rc.resultIP = strings.Join(ips, ",")
		}
		for _, ip := range ips {
			_, _ = fmt.Fprintln(w, ip)
		}
		return
	}

	// Regular name lookup
	ip, ok := s.store.Get(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if rc, rcOK := w.(*responseCapture); rcOK {
		rc.resultIP = ip
	}
	_, _ = fmt.Fprintln(w, ip)
}

// withLogging wraps a handler with verbose logging if enabled.
func (s *Server) withLogging(next http.HandlerFunc) http.HandlerFunc {
	if !s.verbose {
		return next
	}

	return func(w http.ResponseWriter, r *http.Request) {
		rc := &responseCapture{ResponseWriter: w}
		next(rc, r)
		clientIP := getClientIP(r)
		cleanPath := sanitizeLogPath(r.URL.Path)
		responseIP := strings.TrimSpace(string(rc.body))
		log.Printf("HTTP: %s - - [%s] \"%s %s %s\" - - [ClientIP:%s] [Response:%s]",
			r.RemoteAddr,
			time.Now().Format("02/Jan/2006:15:04:05 -0700"),
			r.Method, cleanPath, r.Proto,
			clientIP, responseIP)
	}
}

// getClientIP extracts the client IP from the request.
// Priority: X-Forwarded-For (last) > X-Real-IP > RemoteAddr.
func getClientIP(r *http.Request) string {
	// Check X-Forwarded-For (use last IP - closest to server)
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		ips := strings.Split(xff, ",")
		if len(ips) > 0 {
			ip := strings.TrimSpace(ips[len(ips)-1])
			if netIP := net.ParseIP(ip); netIP != nil {
				return netIP.String()
			}
		}
	}

	// Check X-Real-IP
	if realIP := r.Header.Get("X-Real-Ip"); realIP != "" {
		if netIP := net.ParseIP(realIP); netIP != nil {
			return netIP.String()
		}
	}

	// Fall back to RemoteAddr
	if ip, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if netIP := net.ParseIP(ip); netIP != nil {
			return netIP.String()
		}
	}

	return ""
}

func extractIamToken(r *http.Request) string {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	const bearerPrefix = "Bearer "
	if len(authHeader) > len(bearerPrefix) && strings.EqualFold(authHeader[:len(bearerPrefix)], bearerPrefix) {
		if tok := strings.TrimSpace(authHeader[len(bearerPrefix):]); tok != "" {
			return tok
		}
	}
	if tok := strings.TrimSpace(r.Header.Get("X-Who-Token")); tok != "" {
		return tok
	}
	return r.URL.Query().Get("token")
}

func verifyIamToken(expectedHexHash, rawToken string) bool {
	if expectedHexHash == "" {
		return true
	}
	if rawToken == "" {
		return false
	}
	sum := sha256.Sum256([]byte(rawToken))
	gotHex := hex.EncodeToString(sum[:])
	wantHex := strings.ToLower(expectedHexHash)
	return subtle.ConstantTimeCompare([]byte(gotHex), []byte(wantHex)) == 1
}

func resolveTargetIP(r *http.Request) (ip, clientIP string) {
	clientIP = getClientIP(r)
	if ipParam := r.PathValue("ip"); ipParam != "" {
		if netIP := net.ParseIP(ipParam); netIP != nil {
			return netIP.String(), clientIP
		}
	}
	return clientIP, clientIP
}

// responseCapture wraps ResponseWriter to capture status, response body, and handler metadata.
type responseCapture struct {
	http.ResponseWriter
	body       []byte
	statusCode int
	changed    bool
	resultIP   string
}

func (rc *responseCapture) WriteHeader(code int) {
	if rc.statusCode == 0 {
		rc.statusCode = code
	}
	rc.ResponseWriter.WriteHeader(code)
}

func (rc *responseCapture) Write(b []byte) (int, error) {
	if rc.statusCode == 0 {
		rc.statusCode = http.StatusOK
	}
	rc.body = append(rc.body, b...)
	return rc.ResponseWriter.Write(b)
}

func (rc *responseCapture) Unwrap() http.ResponseWriter {
	return rc.ResponseWriter
}

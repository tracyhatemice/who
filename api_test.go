package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tracyhatemice/who/internal/auth"
	"github.com/tracyhatemice/who/internal/storage"
)

const (
	testAdminSub   = "sub-owner-1"
	testAdminEmail = "owner@example.org"
	testAdminName  = "Site Owner"
	testSessionRaw = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

type apiTestHarness struct {
	t          *testing.T
	db         *storage.DB
	srv        *Server
	logger     *AccessLogger
	mux        *http.ServeMux
	sessCookie *http.Cookie
	sessHash   string
}

func newAPITestHarness(t *testing.T, basePath, ddnsEndpoint string) *apiTestHarness {
	t.Helper()
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)
	t.Cleanup(func() {
		_ = logger.Close(ctx)
	})

	mgr, err := auth.NewManager(auth.Config{
		Issuer:        "https://idp.example.org",
		ClientID:      "who-admin",
		BasePath:      basePath,
		AllowedEmails: []string{testAdminEmail},
	}, db, getClientIP)
	if err != nil {
		t.Fatalf("auth.NewManager: %v", err)
	}

	sessHash := sha256Hex(testSessionRaw)
	now := time.Now().Unix()
	if sessErr := db.CreateSession(ctx, storage.Session{
		TokenHash:     sessHash,
		Sub:           testAdminSub,
		Email:         testAdminEmail,
		EmailVerified: true,
		Name:          testAdminName,
		IP:            "198.51.100.42",
		UserAgent:     "who-api-test/1.0",
		CreatedAt:     now - 120,
		LastSeenAt:    now - 10,
		ExpiresAt:     now + 86400,
	}); sessErr != nil {
		t.Fatalf("CreateSession: %v", sessErr)
	}

	srv := &Server{
		db:           db,
		store:        NewStore(),
		accessLog:    logger,
		auth:         mgr,
		ddnsEndpoint: ddnsEndpoint,
	}
	if reloadErr := srv.ReloadFromDB(ctx); reloadErr != nil {
		t.Fatalf("ReloadFromDB: %v", reloadErr)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /whoami", srv.WrapPublic("whoami", srv.whoamiHandler))
	mux.HandleFunc("GET /whoami/headers", srv.WrapPublic("whoami_headers", srv.whoamiHeadersHandler))
	mux.HandleFunc("GET /iam/{name}", srv.WrapPublic("iam", srv.iamHandler))
	mux.HandleFunc("GET /iam/{name}/{ip}", srv.WrapPublic("iam", srv.iamHandler))
	mux.HandleFunc("GET /whois/{name}", srv.WrapPublic("whois", srv.whoisHandler))

	apiPrefix := "/api/v1/"
	if basePath != "" && basePath != "/" {
		apiPrefix = strings.TrimRight(basePath, "/") + "/api/v1/"
	}
	mux.Handle(apiPrefix, srv.AdminAPIHandler(basePath))

	return &apiTestHarness{
		t:      t,
		db:     db,
		srv:    srv,
		logger: logger,
		mux:    mux,
		sessCookie: &http.Cookie{
			Name:  "who_session",
			Value: testSessionRaw,
		},
		sessHash: sessHash,
	}
}

func (h *apiTestHarness) doJSON(method, target string, body any) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.doJSONWithHeaders(method, target, body, nil)
}

func (h *apiTestHarness) doJSONWithHeaders(
	method, target string,
	body any,
	headers map[string]string,
) *httptest.ResponseRecorder {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			h.t.Fatalf("marshal request body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}

	req := httptest.NewRequest(method, target, reader)
	req.AddCookie(h.sessCookie)
	req.Header.Set("X-Forwarded-For", "198.51.100.42")
	req.Header.Set("User-Agent", "who-api-test/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet && method != http.MethodHead {
		req.Header.Set(auth.CSRFHeader, "1")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	rec := httptest.NewRecorder()
	h.mux.ServeHTTP(rec, req)
	return rec
}

func assertAPIStatus(t *testing.T, rec *httptest.ResponseRecorder, want int, label string) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("%s: status = %d, want %d (body: %s)", label, rec.Code, want, rec.Body.String())
	}
}

func decodeAPIJSON(t *testing.T, rec *httptest.ResponseRecorder, dst any, label string) {
	t.Helper()
	if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
		t.Fatalf("%s: decode JSON: %v (body: %s)", label, err, rec.Body.String())
	}
}

func verifyRoute53SigV4(r *http.Request, payload []byte, wantAccessKey, wantSecretKey string) bool {
	amzDate := r.Header.Get("X-Amz-Date")
	if len(amzDate) < 8 {
		return false
	}
	dateStamp := amzDate[:8]
	sumPayload := sha256.Sum256(payload)
	payloadHash := hex.EncodeToString(sumPayload[:])

	canonicalHeaders := fmt.Sprintf("content-type:%s\nhost:%s\nx-amz-date:%s\n",
		r.Header.Get("Content-Type"), r.Host, amzDate)
	const signedHeaders = "content-type;host;x-amz-date"
	canonicalReq := fmt.Sprintf("%s\n%s\n\n%s\n%s\n%s",
		r.Method, r.URL.Path, canonicalHeaders, signedHeaders, payloadHash)
	sumCanon := sha256.Sum256([]byte(canonicalReq))

	scope := dateStamp + "/us-east-1/route53/aws4_request"
	stringToSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(sumCanon[:])

	hmacBytes := func(key, data []byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write(data)
		return mac.Sum(nil)
	}
	kDate := hmacBytes([]byte("AWS4"+wantSecretKey), []byte(dateStamp))
	kRegion := hmacBytes(kDate, []byte("us-east-1"))
	kService := hmacBytes(kRegion, []byte("route53"))
	kSigning := hmacBytes(kService, []byte("aws4_request"))
	sig := hex.EncodeToString(hmacBytes(kSigning, []byte(stringToSign)))

	wantAuth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		wantAccessKey, scope, signedHeaders, sig)
	return r.Header.Get("Authorization") == wantAuth
}

type recordItemResp struct {
	IAM          string   `json:"iam"`
	IP           string   `json:"ip"`
	IPs          []string `json:"ips"`
	IsAlias      bool     `json:"isAlias"`
	Alias        []string `json:"alias"`
	Ephemeral    bool     `json:"ephemeral"`
	HasToken     bool     `json:"hasToken"`
	LastUpdate   int64    `json:"lastUpdate"`
	DDNSCount    int      `json:"ddnsCount"`
	WebhookCount int      `json:"webhookCount"`
	TouchCount   int      `json:"touchCount"`
}

type recordListResp struct {
	Items []recordItemResp `json:"items"`
}

func findRecordByIAM(items []recordItemResp, iam string) (recordItemResp, bool) {
	for _, it := range items {
		if it.IAM == iam {
			return it, true
		}
	}
	return recordItemResp{}, false
}

func TestRecordsCRUDPersistTokenRotateAndSync(t *testing.T) {
	r53Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintln(w, `<ChangeResourceRecordSetsResponse/>`)
	}))
	defer r53Srv.Close()

	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer whSrv.Close()

	h := newAPITestHarness(t, "", r53Srv.URL)

	// Validation errors on POST /records.
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{"iam": ""}), http.StatusBadRequest, "empty iam")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{"iam": "alice", "ip": "not-an-ip"}), http.StatusBadRequest, "invalid ip")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{"iam": "selfalias", "alias": []string{"selfalias"}}), http.StatusBadRequest, "self alias")

	// Create plain record alice + alias cluster referencing alice + ephemeral ephem1.
	createAlice := h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam": "alice",
		"ip":  "203.0.113.10",
	})
	assertAPIStatus(t, createAlice, http.StatusCreated, "create alice")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{"iam": "alice"}), http.StatusConflict, "duplicate alice")

	createCluster := h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam":   "cluster",
		"alias": []string{"alice", "ephem1"},
	})
	assertAPIStatus(t, createCluster, http.StatusCreated, "create cluster alias")

	// Alias referencing another alias or converting referenced member to alias must fail with 400.
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam":   "nested",
		"alias": []string{"cluster"},
	}), http.StatusBadRequest, "alias referencing alias")
	assertAPIStatus(t, h.doJSON(http.MethodPut, "/api/v1/records/alice", map[string]any{
		"alias": []string{"ephem1"},
	}), http.StatusBadRequest, "member referenced by alias cannot become alias")

	// Register an ephemeral record via public /iam/ephem1/198.51.100.88.
	ephemRec := httptest.NewRecorder()
	h.mux.ServeHTTP(ephemRec, httptest.NewRequest(http.MethodGet, "/iam/ephem1/198.51.100.88", nil))
	assertAPIStatus(t, ephemRec, http.StatusOK, "public /iam/ephem1")

	verifyMergedAndPromoteEphemeral(t, h)
	verifyPutStoreSyncAndDelete(t, h)
	verifyTokenRotateAndClear(t, h)
	verifyManualSyncAndHistory(t, h, whSrv.URL)
}

func verifyMergedAndPromoteEphemeral(t *testing.T, h *apiTestHarness) {
	t.Helper()

	listRec := h.doJSON(http.MethodGet, "/api/v1/records", nil)
	assertAPIStatus(t, listRec, http.StatusOK, "GET /records")
	var list recordListResp
	decodeAPIJSON(t, listRec, &list, "decode records")

	ephem, ok := findRecordByIAM(list.Items, "ephem1")
	if !ok || !ephem.Ephemeral || ephem.IP != "198.51.100.88" {
		t.Fatalf("expected ephemeral ephem1 in GET /records, got %+v (ok=%v)", ephem, ok)
	}
	cluster, ok := findRecordByIAM(list.Items, "cluster")
	if !ok || !cluster.IsAlias || len(cluster.IPs) != 2 || cluster.IPs[0] != "203.0.113.10" || cluster.IPs[1] != "198.51.100.88" {
		t.Fatalf("expected resolved alias IPs on cluster, got %+v", cluster)
	}

	// Promote ephem1 via POST /records/ephem1/persist.
	persistRec := h.doJSON(http.MethodPost, "/api/v1/records/ephem1/persist", nil)
	assertAPIStatus(t, persistRec, http.StatusOK, "persist ephem1")
	var persisted recordItemResp
	decodeAPIJSON(t, persistRec, &persisted, "decode persisted ephem1")
	if persisted.Ephemeral || persisted.IP != "198.51.100.88" {
		t.Fatalf("expected ephem1 promoted to persisted record, got %+v", persisted)
	}
	if _, err := h.db.GetWhoRecord(context.Background(), "ephem1"); err != nil {
		t.Fatalf("expected ephem1 in who_entries after persist: %v", err)
	}
}

func verifyPutStoreSyncAndDelete(t *testing.T, h *apiTestHarness) {
	t.Helper()

	// PUT /records/alice updates in-memory Store immediately (even though ReloadFromDB uses LoadIfAbsent).
	putAlice := h.doJSON(http.MethodPut, "/api/v1/records/alice", map[string]any{
		"ip": "203.0.113.11",
	})
	assertAPIStatus(t, putAlice, http.StatusOK, "PUT /records/alice")
	if gotIP, ok := h.srv.store.Get("alice"); !ok || gotIP != "203.0.113.11" {
		t.Fatalf("Store.Get(alice) after PUT = (%q, %v), want (203.0.113.11, true)", gotIP, ok)
	}

	// Create temporary record tempdel, verify PUT ip="" clears Store, and DELETE removes from DB + Store.
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam": "tempdel",
		"ip":  "192.0.2.50",
	}), http.StatusCreated, "create tempdel")
	assertAPIStatus(t, h.doJSON(http.MethodPut, "/api/v1/records/tempdel", map[string]any{
		"ip": "",
	}), http.StatusOK, "clear tempdel ip")
	if _, ok := h.srv.store.Get("tempdel"); ok {
		t.Fatal("expected tempdel removed from Store when PUT sets ip=\"\"")
	}

	assertAPIStatus(t, h.doJSON(http.MethodPut, "/api/v1/records/tempdel", map[string]any{
		"ip": "192.0.2.51",
	}), http.StatusOK, "re-set tempdel ip")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/api/v1/records/tempdel", nil), http.StatusOK, "delete tempdel")
	if _, ok := h.srv.store.Get("tempdel"); ok {
		t.Fatal("expected tempdel removed from Store after DELETE /records/tempdel")
	}
}

func verifyTokenRotateAndClear(t *testing.T, h *apiTestHarness) {
	t.Helper()

	rotRec := h.doJSON(http.MethodPost, "/api/v1/records/alice/token", nil)
	assertAPIStatus(t, rotRec, http.StatusOK, "rotate alice token")
	var tokResp struct {
		Token    string `json:"token"`
		HasToken bool   `json:"hasToken"`
	}
	decodeAPIJSON(t, rotRec, &tokResp, "decode token rotate")
	if tokResp.Token == "" || !tokResp.HasToken {
		t.Fatalf("expected non-empty one-time token and hasToken=true, got %+v", tokResp)
	}

	// Subsequent GET /records returns hasToken=true and never leaks raw token.
	listRec := h.doJSON(http.MethodGet, "/api/v1/records", nil)
	assertAPIStatus(t, listRec, http.StatusOK, "GET /records after token rotate")
	if strings.Contains(listRec.Body.String(), tokResp.Token) {
		t.Fatalf("GET /records leaked raw token %q", tokResp.Token)
	}
	var list recordListResp
	decodeAPIJSON(t, listRec, &list, "decode records after token")
	alice, ok := findRecordByIAM(list.Items, "alice")
	if !ok || !alice.HasToken {
		t.Fatalf("expected alice.HasToken == true, got %+v", alice)
	}

	// Public /iam/alice rejects unauthenticated updates and accepts rotated token.
	unauthIam := httptest.NewRecorder()
	h.mux.ServeHTTP(unauthIam, httptest.NewRequest(http.MethodGet, "/iam/alice/203.0.113.12", nil))
	assertAPIStatus(t, unauthIam, http.StatusUnauthorized, "/iam/alice without token")

	authReq := httptest.NewRequest(http.MethodGet, "/iam/alice/203.0.113.12", nil)
	authReq.Header.Set("X-Who-Token", tokResp.Token)
	authIam := httptest.NewRecorder()
	h.mux.ServeHTTP(authIam, authReq)
	assertAPIStatus(t, authIam, http.StatusOK, "/iam/alice with rotated token")

	// Clear token via {"clear": true}, re-rotate, and clear via DELETE /records/alice/token.
	clearRec := h.doJSON(http.MethodPost, "/api/v1/records/alice/token", map[string]any{"clear": true})
	assertAPIStatus(t, clearRec, http.StatusOK, "clear alice token via POST")
	var clearBody map[string]any
	decodeAPIJSON(t, clearRec, &clearBody, "decode clear token")
	if clearBody["hasToken"] != false {
		t.Fatalf("expected hasToken=false after clear, got %+v", clearBody)
	}

	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records/alice/token", nil), http.StatusOK, "re-rotate alice token")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/api/v1/records/alice/token", nil), http.StatusOK, "DELETE /records/alice/token")
}

func verifyManualSyncAndHistory(t *testing.T, h *apiTestHarness, whURL string) {
	t.Helper()

	touchPath := filepath.Join(t.TempDir(), "alice-sync.json")
	syncSecRec := h.doJSON(http.MethodPost, "/api/v1/secrets", map[string]any{
		"name":     "aws-sync",
		"provider": "route53",
		"credentials": map[string]string{
			"access_key": "AKIASYNCTEST",
			"secret_key": "secretsync",
		},
	})
	assertAPIStatus(t, syncSecRec, http.StatusCreated, "create secret for sync")
	var syncSec testSecretDTO
	decodeAPIJSON(t, syncSecRec, &syncSec, "decode sync secret")

	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/ddns", map[string]any{
		"iam":        "alice",
		"provider":   "route53",
		"secretId":   syncSec.ID,
		"domain":     "alice.example.com",
		"ip_version": "ipv4",
		"zone_id":    "ZSYNC1",
		"ttl":        120,
	}), http.StatusCreated, "create ddns for sync")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/webhooks", map[string]any{
		"iam":    "alice",
		"url":    whURL,
		"method": "POST",
	}), http.StatusCreated, "create webhook for sync")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/touch", map[string]any{
		"iam":  "alice",
		"path": touchPath,
	}), http.StatusCreated, "create touch for sync")

	syncRec := h.doJSON(http.MethodPost, "/api/v1/records/alice/sync", nil)
	assertAPIStatus(t, syncRec, http.StatusOK, "POST /records/alice/sync")

	type histItem struct {
		ID         int64  `json:"id"`
		IAM        string `json:"iam"`
		OldIP      string `json:"oldIp"`
		NewIP      string `json:"newIp"`
		Source     string `json:"source"`
		Deliveries []struct {
			Kind   string `json:"kind"`
			Status string `json:"status"`
		} `json:"deliveries"`
	}
	type histPage struct {
		Items      []histItem `json:"items"`
		NextCursor int64      `json:"nextCursor"`
	}

	var aliceHist histPage
	ok := waitFor(t, 3*time.Second, func() bool {
		rec := h.doJSON(http.MethodGet, "/api/v1/records/alice/history", nil)
		if rec.Code != http.StatusOK {
			return false
		}
		decodeAPIJSON(t, rec, &aliceHist, "decode alice history")
		return len(aliceHist.Items) >= 3 && len(aliceHist.Items[0].Deliveries) == 3
	})
	if !ok {
		t.Fatalf("timed out waiting for alice sync deliveries, got %+v", aliceHist)
	}
	if aliceHist.Items[0].Source != "sync" {
		t.Fatalf("expected newest history source=sync, got %+v", aliceHist.Items[0])
	}

	// Alias history aggregates member transitions (alice + ephem1).
	clusterHistRec := h.doJSON(http.MethodGet, "/api/v1/records/cluster/history", nil)
	assertAPIStatus(t, clusterHistRec, http.StatusOK, "GET /records/cluster/history")
	var clusterHist histPage
	decodeAPIJSON(t, clusterHistRec, &clusterHist, "decode cluster history")
	seenMembers := map[string]bool{}
	for _, item := range clusterHist.Items {
		seenMembers[item.IAM] = true
	}
	if !seenMembers["alice"] || !seenMembers["ephem1"] {
		t.Fatalf("expected alias history to include both alice and ephem1, got %+v", seenMembers)
	}
}

func TestDDNSAndWebhooksMaskSecretsAndPreserveOnPut(t *testing.T) {
	var r53Mu sync.Mutex
	var lastR53Body string
	wantSecretKey := "topsecret"
	r53Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r53Mu.Lock()
		expectedKey := wantSecretKey
		r53Mu.Unlock()
		if !verifyRoute53SigV4(r, body, "AKIATESTKEY", expectedKey) {
			http.Error(w, "SignatureDoesNotMatch", http.StatusForbidden)
			return
		}
		r53Mu.Lock()
		lastR53Body = string(body)
		r53Mu.Unlock()
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintln(w, `<ChangeResourceRecordSetsResponse/>`)
	}))
	defer r53Srv.Close()

	var whMu sync.Mutex
	gotWHHeaders := map[string]string{}
	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		whMu.Lock()
		gotWHHeaders["Authorization"] = r.Header.Get("Authorization")
		gotWHHeaders["X-Env"] = r.Header.Get("X-Env")
		whMu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer whSrv.Close()

	h := newAPITestHarness(t, "", r53Srv.URL)
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam": "alice",
		"ip":  "198.51.100.25",
	}), http.StatusCreated, "seed alice")

	verifyDDNSMaskAndSecretPreserve(t, h, &r53Mu, &lastR53Body, &wantSecretKey)
	verifyWebhookMaskAndHeaderPreserve(t, h, whSrv.URL, &whMu, gotWHHeaders)
}

type testSecretDTO struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Provider    string            `json:"provider"`
	Credentials map[string]string `json:"credentials"`
	UsageCount  int               `json:"usageCount"`
}

func createAndVerifyProviderSecret(t *testing.T, h *apiTestHarness) testSecretDTO {
	t.Helper()

	// Duplicate, unknown provider, unknown credential key, and masked required key checks.
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/secrets", map[string]any{
		"name":        "bad-prov",
		"provider":    "cloudflare",
		"credentials": map[string]string{"api_token": "tok"},
	}), http.StatusBadRequest, "unsupported secret provider")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/secrets", map[string]any{
		"name":        "bad-key",
		"provider":    "route53",
		"credentials": map[string]string{"access_key": "AKIA1", "secret_key": "s1", "extra": "nope"},
	}), http.StatusBadRequest, "unknown credential key")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/secrets", map[string]any{
		"name":        "masked-create",
		"provider":    "route53",
		"credentials": map[string]string{"access_key": "AKIA1", "secret_key": storage.SecretMask},
	}), http.StatusBadRequest, "masked required secret on create")

	secRec := h.doJSON(http.MethodPost, "/api/v1/secrets", map[string]any{
		"name":     "aws-test",
		"provider": "route53",
		"credentials": map[string]string{
			"access_key": "AKIATESTKEY",
			"secret_key": "topsecret",
		},
	})
	assertAPIStatus(t, secRec, http.StatusCreated, "POST /secrets")
	if strings.Contains(secRec.Body.String(), "topsecret") {
		t.Fatalf("POST /secrets leaked secret_key: %s", secRec.Body.String())
	}

	var sec testSecretDTO
	decodeAPIJSON(t, secRec, &sec, "decode created secret")
	if sec.Credentials["access_key"] != "AKIATESTKEY" || sec.Credentials["secret_key"] != storage.SecretMask || sec.UsageCount != 0 {
		t.Fatalf("unexpected created secret DTO: %+v", sec)
	}

	// Duplicate name returns 409 Conflict.
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/secrets", map[string]any{
		"name":        "aws-test",
		"provider":    "route53",
		"credentials": map[string]string{"access_key": "AKIA2", "secret_key": "other"},
	}), http.StatusConflict, "duplicate secret name")

	return sec
}

func verifyDDNSMaskAndSecretPreserve(
	t *testing.T,
	h *apiTestHarness,
	r53Mu *sync.Mutex,
	lastR53Body *string,
	wantSecretKey *string,
) {
	t.Helper()

	sec := createAndVerifyProviderSecret(t, h)

	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/ddns", map[string]any{
		"iam":      "alice",
		"provider": "cloudflare",
		"secretId": sec.ID,
		"domain":   "alice.example.com",
		"zone_id":  "Z123",
	}), http.StatusBadRequest, "invalid ddns provider")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/ddns", map[string]any{
		"iam":      "alice",
		"provider": "route53",
		"secretId": 99999,
		"domain":   "alice.example.com",
		"zone_id":  "Z123",
	}), http.StatusBadRequest, "missing ddns secretId")

	createRec := h.doJSON(http.MethodPost, "/api/v1/ddns", map[string]any{
		"iam":        "alice",
		"provider":   "route53",
		"secretId":   sec.ID,
		"domain":     "alice.example.com",
		"ip_version": "ipv4",
		"zone_id":    "Z123456",
		"ttl":        300,
	})
	assertAPIStatus(t, createRec, http.StatusCreated, "POST /ddns")

	type ddnsDTO struct {
		ID           int64  `json:"id"`
		SecretID     int64  `json:"secretId"`
		SecretName   string `json:"secretName"`
		TTL          int    `json:"ttl"`
		LastDelivery *struct {
			Status string `json:"status"`
		} `json:"lastDelivery"`
	}
	var created ddnsDTO
	decodeAPIJSON(t, createRec, &created, "decode created ddns")
	if created.SecretID != sec.ID || created.SecretName != "aws-test" {
		t.Fatalf("created ddns = %+v, want secretId=%d secretName=aws-test", created, sec.ID)
	}

	// Deleting in-use secret returns 409 Conflict; GET /secrets shows usageCount=1.
	assertAPIStatus(t, h.doJSON(http.MethodDelete, fmt.Sprintf("/api/v1/secrets/%d", sec.ID), nil), http.StatusConflict, "DELETE in-use secret")
	secListRec := h.doJSON(http.MethodGet, "/api/v1/secrets", nil)
	assertAPIStatus(t, secListRec, http.StatusOK, "GET /secrets")
	var secList struct {
		Items []testSecretDTO `json:"items"`
	}
	decodeAPIJSON(t, secListRec, &secList, "decode GET /secrets")
	if len(secList.Items) != 1 || secList.Items[0].UsageCount != 1 || secList.Items[0].Credentials["secret_key"] != storage.SecretMask {
		t.Fatalf("unexpected GET /secrets items: %+v", secList.Items)
	}

	// Updating secret with SecretMask preserves topsecret; updating DDNS TTL to 60 and testing succeeds.
	assertAPIStatus(t, h.doJSON(http.MethodPut, fmt.Sprintf("/api/v1/secrets/%d", sec.ID), map[string]any{
		"name":     "aws-test",
		"provider": "route53",
		"credentials": map[string]string{
			"access_key": "AKIATESTKEY",
			"secret_key": storage.SecretMask,
		},
	}), http.StatusOK, "PUT /secrets/{id} preserve masked")
	assertAPIStatus(t, h.doJSON(http.MethodPut, fmt.Sprintf("/api/v1/secrets/%d", sec.ID), map[string]any{
		"name":        "aws-test",
		"provider":    "cloudflare",
		"credentials": map[string]string{"access_key": "AKIATESTKEY"},
	}), http.StatusBadRequest, "PUT /secrets/{id} provider change rejected")

	putRec := h.doJSON(http.MethodPut, fmt.Sprintf("/api/v1/ddns/%d", created.ID), map[string]any{
		"iam":        "alice",
		"provider":   "route53",
		"secretId":   sec.ID,
		"domain":     "alice.example.com",
		"ip_version": "ipv4",
		"zone_id":    "Z123456",
		"ttl":        60,
		"enabled":    true,
	})
	assertAPIStatus(t, putRec, http.StatusOK, "PUT /ddns/{id}")

	verifyDDNSLiveSecretRotation(t, h, sec.ID, created.ID, r53Mu, lastR53Body, wantSecretKey)

	assertAPIStatus(t, h.doJSON(http.MethodDelete, fmt.Sprintf("/api/v1/ddns/%d", created.ID), nil), http.StatusOK, "DELETE /ddns/{id}")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, fmt.Sprintf("/api/v1/secrets/%d", sec.ID), nil), http.StatusOK, "DELETE /secrets/{id}")
}

func verifyDDNSLiveSecretRotation(
	t *testing.T,
	h *apiTestHarness,
	secretID, ddnsID int64,
	r53Mu *sync.Mutex,
	lastR53Body *string,
	wantSecretKey *string,
) {
	t.Helper()

	testRec := h.doJSON(http.MethodPost, fmt.Sprintf("/api/v1/ddns/%d/test", ddnsID), nil)
	assertAPIStatus(t, testRec, http.StatusOK, "POST /ddns/{id}/test")
	var testRes map[string]any
	decodeAPIJSON(t, testRec, &testRes, "decode ddns test")
	if testRes["status"] != "ok" {
		t.Fatalf("expected ddns test status=ok using preserved topsecret, got %+v", testRes)
	}

	r53Mu.Lock()
	gotXML := *lastR53Body
	*wantSecretKey = "rotated-secret-key"
	r53Mu.Unlock()
	if !strings.Contains(gotXML, "<TTL>60</TTL>") {
		t.Fatalf("expected updated TTL=60 in Route53 XML, got %s", gotXML)
	}

	// Rotate secret via PUT /api/v1/secrets/{id} without touching DDNS rule -> must reload dispatcher immediately.
	assertAPIStatus(t, h.doJSON(http.MethodPut, fmt.Sprintf("/api/v1/secrets/%d", secretID), map[string]any{
		"name":     "aws-test",
		"provider": "route53",
		"credentials": map[string]string{
			"access_key": "AKIATESTKEY",
			"secret_key": "rotated-secret-key",
		},
	}), http.StatusOK, "PUT /secrets/{id} rotate")

	rotTestRec := h.doJSON(http.MethodPost, fmt.Sprintf("/api/v1/ddns/%d/test", ddnsID), nil)
	assertAPIStatus(t, rotTestRec, http.StatusOK, "POST /ddns/{id}/test after secret rotation")
	var rotRes map[string]any
	decodeAPIJSON(t, rotTestRec, &rotRes, "decode rotated ddns test")
	if rotRes["status"] != "ok" {
		t.Fatalf("expected rotated secret key to take effect immediately, got %+v", rotRes)
	}
}

func verifyWebhookMaskAndHeaderPreserve(
	t *testing.T,
	h *apiTestHarness,
	whURL string,
	whMu *sync.Mutex,
	gotWHHeaders map[string]string,
) {
	t.Helper()

	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/webhooks", map[string]any{
		"iam": "alice",
		"url": "ftp://invalid.example.com/hook",
	}), http.StatusBadRequest, "invalid webhook scheme")

	createRec := h.doJSON(http.MethodPost, "/api/v1/webhooks", map[string]any{
		"iam":    "alice",
		"url":    whURL,
		"method": "POST",
		"headers": map[string]string{
			"Authorization": "Bearer super-wh-secret",
			"X-Env":         "prod",
		},
	})
	assertAPIStatus(t, createRec, http.StatusCreated, "POST /webhooks")
	if strings.Contains(createRec.Body.String(), "super-wh-secret") {
		t.Fatalf("POST /webhooks leaked secret header: %s", createRec.Body.String())
	}

	type webhookDTO struct {
		ID           int64             `json:"id"`
		Headers      map[string]string `json:"headers"`
		LastDelivery *struct {
			Status string `json:"status"`
		} `json:"lastDelivery"`
	}
	var created webhookDTO
	decodeAPIJSON(t, createRec, &created, "decode created webhook")

	getRec := h.doJSON(http.MethodGet, "/api/v1/webhooks", nil)
	assertAPIStatus(t, getRec, http.StatusOK, "GET /webhooks")
	if strings.Contains(getRec.Body.String(), "super-wh-secret") || strings.Contains(getRec.Body.String(), "prod") {
		t.Fatalf("GET /webhooks leaked header values: %s", getRec.Body.String())
	}
	var list struct {
		Items []webhookDTO `json:"items"`
	}
	decodeAPIJSON(t, getRec, &list, "decode GET /webhooks")
	if len(list.Items) != 1 || list.Items[0].Headers["Authorization"] != storage.SecretMask || list.Items[0].Headers["X-Env"] != storage.SecretMask {
		t.Fatalf("expected masked headers in GET /webhooks, got %+v", list.Items)
	}

	putRec := h.doJSON(http.MethodPut, fmt.Sprintf("/api/v1/webhooks/%d", created.ID), map[string]any{
		"iam":    "alice",
		"url":    whURL,
		"method": "POST",
		"headers": map[string]string{
			"Authorization": storage.SecretMask,
			"X-Env":         "staging",
		},
		"enabled": true,
	})
	assertAPIStatus(t, putRec, http.StatusOK, "PUT /webhooks/{id}")

	// Omitting headers on PUT preserves existing headers without wiping them.
	assertAPIStatus(t, h.doJSON(http.MethodPut, fmt.Sprintf("/api/v1/webhooks/%d", created.ID), map[string]any{
		"iam":     "alice",
		"url":     whURL,
		"method":  "POST",
		"enabled": false,
	}), http.StatusOK, "PUT /webhooks/{id} without headers")

	testRec := h.doJSON(http.MethodPost, fmt.Sprintf("/api/v1/webhooks/%d/test", created.ID), map[string]any{
		"ip": "198.51.100.99",
	})
	assertAPIStatus(t, testRec, http.StatusOK, "POST /webhooks/{id}/test")
	var testRes map[string]any
	decodeAPIJSON(t, testRec, &testRes, "decode webhook test")
	if testRes["status"] != "ok" {
		t.Fatalf("expected webhook test status=ok, got %+v", testRes)
	}

	whMu.Lock()
	gotAuth := gotWHHeaders["Authorization"]
	gotEnv := gotWHHeaders["X-Env"]
	whMu.Unlock()
	if gotAuth != "Bearer super-wh-secret" || gotEnv != "staging" {
		t.Fatalf("webhook headers sent = (%q, %q), want (\"Bearer super-wh-secret\", \"staging\")", gotAuth, gotEnv)
	}

	assertAPIStatus(t, h.doJSON(http.MethodDelete, fmt.Sprintf("/api/v1/webhooks/%d", created.ID), nil), http.StatusOK, "DELETE /webhooks/{id}")
}

func TestTouchCRUDPreviewAndWriteNow(t *testing.T) {
	h := newAPITestHarness(t, "", "")

	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam": "alice",
		"ip":  "203.0.113.77",
	}), http.StatusCreated, "seed alice")

	dir := t.TempDir()
	path1 := filepath.Join(dir, "alice-1.json")
	path2 := filepath.Join(dir, "alice-2.json")

	createRec := h.doJSON(http.MethodPost, "/api/v1/touch", map[string]any{
		"iam":  "alice",
		"path": path1,
	})
	assertAPIStatus(t, createRec, http.StatusCreated, "POST /touch")

	// POST /touch writes file immediately.
	onDisk := readTouchRecord(t, path1)
	if onDisk.IAM != "alice" || len(onDisk.IP) != 1 || onDisk.IP[0] != "203.0.113.77" {
		t.Fatalf("unexpected touch file after POST /touch: %+v", onDisk)
	}

	type touchDTO struct {
		ID           int64       `json:"id"`
		IAM          string      `json:"iam"`
		Path         string      `json:"path"`
		Enabled      bool        `json:"enabled"`
		Preview      TouchRecord `json:"preview"`
		LastDelivery *struct {
			Status string `json:"status"`
		} `json:"lastDelivery"`
	}
	getRec := h.doJSON(http.MethodGet, "/api/v1/touch", nil)
	assertAPIStatus(t, getRec, http.StatusOK, "GET /touch")
	var list struct {
		Items []touchDTO `json:"items"`
	}
	decodeAPIJSON(t, getRec, &list, "decode GET /touch")
	if len(list.Items) != 1 || list.Items[0].Preview.IAM != "alice" || len(list.Items[0].Preview.IP) != 1 || list.Items[0].Preview.IP[0] != "203.0.113.77" {
		t.Fatalf("expected live TouchRecord preview in GET /touch, got %+v", list.Items)
	}
	if list.Items[0].LastDelivery == nil || list.Items[0].LastDelivery.Status != "ok" {
		t.Fatalf("expected lastDelivery.status=ok in GET /touch, got %+v", list.Items[0])
	}

	id := list.Items[0].ID
	putRec := h.doJSON(http.MethodPut, fmt.Sprintf("/api/v1/touch/%d", id), map[string]any{
		"iam":     "ghost",
		"path":    path2,
		"enabled": false,
	})
	assertAPIStatus(t, putRec, http.StatusOK, "PUT /touch/{id}")

	// POST /touch/{id}/write works even when disabled and when IAM has no IP.
	writeRec := h.doJSON(http.MethodPost, fmt.Sprintf("/api/v1/touch/%d/write", id), nil)
	assertAPIStatus(t, writeRec, http.StatusOK, "POST /touch/{id}/write")
	ghostDisk := readTouchRecord(t, path2)
	if ghostDisk.IAM != "ghost" || len(ghostDisk.IP) != 0 {
		t.Fatalf("expected empty IP array written for ghost, got %+v", ghostDisk)
	}

	assertAPIStatus(t, h.doJSON(http.MethodDelete, fmt.Sprintf("/api/v1/touch/%d", id), nil), http.StatusOK, "DELETE /touch/{id}")
}

func TestLogsSettingsSessionsAndBackupEndpoints(t *testing.T) {
	r53Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintln(w, `<ChangeResourceRecordSetsResponse/>`)
	}))
	defer r53Srv.Close()

	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream failure", http.StatusBadGateway)
	}))
	defer whSrv.Close()

	h := newAPITestHarness(t, "", r53Srv.URL)
	dir := t.TempDir()
	touchPath := filepath.Join(dir, "backup-touch.json")

	// Seed records, integrations, and public endpoint traffic.
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam": "router",
		"ip":  "198.51.100.1",
	}), http.StatusCreated, "create router")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam":   "home",
		"alias": []string{"router"},
	}), http.StatusCreated, "create home alias")
	bkSecRec := h.doJSON(http.MethodPost, "/api/v1/secrets", map[string]any{
		"name":     "aws-bk",
		"provider": "route53",
		"credentials": map[string]string{
			"access_key": "AKIABK",
			"secret_key": "bk-secret-key",
		},
	})
	assertAPIStatus(t, bkSecRec, http.StatusCreated, "create backup secret")
	var bkSec testSecretDTO
	decodeAPIJSON(t, bkSecRec, &bkSec, "decode backup secret")

	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/ddns", map[string]any{
		"iam":        "router",
		"provider":   "route53",
		"secretId":   bkSec.ID,
		"domain":     "router.example.com",
		"ip_version": "ipv4",
		"zone_id":    "ZBK1",
		"ttl":        300,
	}), http.StatusCreated, "create ddns")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/webhooks", map[string]any{
		"iam":    "router",
		"url":    whSrv.URL + "/notify",
		"method": "POST",
		"headers": map[string]string{
			"X-Webhook-Key": "wh-secret-val",
		},
	}), http.StatusCreated, "create webhook")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/touch", map[string]any{
		"iam":  "router",
		"path": touchPath,
	}), http.StatusCreated, "create touch")

	// Generate public access logs and wait for async deliveries + flush AccessLogger.
	for _, target := range []string{"/whoami", "/whois/router", "/iam/router/198.51.100.2"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("X-Forwarded-For", "203.0.113.99")
		rec := httptest.NewRecorder()
		h.mux.ServeHTTP(rec, req)
		assertAPIStatus(t, rec, http.StatusOK, "public "+target)
	}
	if err := h.logger.Close(context.Background()); err != nil {
		t.Fatalf("logger.Close: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		latest, err := h.db.LatestDeliveriesByTarget(context.Background())
		return err == nil && len(latest) >= 3
	})

	verifyOverviewAccessAndIPHistory(t, h)
	verifySettingsPruneAndSessions(t, h)
	verifyBackupExport(t, h)
	verifyBackupImport(t, h, dir)
	verifyAuditTrail(t, h)
}

func verifyOverviewAccessAndIPHistory(t *testing.T, h *apiTestHarness) {
	t.Helper()

	ovRec := h.doJSON(http.MethodGet, "/api/v1/overview", nil)
	assertAPIStatus(t, ovRec, http.StatusOK, "GET /overview")
	var ov struct {
		TotalRecords      int   `json:"totalRecords"`
		AliasCount        int   `json:"aliasCount"`
		DDNSCount         int   `json:"ddnsCount"`
		WebhookCount      int   `json:"webhookCount"`
		TouchCount        int   `json:"touchCount"`
		IAMHits24h        int64 `json:"iamHits24h"`
		WhoisHits24h      int64 `json:"whoisHits24h"`
		WhoamiHits24h     int64 `json:"whoamiHits24h"`
		Changes24h        int64 `json:"changes24h"`
		DeliveryErrors24h int64 `json:"deliveryErrors24h"`
	}
	decodeAPIJSON(t, ovRec, &ov, "decode overview")
	if ov.TotalRecords != 2 || ov.AliasCount != 1 || ov.DDNSCount != 1 || ov.WebhookCount != 1 || ov.TouchCount != 1 {
		t.Fatalf("unexpected overview counts: %+v", ov)
	}
	if ov.IAMHits24h < 1 || ov.WhoisHits24h < 1 || ov.WhoamiHits24h < 1 || ov.Changes24h < 2 || ov.DeliveryErrors24h < 1 {
		t.Fatalf("unexpected overview traffic/change/error stats: %+v", ov)
	}

	accRec := h.doJSON(http.MethodGet, "/api/v1/access-logs?range=24h&changed=1", nil)
	assertAPIStatus(t, accRec, http.StatusOK, "GET /access-logs")
	var accPage struct {
		Items []struct {
			IAM     string `json:"iam"`
			Changed bool   `json:"changed"`
		} `json:"items"`
		Histogram []struct {
			BucketStartMs int64 `json:"bucketStartMs"`
			IAM           int64 `json:"iam"`
		} `json:"histogram"`
	}
	decodeAPIJSON(t, accRec, &accPage, "decode access-logs")
	if len(accPage.Items) != 1 || accPage.Items[0].IAM != "router" || !accPage.Items[0].Changed || len(accPage.Histogram) == 0 {
		t.Fatalf("unexpected filtered access-logs: %+v", accPage)
	}

	histRec := h.doJSON(http.MethodGet, "/api/v1/ip-history?iam=home&limit=10", nil)
	assertAPIStatus(t, histRec, http.StatusOK, "GET /ip-history")
	var histPage struct {
		Items []struct {
			IAM    string `json:"iam"`
			NewIP  string `json:"newIp"`
			Source string `json:"source"`
		} `json:"items"`
	}
	decodeAPIJSON(t, histRec, &histPage, "decode ip-history")
	if len(histPage.Items) < 2 {
		t.Fatalf("expected >= 2 ip-history entries, got %+v", histPage.Items)
	}
}

func verifySettingsPruneAndSessions(t *testing.T, h *apiTestHarness) {
	t.Helper()
	ctx := context.Background()

	getSetRec := h.doJSON(http.MethodGet, "/api/v1/settings", nil)
	assertAPIStatus(t, getSetRec, http.StatusOK, "GET /settings")
	var initialSet struct {
		AccessLogRetentionDays int   `json:"accessLogRetentionDays"`
		AuditLogRetentionDays  int   `json:"auditLogRetentionDays"`
		IPHistoryRetentionDays int   `json:"ipHistoryRetentionDays"`
		DBSizeBytes            int64 `json:"dbSizeBytes"`
	}
	decodeAPIJSON(t, getSetRec, &initialSet, "decode GET /settings")
	if initialSet.AccessLogRetentionDays != 30 || initialSet.AuditLogRetentionDays != 90 || initialSet.DBSizeBytes <= 0 {
		t.Fatalf("unexpected default settings: %+v", initialSet)
	}

	putSetRec := h.doJSON(http.MethodPut, "/api/v1/settings", map[string]any{
		"accessLogRetentionDays": 14,
		"auditLogRetentionDays":  60,
		"ipHistoryRetentionDays": 365,
	})
	assertAPIStatus(t, putSetRec, http.StatusOK, "PUT /settings")

	// Insert an old access log and prune via POST /settings/prune.
	oldMs := time.Now().Add(-30 * 24 * time.Hour).UnixMilli()
	if err := h.db.BatchInsertAccessLogs(ctx, []storage.AccessLogEntry{{
		Kind:       "whoami",
		Method:     http.MethodGet,
		Path:       "/whoami",
		StatusCode: http.StatusOK,
		CreatedAt:  oldMs,
	}}); err != nil {
		t.Fatalf("BatchInsertAccessLogs old row: %v", err)
	}

	pruneRec := h.doJSON(http.MethodPost, "/api/v1/settings/prune", nil)
	assertAPIStatus(t, pruneRec, http.StatusOK, "POST /settings/prune")
	var pruneBody struct {
		AccessDeleted int64 `json:"accessDeleted"`
	}
	decodeAPIJSON(t, pruneRec, &pruneBody, "decode prune result")
	if pruneBody.AccessDeleted < 1 {
		t.Fatalf("expected >= 1 old access log deleted by prune, got %+v", pruneBody)
	}

	// Create a second session and test GET /sessions + DELETE /sessions/{prefix} validation.
	otherHash := sha256Hex("other-admin-session-token")
	if err := h.db.CreateSession(ctx, storage.Session{
		TokenHash: otherHash,
		Sub:       testAdminSub,
		Email:     testAdminEmail,
		ExpiresAt: time.Now().Add(time.Hour).Unix(),
	}); err != nil {
		t.Fatalf("CreateSession second: %v", err)
	}

	sessRec := h.doJSON(http.MethodGet, "/api/v1/sessions", nil)
	assertAPIStatus(t, sessRec, http.StatusOK, "GET /sessions")
	if strings.Contains(sessRec.Body.String(), h.sessHash) || strings.Contains(sessRec.Body.String(), otherHash) {
		t.Fatalf("GET /sessions leaked full tokenHash: %s", sessRec.Body.String())
	}
	var sessList struct {
		Items []struct {
			IDPrefix string `json:"idPrefix"`
			Current  bool   `json:"current"`
		} `json:"items"`
	}
	decodeAPIJSON(t, sessRec, &sessList, "decode GET /sessions")
	if len(sessList.Items) != 2 || len(sessList.Items[0].IDPrefix) != 12 {
		t.Fatalf("unexpected sessions list: %+v", sessList.Items)
	}

	// Prefix validation: < 8 chars or non-hex returns 400.
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/api/v1/sessions/abcd", nil), http.StatusBadRequest, "short session prefix")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/api/v1/sessions/zzzzzzzzzzzz", nil), http.StatusBadRequest, "non-hex session prefix")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/api/v1/sessions/"+otherHash[:12], nil), http.StatusOK, "revoke second session")
}

func verifyBackupExport(t *testing.T, h *apiTestHarness) {
	t.Helper()

	// GET /backup/export without X-Who-CSRF: 1 must be rejected with 403.
	noCSRFExp := h.doJSON(http.MethodGet, "/api/v1/backup/export", nil)
	assertAPIStatus(t, noCSRFExp, http.StatusForbidden, "GET /backup/export without CSRF header")

	csrfHeaders := map[string]string{auth.CSRFHeader: "1"}

	// Export without secrets masks secret_key and webhook headers and does NOT audit secret export.
	expMasked := h.doJSONWithHeaders(http.MethodGet, "/api/v1/backup/export", nil, csrfHeaders)
	assertAPIStatus(t, expMasked, http.StatusOK, "GET /backup/export masked")
	if strings.Contains(expMasked.Body.String(), "bk-secret-key") || strings.Contains(expMasked.Body.String(), "wh-secret-val") {
		t.Fatalf("masked export leaked secrets: %s", expMasked.Body.String())
	}

	// Export with include_secrets=true reveals secrets AND writes an audit log entry.
	expFull := h.doJSONWithHeaders(http.MethodGet, "/api/v1/backup/export?include_secrets=true", nil, csrfHeaders)
	assertAPIStatus(t, expFull, http.StatusOK, "GET /backup/export include_secrets=true")
	var fullBackup storage.BackupPayload
	decodeAPIJSON(t, expFull, &fullBackup, "decode full backup")
	if len(fullBackup.Secrets) != 1 || fullBackup.Secrets[0].Credentials["secret_key"] != "bk-secret-key" {
		t.Fatalf("expected plaintext secret_key in include_secrets export, got %+v", fullBackup.Secrets)
	}
	if len(fullBackup.DDNS) != 1 || fullBackup.DDNS[0].Secret != "aws-bk" {
		t.Fatalf("expected DDNS referencing aws-bk in export, got %+v", fullBackup.DDNS)
	}
	if len(fullBackup.Webhooks) != 1 || fullBackup.Webhooks[0].Headers["X-Webhook-Key"] != "wh-secret-val" {
		t.Fatalf("expected plaintext webhook header in include_secrets export, got %+v", fullBackup.Webhooks)
	}

	// Masked export imported in merge mode preserves stored secret_key; replace mode strips it to "".
	var maskedBackup storage.BackupPayload
	decodeAPIJSON(t, expMasked, &maskedBackup, "decode masked backup")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/backup/import?mode=merge", maskedBackup), http.StatusOK, "POST /backup/import masked merge")
	expAfterMerge := h.doJSONWithHeaders(http.MethodGet, "/api/v1/backup/export?include_secrets=1", nil, csrfHeaders)
	assertAPIStatus(t, expAfterMerge, http.StatusOK, "GET /backup/export after merge")
	var afterMerge storage.BackupPayload
	decodeAPIJSON(t, expAfterMerge, &afterMerge, "decode export after masked merge")
	if len(afterMerge.Secrets) != 1 || afterMerge.Secrets[0].Credentials["secret_key"] != "bk-secret-key" {
		t.Fatalf("expected merge import of masked backup to preserve secret_key, got %+v", afterMerge.Secrets)
	}

	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/backup/import?mode=replace", maskedBackup), http.StatusOK, "POST /backup/import masked replace")
	secsAfterMasked := h.doJSON(http.MethodGet, "/api/v1/secrets", nil)
	var secItems struct {
		Items []testSecretDTO `json:"items"`
	}
	decodeAPIJSON(t, secsAfterMasked, &secItems, "decode GET /secrets after masked replace")
	if len(secItems.Items) != 1 || secItems.Items[0].Credentials["secret_key"] != "" {
		t.Fatalf("expected empty secret_key after structural masked replace, got %+v", secItems.Items)
	}
}

func verifyBackupImport(t *testing.T, h *apiTestHarness, dir string) {
	t.Helper()

	// Import in "merge" mode keeps router while adding mergedhost.
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/backup/import?mode=merge", map[string]any{
		"who": []map[string]any{
			{"iam": "mergedhost", "ip": "198.51.100.150"},
		},
	}), http.StatusOK, "POST /backup/import merge")
	if _, ok := h.srv.store.Get("router"); !ok {
		t.Fatal("expected merge import to preserve router in Store")
	}

	// Import in "replace" mode: clears router/mergedhost, loads nas into Store, writes touch file, and records ip_history source="import".
	importedTouch := filepath.Join(dir, "nas-imported.json")
	impRec := h.doJSON(http.MethodPost, "/api/v1/backup/import", map[string]any{
		"mode": "replace",
		"who": []map[string]any{
			{"iam": "nas", "ip": "198.51.100.200", "last_update": 1700000500},
		},
		"touch": []map[string]any{
			{"iam": "nas", "path": importedTouch},
		},
	})
	assertAPIStatus(t, impRec, http.StatusOK, "POST /backup/import replace")

	if _, stillHasRouter := h.srv.store.Get("router"); stillHasRouter {
		t.Fatal("expected replace import to clear previously persisted router from Store")
	}
	if nasIP, ok := h.srv.store.Get("nas"); !ok || nasIP != "198.51.100.200" {
		t.Fatalf("Store.Get(nas) after import = (%q, %v), want (198.51.100.200, true)", nasIP, ok)
	}
	nasTouch := readTouchRecord(t, importedTouch)
	if len(nasTouch.IP) != 1 || nasTouch.IP[0] != "198.51.100.200" {
		t.Fatalf("expected imported touch file written immediately, got %+v", nasTouch)
	}

	nasHist, _, err := h.db.QueryIPHistory(context.Background(), "nas", nil, 10, 0)
	if err != nil || len(nasHist) != 1 || nasHist[0].Source != "import" || nasHist[0].NewIP != "198.51.100.200" {
		t.Fatalf("expected import ip_history row for nas, got %+v (err=%v)", nasHist, err)
	}
}

func TestBackupImportStoreSyncAndHistoryDiffs(t *testing.T) {
	ctx := context.Background()
	h := newAPITestHarness(t, "", "")

	verifyMergeImportEmptyIPAndDuplicateDiffs(ctx, t, h)
	verifyReplaceImportWipesEphemerals(t, h)
}

func verifyMergeImportEmptyIPAndDuplicateDiffs(ctx context.Context, t *testing.T, h *apiTestHarness) {
	t.Helper()

	// Seed ephemeral entries in Store only (not in SQLite who_entries).
	h.srv.store.Set("foo", "203.0.113.99")
	h.srv.store.Set("ephemeral-survivor", "203.0.113.77")

	mergeRec := h.doJSON(http.MethodPost, "/api/v1/backup/import?mode=merge", map[string]any{
		"who": []map[string]any{
			{"iam": "foo"},
			{"iam": "dup", "ip": "198.51.100.10", "last_update": 1700000100},
			{"iam": "dup", "ip": "198.51.100.20", "last_update": 1700000200},
		},
	})
	assertAPIStatus(t, mergeRec, http.StatusOK, "POST /backup/import merge edge cases")

	if fooIP, ok := h.srv.store.Get("foo"); ok {
		t.Fatalf("expected empty-IP import to clear stale ephemeral Store entry for foo, got (%q, true)", fooIP)
	}
	if fooRow, err := h.db.GetWhoRecord(ctx, "foo"); err != nil || fooRow.IP != "" {
		t.Fatalf("expected persisted empty-IP who_entries row for foo, got %+v (err=%v)", fooRow, err)
	}
	if fooHist, _, err := h.db.QueryIPHistory(ctx, "foo", nil, 10, 0); err != nil || len(fooHist) != 0 {
		t.Fatalf("expected 0 ip_history rows for empty-IP foo import, got %+v (err=%v)", fooHist, err)
	}

	if dupIP, dupTS, ok := h.srv.store.GetRecord("dup"); !ok || dupIP != "198.51.100.20" || dupTS != 1700000200 {
		t.Fatalf("Store.GetRecord(dup) = (%q, %d, %v), want (198.51.100.20, 1700000200, true)", dupIP, dupTS, ok)
	}
	dupHist, _, err := h.db.QueryIPHistory(ctx, "dup", nil, 10, 0)
	if err != nil || len(dupHist) != 1 || dupHist[0].NewIP != "198.51.100.20" || dupHist[0].OldIP != "" {
		t.Fatalf("expected exactly 1 ip_history diff for duplicate imported iam dup, got %+v (err=%v)", dupHist, err)
	}
	if survIP, ok := h.srv.store.Get("ephemeral-survivor"); !ok || survIP != "203.0.113.77" {
		t.Fatalf("expected merge import to preserve unrelated ephemeral entry, got (%q, %v)", survIP, ok)
	}
}

func verifyReplaceImportWipesEphemerals(t *testing.T, h *apiTestHarness) {
	t.Helper()

	h.srv.store.Set("ephemeral-temp", "203.0.113.88")
	replaceRec := h.doJSON(http.MethodPost, "/api/v1/backup/import", map[string]any{
		"mode": "replace",
		"who": []map[string]any{
			{"iam": "fresh", "ip": "198.51.100.250", "last_update": 1700000900},
		},
	})
	assertAPIStatus(t, replaceRec, http.StatusOK, "POST /backup/import replace wipes ephemerals")

	for _, gone := range []string{"ephemeral-survivor", "ephemeral-temp", "dup", "foo"} {
		if gotIP, ok := h.srv.store.Get(gone); ok {
			t.Fatalf("expected replace import to wipe %q from Store, still got (%q, true)", gone, gotIP)
		}
	}
	if freshIP, ok := h.srv.store.Get("fresh"); !ok || freshIP != "198.51.100.250" {
		t.Fatalf("Store.Get(fresh) = (%q, %v), want (198.51.100.250, true)", freshIP, ok)
	}
}

func verifyAuditTrail(t *testing.T, h *apiTestHarness) {
	t.Helper()

	auditRec := h.doJSON(http.MethodGet, "/api/v1/audit-logs?limit=100", nil)
	assertAPIStatus(t, auditRec, http.StatusOK, "GET /audit-logs")
	var audits struct {
		Items []struct {
			ActorEmail string `json:"actorEmail"`
			Category   string `json:"category"`
			Action     string `json:"action"`
		} `json:"items"`
	}
	decodeAPIJSON(t, auditRec, &audits, "decode audit-logs")

	seenActions := map[string]bool{}
	for _, entry := range audits.Items {
		if entry.ActorEmail != testAdminEmail {
			t.Fatalf("expected actorEmail=%q on audit entry, got %+v", testAdminEmail, entry)
		}
		seenActions[entry.Action] = true
	}
	for _, wantAction := range []string{
		"record.create",
		"secret.create",
		"ddns.create",
		"webhook.create",
		"touch.create",
		"settings.update",
		"settings.prune",
		"session.revoke",
		"backup.export",
		"backup.import",
	} {
		if !seenActions[wantAction] {
			t.Errorf("missing expected audit action %q in %v", wantAction, seenActions)
		}
	}
}

func TestAdminAPIAuthAndBasePathGuards(t *testing.T) {
	// 1. Nil auth manager returns 503 JSON.
	nilAuthSrv := &Server{store: NewStore()}
	nilRec := httptest.NewRecorder()
	nilAuthSrv.AdminAPIHandler("").ServeHTTP(nilRec, httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil))
	assertAPIStatus(t, nilRec, http.StatusServiceUnavailable, "nil Server.auth")

	// 2. BasePath "/who" strips "/who/api/v1" and enforces RequireAdmin + CSRF + 404 JSON.
	h := newAPITestHarness(t, "/who", "")

	unauthRec := httptest.NewRecorder()
	h.mux.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/who/api/v1/overview", nil))
	assertAPIStatus(t, unauthRec, http.StatusUnauthorized, "unauthenticated /who/api/v1/overview")
	if gotCC := unauthRec.Header().Get("Cache-Control"); gotCC != "no-store" {
		t.Fatalf("expected Cache-Control=no-store on 401 response, got %q", gotCC)
	}

	noCSRFReq := httptest.NewRequest(http.MethodPost, "/who/api/v1/records", strings.NewReader(`{"iam":"x"}`))
	noCSRFReq.AddCookie(h.sessCookie)
	noCSRFRec := httptest.NewRecorder()
	h.mux.ServeHTTP(noCSRFRec, noCSRFReq)
	assertAPIStatus(t, noCSRFRec, http.StatusForbidden, "missing CSRF on /who/api/v1/records")
	if gotCC := noCSRFRec.Header().Get("Cache-Control"); gotCC != "no-store" {
		t.Fatalf("expected Cache-Control=no-store on 403 response, got %q", gotCC)
	}

	okRec := h.doJSON(http.MethodGet, "/who/api/v1/overview", nil)
	assertAPIStatus(t, okRec, http.StatusOK, "authenticated /who/api/v1/overview")
	for _, hdr := range []struct {
		key  string
		want string
	}{
		{"Cache-Control", "no-store"},
		{"X-Content-Type-Options", "nosniff"},
		{"X-Frame-Options", "DENY"},
		{"Referrer-Policy", "same-origin"},
	} {
		if got := okRec.Header().Get(hdr.key); got != hdr.want {
			t.Fatalf("GET /who/api/v1/overview header %s = %q, want %q", hdr.key, got, hdr.want)
		}
	}

	crossSiteRec := h.doJSONWithHeaders(http.MethodGet, "/who/api/v1/overview", nil, map[string]string{
		"Sec-Fetch-Site": "cross-site",
	})
	assertAPIStatus(t, crossSiteRec, http.StatusForbidden, "cross-site GET /who/api/v1/overview")
	if gotCC := crossSiteRec.Header().Get("Cache-Control"); gotCC != "no-store" {
		t.Fatalf("expected Cache-Control=no-store on cross-site 403, got %q", gotCC)
	}

	assertAPIStatus(t, h.doJSON(http.MethodGet, "/who/api/v1/nonexistent", nil), http.StatusNotFound, "unknown endpoint 404")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/who/api/v1/records/missing", nil), http.StatusNotFound, "missing record 404")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/who/api/v1/ddns/999", nil), http.StatusNotFound, "missing ddns 404")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/who/api/v1/webhooks/999", nil), http.StatusNotFound, "missing webhook 404")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/who/api/v1/touch/999", nil), http.StatusNotFound, "missing touch 404")
	assertAPIStatus(t, h.doJSON(http.MethodDelete, "/who/api/v1/sessions/deadbeef1234", nil), http.StatusNotFound, "missing session 404")

	verifyAPIValidationCases(t, h)
}

func verifyAPIValidationCases(t *testing.T, h *apiTestHarness) {
	t.Helper()

	secRec := h.doJSON(http.MethodPost, "/who/api/v1/secrets", map[string]any{
		"name":     "val-sec",
		"provider": "route53",
		"credentials": map[string]string{
			"access_key": "AKIAVAL",
			"secret_key": "val-secret",
		},
	})
	assertAPIStatus(t, secRec, http.StatusCreated, "seed validation secret")
	var valSec testSecretDTO
	decodeAPIJSON(t, secRec, &valSec, "decode validation secret")

	ddnsRec := h.doJSON(http.MethodPost, "/who/api/v1/ddns", map[string]any{
		"iam":      "a",
		"provider": "route53",
		"secretId": valSec.ID,
		"domain":   "ok.example.com",
		"zoneId":   "ZOK",
	})
	assertAPIStatus(t, ddnsRec, http.StatusCreated, "seed validation ddns")
	var valDDNS struct {
		ID int64 `json:"id"`
	}
	decodeAPIJSON(t, ddnsRec, &valDDNS, "decode validation ddns")
	putDDNSPath := fmt.Sprintf("/who/api/v1/ddns/%d", valDDNS.ID)

	badRequests := []struct {
		name    string
		method  string
		path    string
		body    any
		wantErr string
	}{
		{"iam with slash", http.MethodPost, "/who/api/v1/records", map[string]any{"iam": "bad/name"}, ""},
		{"alias with ip", http.MethodPost, "/who/api/v1/records", map[string]any{"iam": "al", "ip": "192.0.2.4", "alias": []string{"m1"}}, ""},
		{"empty alias slice", http.MethodPost, "/who/api/v1/records", map[string]any{"iam": "al", "isAlias": true, "alias": []string{}}, ""},
		{"ddns bad ipVersion", http.MethodPost, "/who/api/v1/ddns", map[string]any{"iam": "a", "secretId": valSec.ID, "domain": "d.example.com", "zoneId": "Z1", "ipVersion": "ipv5"}, "ipVersion must be"},
		{"ddns missing zoneId", http.MethodPost, "/who/api/v1/ddns", map[string]any{"iam": "a", "secretId": valSec.ID, "domain": "d.example.com"}, "zoneId is required"},
		{"ddns negative ttl", http.MethodPost, "/who/api/v1/ddns", map[string]any{"iam": "a", "secretId": valSec.ID, "domain": "d.example.com", "zoneId": "Z1", "ttl": -5}, "ttl must be >= 0"},
		{"ddns put missing secretId", http.MethodPut, putDDNSPath, map[string]any{"iam": "a", "domain": "d.example.com", "zoneId": "Z1"}, "secretId is required"},
		{"ddns put nonexistent secretId", http.MethodPut, putDDNSPath, map[string]any{"iam": "a", "secretId": 99999, "domain": "d.example.com", "zoneId": "Z1"}, "secret not found"},
		{"ddns bad path id", http.MethodPut, "/who/api/v1/ddns/abc", map[string]any{"iam": "a", "domain": "d.example.com", "zoneId": "Z1"}, ""},
		{"webhook bad method", http.MethodPost, "/who/api/v1/webhooks", map[string]any{"iam": "a", "url": "https://hooks.example.com", "method": "TRACE"}, ""},
		{"webhook empty header key", http.MethodPost, "/who/api/v1/webhooks", map[string]any{"iam": "a", "url": "https://hooks.example.com", "headers": map[string]string{"": "v"}}, ""},
		{"touch empty path", http.MethodPost, "/who/api/v1/touch", map[string]any{"iam": "a", "path": ""}, ""},
		{"settings negative retention", http.MethodPut, "/who/api/v1/settings", map[string]any{"accessLogRetentionDays": -1}, ""},
		{"backup bad mode", http.MethodPost, "/who/api/v1/backup/import", map[string]any{"mode": "invalid"}, ""},
		{"backup nested alias", http.MethodPost, "/who/api/v1/backup/import", map[string]any{
			"mode": "replace",
			"who": []map[string]any{
				{"iam": "a1", "alias": []string{"m1"}},
				{"iam": "a2", "alias": []string{"a1"}},
			},
		}, ""},
		{"backup invalid plain ip", http.MethodPost, "/who/api/v1/backup/import", map[string]any{
			"mode": "replace",
			"who":  []map[string]any{{"iam": "badip", "ip": "999.999.999.999"}},
		}, ""},
		{"backup ddns missing secret ref", http.MethodPost, "/who/api/v1/backup/import", map[string]any{
			"mode": "replace",
			"ddns": []map[string]any{{"iam": "a", "provider": "route53", "secret": "nonexistent", "domain": "d.example.com", "zone_id": "Z1"}},
		}, "unknown secret"},
	}

	for _, tc := range badRequests {
		rec := h.doJSON(tc.method, tc.path, tc.body)
		assertAPIStatus(t, rec, http.StatusBadRequest, tc.name)
		if tc.wantErr != "" {
			var errResp struct {
				Error string `json:"error"`
			}
			decodeAPIJSON(t, rec, &errResp, tc.name+" error")
			if !strings.Contains(errResp.Error, tc.wantErr) {
				t.Fatalf("%s: expected error containing %q, got %q", tc.name, tc.wantErr, errResp.Error)
			}
		}
	}

	for _, rng := range []string{"1h", "7d", "30d", "all"} {
		assertAPIStatus(t, h.doJSON(http.MethodGet, "/who/api/v1/access-logs?range="+rng+"&status=errors", nil), http.StatusOK, "access-logs range "+rng)
	}
}

func TestLogsAndHistoryStructuredAPI(t *testing.T) {
	ctx := context.Background()
	h := newAPITestHarness(t, "", "")

	nowMs := time.Now().UnixMilli()
	if err := h.db.BatchInsertAccessLogs(ctx, []storage.AccessLogEntry{
		{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       "/iam/alpha",
			IAM:        "alpha",
			ClientIP:   "198.51.100.1",
			ResultIP:   "198.51.100.1",
			StatusCode: http.StatusOK,
			Changed:    true,
			UserAgent:  "Mozilla/5.0 (X11; Linux x86_64, rv:120.0)",
			CreatedAt:  nowMs - 4000,
		},
		{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       "/iam/alpha",
			IAM:        "alpha",
			ClientIP:   "198.51.100.2",
			StatusCode: http.StatusUnauthorized,
			UserAgent:  "OpenWrt/23.05",
			CreatedAt:  nowMs - 3000,
		},
		{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       "/iam/beta",
			IAM:        "beta",
			ClientIP:   "198.51.100.3",
			StatusCode: http.StatusInternalServerError,
			UserAgent:  "curl/8.5.0",
			CreatedAt:  nowMs - 2000,
		},
		{
			Kind:       "whois",
			Method:     http.MethodGet,
			Path:       "/whois/beta",
			IAM:        "beta",
			ClientIP:   "203.0.113.9",
			StatusCode: http.StatusNotFound,
			UserAgent:  "curl/8.5.0",
			CreatedAt:  nowMs - 1000,
		},
	}); err != nil {
		t.Fatalf("BatchInsertAccessLogs: %v", err)
	}

	verifyAccessLogsStructuredHTTP(t, h)
	verifyAuditLogsStructuredHTTP(ctx, t, h, nowMs)
	verifyRecordHistoryPaginatedHTTP(ctx, t, h)
}

func verifyAccessLogsStructuredHTTP(t *testing.T, h *apiTestHarness) {
	t.Helper()

	verifyAccessLogsFilteredListHTTP(t, h)
	verifyAccessLogsTopHTTP(t, h)
}

func verifyAccessLogsFilteredListHTTP(t *testing.T, h *apiTestHarness) {
	t.Helper()

	rec := h.doJSON(http.MethodGet, "/api/v1/access-logs?endpoint=iam&status=4xx&status=5xx&page=1&pageSize=2&facets=1", nil)
	assertAPIStatus(t, rec, http.StatusOK, "GET /access-logs structured")

	var page struct {
		Items []struct {
			ID         int64  `json:"id"`
			Kind       string `json:"kind"`
			IAM        string `json:"iam"`
			StatusCode int    `json:"statusCode"`
		} `json:"items"`
		Total      int64               `json:"total"`
		Page       int                 `json:"page"`
		PageSize   int                 `json:"pageSize"`
		TotalPages int                 `json:"totalPages"`
		NextCursor int64               `json:"nextCursor"`
		Histogram  []map[string]any    `json:"histogram"`
		Facets     map[string][]string `json:"facets"`
	}
	decodeAPIJSON(t, rec, &page, "decode structured access-logs")
	if page.Total != 2 || page.Page != 1 || page.PageSize != 2 || page.TotalPages != 1 {
		t.Fatalf("unexpected pagination fields in access-logs: %+v", page)
	}
	if len(page.Items) != 2 || len(page.Histogram) == 0 {
		t.Fatalf("unexpected items/histogram in access-logs: %+v", page)
	}
	if len(page.Facets["iam"]) == 0 || len(page.Facets["status"]) == 0 || len(page.Facets["user-agent"]) == 0 {
		t.Fatalf("expected populated access-log facets, got %+v", page.Facets)
	}

	uaURL := "/api/v1/access-logs?userAgent=" + url.QueryEscape("Mozilla/5.0 (X11; Linux x86_64, rv:120.0)")
	uaRec := h.doJSON(http.MethodGet, uaURL, nil)
	assertAPIStatus(t, uaRec, http.StatusOK, "GET /access-logs comma userAgent")
	var uaPage struct {
		Total int64 `json:"total"`
	}
	decodeAPIJSON(t, uaRec, &uaPage, "decode comma userAgent")
	if uaPage.Total != 1 {
		t.Fatalf("expected exactly 1 row for comma-containing userAgent, got %d", uaPage.Total)
	}

	// Ensure TopItem.FilterKey / Facets key "user-agent" works as a query parameter.
	uaDashURL := "/api/v1/access-logs?user-agent=" + url.QueryEscape("OpenWrt/23.05")
	uaDashRec := h.doJSON(http.MethodGet, uaDashURL, nil)
	assertAPIStatus(t, uaDashRec, http.StatusOK, "GET /access-logs user-agent")
	var uaDashPage struct {
		Total int64 `json:"total"`
	}
	decodeAPIJSON(t, uaDashRec, &uaDashPage, "decode user-agent query")
	if uaDashPage.Total != 1 {
		t.Fatalf("expected exactly 1 row for user-agent=OpenWrt/23.05, got %d", uaDashPage.Total)
	}
}

func verifyAccessLogsTopHTTP(t *testing.T, h *apiTestHarness) {
	t.Helper()

	topRec := h.doJSON(http.MethodGet, "/api/v1/access-logs?view=top", nil)
	assertAPIStatus(t, topRec, http.StatusOK, "GET /access-logs?view=top")
	var topResp struct {
		Items      []any `json:"items"`
		Total      int64 `json:"total"`
		Page       int   `json:"page"`
		PageSize   int   `json:"pageSize"`
		TotalPages int   `json:"totalPages"`
		Top        *struct {
			Total  int64 `json:"total"`
			Groups map[string][]struct {
				Value       string  `json:"value"`
				Label       string  `json:"label"`
				FilterKey   string  `json:"filterKey"`
				FilterValue string  `json:"filterValue"`
				Count       int64   `json:"count"`
				Percent     float64 `json:"percent"`
			} `json:"groups"`
		} `json:"top"`
	}
	decodeAPIJSON(t, topRec, &topResp, "decode access-logs view=top")
	if len(topResp.Items) != 0 || topResp.Total != 4 || topResp.Top == nil || topResp.Top.Total != 4 {
		t.Fatalf("unexpected access-logs top payload: %+v", topResp)
	}
	if len(topResp.Top.Groups["endpoints"]) == 0 || topResp.Top.Groups["endpoints"][0].FilterKey != "endpoint" {
		t.Fatalf("unexpected access-logs top endpoints: %+v", topResp.Top.Groups["endpoints"])
	}
}

func verifyAuditLogsStructuredHTTP(ctx context.Context, t *testing.T, h *apiTestHarness, nowMs int64) {
	t.Helper()

	for _, entry := range []storage.AuditLogEntry{
		{ActorSub: testAdminSub, ActorEmail: testAdminEmail, Category: "record", Action: "record.create", Target: "alpha", IP: "198.51.100.1", Summary: "Created alpha", CreatedAt: nowMs - 2000},
		{ActorSub: testAdminSub, ActorEmail: testAdminEmail, Category: "ddns", Action: "ddns.create", Target: "alpha.example.com", IP: "198.51.100.1", Summary: "Created DDNS", CreatedAt: nowMs - 1000},
		{ActorSub: testAdminSub, ActorEmail: testAdminEmail, Category: "auth", Action: "login", Target: "session", IP: "198.51.100.2", Summary: "Logged in", CreatedAt: nowMs - 500},
	} {
		if err := h.db.InsertAuditLog(ctx, entry); err != nil {
			t.Fatalf("InsertAuditLog: %v", err)
		}
	}

	rec := h.doJSON(http.MethodGet, "/api/v1/audit-logs?range=24h&category=record&category=ddns&view=top&facets=1", nil)
	assertAPIStatus(t, rec, http.StatusOK, "GET /audit-logs structured top+facets")

	var resp struct {
		Items      []any `json:"items"`
		Total      int64 `json:"total"`
		Page       int   `json:"page"`
		PageSize   int   `json:"pageSize"`
		TotalPages int   `json:"totalPages"`
		NextCursor int64 `json:"nextCursor"`
		Top        *struct {
			Total  int64 `json:"total"`
			Groups map[string][]struct {
				Value       string  `json:"value"`
				FilterKey   string  `json:"filterKey"`
				FilterValue string  `json:"filterValue"`
				Count       int64   `json:"count"`
				Percent     float64 `json:"percent"`
			} `json:"groups"`
		} `json:"top"`
		Facets map[string][]string `json:"facets"`
	}
	decodeAPIJSON(t, rec, &resp, "decode audit-logs structured")
	if len(resp.Items) != 0 || resp.Total != 2 || resp.Top == nil || resp.Top.Total != 2 {
		t.Fatalf("unexpected audit-logs structured response: %+v", resp)
	}
	if len(resp.Top.Groups["categories"]) != 2 || len(resp.Facets["action"]) < 3 {
		t.Fatalf("unexpected audit-logs top/facets: top=%+v facets=%+v", resp.Top, resp.Facets)
	}
}

func verifyRecordHistoryPaginatedHTTP(ctx context.Context, t *testing.T, h *apiTestHarness) {
	t.Helper()

	for i := range 2 {
		if _, err := h.db.RecordIPChange(ctx, storage.IPHistoryEntry{
			IAM:       "hist-node",
			OldIP:     fmt.Sprintf("198.51.100.%d", i),
			NewIP:     fmt.Sprintf("198.51.100.%d", i+1),
			Source:    "iam",
			CreatedAt: int64(1700002000 + i*10),
		}); err != nil {
			t.Fatalf("RecordIPChange: %v", err)
		}
	}

	rec := h.doJSON(http.MethodGet, "/api/v1/records/hist-node/history?page=1&pageSize=1", nil)
	assertAPIStatus(t, rec, http.StatusOK, "GET /records/hist-node/history paginated")

	var page struct {
		Items      []any `json:"items"`
		Total      int64 `json:"total"`
		Page       int   `json:"page"`
		PageSize   int   `json:"pageSize"`
		TotalPages int   `json:"totalPages"`
		NextCursor int64 `json:"nextCursor"`
	}
	decodeAPIJSON(t, rec, &page, "decode record history paginated")
	if page.Total != 2 || page.Page != 1 || page.PageSize != 1 || page.TotalPages != 2 || len(page.Items) != 1 || page.NextCursor == 0 {
		t.Fatalf("unexpected paginated record history response: %+v", page)
	}
}

func TestAPIIPHistoryFilteredAndDeliveryLogs(t *testing.T) {
	ctx := context.Background()
	h := newAPITestHarness(t, "", "")

	histAID, histBID, histBSec := seedIPHistoryAndDeliveryFixture(ctx, t, h)
	verifyIPHistoryFilteredHTTP(t, h, histAID, histBID, histBSec)
	verifyDeliveryLogsHTTP(t, h)
}

func seedIPHistoryAndDeliveryFixture(
	ctx context.Context,
	t *testing.T,
	h *apiTestHarness,
) (histAID, histBID, histBSec int64) {
	t.Helper()

	// Seed alias all-nodes -> [node-a, node-b] (without initial IPs so ip_history contains only the 2 seeded transitions).
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam": "node-a",
	}), http.StatusCreated, "create node-a")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam": "node-b",
	}), http.StatusCreated, "create node-b")
	assertAPIStatus(t, h.doJSON(http.MethodPost, "/api/v1/records", map[string]any{
		"iam":     "all-nodes",
		"isAlias": true,
		"alias":   []string{"node-a", "node-b"},
	}), http.StatusCreated, "create all-nodes alias")

	nowSec := time.Now().Unix()
	histASec := nowSec - 3600
	histBSec = nowSec - 60

	var err error
	histAID, err = h.db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "node-a",
		OldIP:     "198.51.100.1",
		NewIP:     "203.0.113.10",
		Source:    "iam",
		ClientIP:  "203.0.113.10",
		CreatedAt: histASec,
	})
	if err != nil {
		t.Fatalf("RecordIPChange node-a: %v", err)
	}
	histBID, err = h.db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "node-b",
		OldIP:     "198.51.100.2",
		NewIP:     "203.0.113.20",
		Source:    "manual",
		ClientIP:  "198.51.100.42",
		CreatedAt: histBSec,
	})
	if err != nil {
		t.Fatalf("RecordIPChange node-b: %v", err)
	}

	// Linked deliveries: histA has pure ok; histB has mixed ok + error; plus standalone webhook error.
	for _, dl := range []storage.DeliveryLogEntry{
		{
			HistoryID:  histAID,
			IAM:        "node-a",
			Kind:       "ddns",
			TargetID:   1,
			Target:     "a.example.org",
			Status:     "ok",
			HTTPStatus: http.StatusOK,
			DurationMs: 42,
			CreatedAt:  histASec*1000 + 100,
		},
		{
			HistoryID:  histBID,
			IAM:        "node-b",
			Kind:       "ddns",
			TargetID:   2,
			Target:     "b.example.org",
			Status:     "ok",
			HTTPStatus: http.StatusOK,
			DurationMs: 35,
			CreatedAt:  histBSec*1000 + 100,
		},
		{
			HistoryID:  histBID,
			IAM:        "node-b",
			Kind:       "touch",
			TargetID:   3,
			Target:     "/var/run/node-b.json",
			Status:     "error",
			DurationMs: 5,
			Error:      "permission denied",
			CreatedAt:  histBSec*1000 + 200,
		},
		{
			HistoryID:  0,
			IAM:        "node-a",
			Kind:       "webhook",
			TargetID:   4,
			Target:     "https://hooks.example.org/notify",
			Status:     "error",
			DurationMs: 1500,
			Error:      "timeout",
			CreatedAt:  nowSec*1000 - 5000,
		},
	} {
		if insErr := h.db.InsertDeliveryLog(ctx, dl); insErr != nil {
			t.Fatalf("InsertDeliveryLog: %v", insErr)
		}
	}

	return histAID, histBID, histBSec
}

func verifyIPHistoryFilteredHTTP(t *testing.T, h *apiTestHarness, histAID, histBID, histBSec int64) {
	t.Helper()

	// 1. Backward-compatible alias expansion on GET /api/v1/ip-history?iam=all-nodes&page=1&pageSize=10
	aliasRec := h.doJSON(http.MethodGet, "/api/v1/ip-history?iam=all-nodes&page=1&pageSize=10", nil)
	assertAPIStatus(t, aliasRec, http.StatusOK, "GET /ip-history?iam=all-nodes")
	var aliasPage IPHistoryPageDTO
	decodeAPIJSON(t, aliasRec, &aliasPage, "decode alias ip-history")
	if aliasPage.Total != 2 || len(aliasPage.Items) != 2 || aliasPage.Page != 1 || aliasPage.PageSize != 10 {
		t.Fatalf("expected 2 member transitions for alias all-nodes, got %+v", aliasPage)
	}

	// 2. Delivery filter & facets on GET /api/v1/ip-history?delivery=ok&facets=1
	okRec := h.doJSON(http.MethodGet, "/api/v1/ip-history?delivery=ok&facets=1", nil)
	assertAPIStatus(t, okRec, http.StatusOK, "GET /ip-history?delivery=ok&facets=1")
	var okPage IPHistoryPageDTO
	decodeAPIJSON(t, okRec, &okPage, "decode ip-history delivery=ok")
	if okPage.Total != 1 || len(okPage.Items) != 1 || okPage.Items[0].ID != histAID {
		t.Fatalf("expected only pure-ok transition (%d), got %+v", histAID, okPage)
	}
	if len(okPage.Facets["iam"]) == 0 {
		t.Fatalf("expected non-empty facets.iam on ip-history, got %+v", okPage.Facets)
	}

	// 3. Top view on GET /api/v1/ip-history?view=top
	histTopRec := h.doJSON(http.MethodGet, "/api/v1/ip-history?view=top", nil)
	assertAPIStatus(t, histTopRec, http.StatusOK, "GET /ip-history?view=top")
	var histTopPage IPHistoryPageDTO
	decodeAPIJSON(t, histTopRec, &histTopPage, "decode ip-history view=top")
	if histTopPage.Top == nil || histTopPage.Top.Total <= 0 {
		t.Fatalf("expected ip-history top.total > 0, got %+v", histTopPage.Top)
	}
	for _, groupKey := range []string{"iams", "sources", "newIps", "clientIps"} {
		if len(histTopPage.Top.Groups[groupKey]) == 0 {
			t.Fatalf("expected non-empty ip-history top.groups.%s, got %+v", groupKey, histTopPage.Top.Groups)
		}
	}

	// 4. Millisecond window against Unix-second ip_history rows: GET /api/v1/ip-history?from=<ms>&to=<ms>
	winURL := fmt.Sprintf("/api/v1/ip-history?from=%d&to=%d", (histBSec-10)*1000, (histBSec+10)*1000)
	winRec := h.doJSON(http.MethodGet, winURL, nil)
	assertAPIStatus(t, winRec, http.StatusOK, "GET /ip-history?from&to")
	var winPage IPHistoryPageDTO
	decodeAPIJSON(t, winRec, &winPage, "decode ip-history time window")
	if winPage.Total != 1 || len(winPage.Items) != 1 || winPage.Items[0].ID != histBID {
		t.Fatalf("expected only histB (%d) inside millisecond window, got %+v", histBID, winPage)
	}
}

func verifyDeliveryLogsHTTP(t *testing.T, h *apiTestHarness) {
	t.Helper()

	// 5. GET /api/v1/delivery-logs?facets=1: linked rows have oldIp/newIp/source, standalone omits them, facets populated.
	dlRec := h.doJSON(http.MethodGet, "/api/v1/delivery-logs?facets=1", nil)
	assertAPIStatus(t, dlRec, http.StatusOK, "GET /delivery-logs?facets=1")
	var dlRaw struct {
		Items  []map[string]any    `json:"items"`
		Total  int64               `json:"total"`
		Facets map[string][]string `json:"facets"`
	}
	decodeAPIJSON(t, dlRec, &dlRaw, "decode delivery-logs raw")
	if dlRaw.Total != 4 || len(dlRaw.Items) != 4 {
		t.Fatalf("expected 4 delivery logs, got total=%d items=%d", dlRaw.Total, len(dlRaw.Items))
	}
	if len(dlRaw.Facets["iam"]) == 0 || len(dlRaw.Facets["target"]) == 0 {
		t.Fatalf("expected populated facets.iam and facets.target, got %+v", dlRaw.Facets)
	}
	assertDeliveryLogJoinFields(t, dlRaw.Items)

	// 6. GET /api/v1/delivery-logs?trigger=manual&status=error returns only standalone webhook error row.
	manualRec := h.doJSON(http.MethodGet, "/api/v1/delivery-logs?trigger=manual&status=error", nil)
	assertAPIStatus(t, manualRec, http.StatusOK, "GET /delivery-logs?trigger=manual&status=error")
	var manualPage DeliveryLogPageDTO
	decodeAPIJSON(t, manualRec, &manualPage, "decode delivery-logs manual error")
	if manualPage.Total != 1 || len(manualPage.Items) != 1 ||
		manualPage.Items[0].HistoryID != 0 ||
		manualPage.Items[0].Kind != "webhook" ||
		manualPage.Items[0].Status != "error" ||
		manualPage.Items[0].Error != "timeout" {
		t.Fatalf("expected single standalone webhook error row, got %+v", manualPage)
	}

	// 7. GET /api/v1/delivery-logs?view=top returns top.groups with targets, iams, kinds, statuses.
	dlTopRec := h.doJSON(http.MethodGet, "/api/v1/delivery-logs?view=top", nil)
	assertAPIStatus(t, dlTopRec, http.StatusOK, "GET /delivery-logs?view=top")
	var dlTopPage DeliveryLogPageDTO
	decodeAPIJSON(t, dlTopRec, &dlTopPage, "decode delivery-logs view=top")
	if dlTopPage.Top == nil || dlTopPage.Top.Total != 4 {
		t.Fatalf("expected delivery-logs top.total == 4, got %+v", dlTopPage.Top)
	}
	for _, groupKey := range []string{"targets", "iams", "kinds", "statuses"} {
		if len(dlTopPage.Top.Groups[groupKey]) == 0 {
			t.Fatalf("expected non-empty delivery-logs top.groups.%s, got %+v", groupKey, dlTopPage.Top.Groups)
		}
	}

	// 8. Unauthenticated GET /api/v1/delivery-logs returns 401.
	unauthRec := httptest.NewRecorder()
	h.mux.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/api/v1/delivery-logs", nil))
	assertAPIStatus(t, unauthRec, http.StatusUnauthorized, "unauthenticated GET /api/v1/delivery-logs")
}

func assertDeliveryLogJoinFields(t *testing.T, items []map[string]any) {
	t.Helper()

	var sawLinked, sawStandalone bool
	for _, it := range items {
		hid, _ := it["historyId"].(float64)
		if hid == 0 {
			sawStandalone = true
			for _, omittedKey := range []string{"oldIp", "newIp", "source"} {
				if _, exists := it[omittedKey]; exists {
					t.Fatalf("expected %s to be omitted on standalone delivery row, got %+v", omittedKey, it)
				}
			}
			continue
		}
		sawLinked = true
		for _, reqKey := range []string{"oldIp", "newIp", "source"} {
			if val, _ := it[reqKey].(string); val == "" {
				t.Fatalf("expected non-empty %s on linked delivery row, got %+v", reqKey, it)
			}
		}
	}
	if !sawLinked || !sawStandalone {
		t.Fatalf("expected both linked and standalone delivery rows, sawLinked=%v sawStandalone=%v", sawLinked, sawStandalone)
	}
}

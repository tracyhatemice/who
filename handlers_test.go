package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tracyhatemice/who/internal/storage"
)

// waitFor polls cond until it returns true or the timeout expires.
func waitFor(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

func doIam(srv *Server, name, ip string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "/iam/"+name+"/"+ip, nil)
	r.SetPathValue("name", name)
	r.SetPathValue("ip", ip)
	w := httptest.NewRecorder()
	srv.iamHandler(w, r)
	return w
}

func TestIamHandlerWritesBackLastUpdate(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.json")
	cfg := &Config{Who: []WhoEntry{{IAM: "alice", IP: "203.0.113.50"}}}
	srv := &Server{
		store:      NewStore(),
		configPath: configPath,
		whoNames:   map[string]bool{"alice": true},
		aliases:    map[string][]string{},
		config:     cfg,
	}
	srv.store.Load("alice", "203.0.113.50", 0)

	before := time.Now().Unix()
	doIam(srv, "alice", "198.51.100.7")

	ok := waitFor(t, 2*time.Second, func() bool {
		loaded, err := LoadConfig(configPath)
		if err != nil || len(loaded.Who) == 0 {
			return false
		}
		return loaded.Who[0].IP == "198.51.100.7" && loaded.Who[0].LastUpdate >= before
	})
	if !ok {
		loaded, _ := LoadConfig(configPath)
		t.Errorf("config not written back with ip and last_update, got: %+v", loaded)
	}
}

func TestIamHandlerRewritesTouchFileOnChange(t *testing.T) {
	touchPath := filepath.Join(t.TempDir(), "alice.json")
	srv := &Server{
		store:   NewStore(),
		aliases: map[string][]string{},
		touch:   []TouchEntry{{IAM: "alice", Path: touchPath}},
	}

	doIam(srv, "alice", "198.51.100.7")

	ok := waitFor(t, 2*time.Second, func() bool {
		if _, err := os.Stat(touchPath); err != nil {
			return false
		}
		rec := readTouchRecord(t, touchPath)
		return rec.IAM == "alice" && len(rec.IP) == 1 &&
			rec.IP[0] == "198.51.100.7" && rec.LastUpdate > 0
	})
	if !ok {
		t.Error("touch file not written after IP change")
	}
}

func TestIamHandlerRewritesAliasTouchFileOnMemberChange(t *testing.T) {
	touchPath := filepath.Join(t.TempDir(), "julia.json")
	srv := &Server{
		store:   NewStore(),
		aliases: map[string][]string{"julia": {"juliav4", "juliav6"}},
		touch:   []TouchEntry{{IAM: "julia", Path: touchPath}},
	}
	srv.store.Load("juliav6", "2001:db8::1", 100)

	doIam(srv, "juliav4", "198.51.100.7")

	ok := waitFor(t, 2*time.Second, func() bool {
		if _, err := os.Stat(touchPath); err != nil {
			return false
		}
		rec := readTouchRecord(t, touchPath)
		return rec.IAM == "julia" && len(rec.IP) == 2
	})
	if !ok {
		t.Error("alias touch file not written after member IP change")
	}
}

func TestIamHandlerDoesNotTouchWhenIPUnchanged(t *testing.T) {
	touchPath := filepath.Join(t.TempDir(), "alice.json")
	srv := &Server{
		store:   NewStore(),
		aliases: map[string][]string{},
		touch:   []TouchEntry{{IAM: "alice", Path: touchPath}},
	}
	srv.store.Load("alice", "198.51.100.7", 100)

	doIam(srv, "alice", "198.51.100.7")

	if waitFor(t, 200*time.Millisecond, func() bool {
		_, err := os.Stat(touchPath)
		return err == nil
	}) {
		t.Error("touch file should not be written when IP is unchanged")
	}
}

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func assertTokenAccessLogsSanitized(t *testing.T, db *storage.DB, secretToken, verboseLog string) {
	t.Helper()
	ctx := context.Background()

	page, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{IAM: "alice", Limit: 50})
	if err != nil {
		t.Fatalf("QueryAccessLogs: %v", err)
	}
	foundCleanQueryPath := false
	for _, item := range page.Items {
		if strings.Contains(item.Path, "token") || strings.Contains(item.Path, "?") {
			t.Fatalf("access log path leaked query string: %q", item.Path)
		}
		if item.StatusCode >= http.StatusBadRequest && item.ResultIP != "" {
			t.Fatalf("expected empty ResultIP on 4xx entry, got %q", item.ResultIP)
		}
		if item.Path == "/iam/alice" && item.StatusCode == http.StatusOK {
			foundCleanQueryPath = true
			if item.ResultIP != "198.51.100.25" || !item.Changed {
				t.Fatalf("unexpected access log item for /iam/alice: %+v", item)
			}
		}
	}
	if !foundCleanQueryPath {
		t.Fatalf("expected logged entry with Path == \"/iam/alice\" and 200 status, got %+v", page.Items)
	}

	leaked, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Query: secretToken, Limit: 50})
	if err != nil || len(leaked.Items) != 0 {
		t.Fatalf("secret token leaked into access_logs (err=%v): %+v", err, leaked.Items)
	}
	if strings.Contains(verboseLog, secretToken) || strings.Contains(verboseLog, "wrong-tok") {
		t.Fatalf("verbose stdout log leaked query token:\n%s", verboseLog)
	}
}

func TestIamHandlerRejectsInvalidTokenAndAcceptsValidToken(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)

	const secretToken = "s3cr3t-tok"
	if err := db.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM:       "alice",
		IP:        "203.0.113.1",
		TokenHash: sha256Hex(secretToken),
	}); err != nil {
		t.Fatalf("UpsertWhoRecord alice: %v", err)
	}
	if err := db.UpsertWhoRecord(ctx, storage.WhoRecord{IAM: "openhost"}); err != nil {
		t.Fatalf("UpsertWhoRecord openhost: %v", err)
	}

	var logBuf bytes.Buffer
	origOut := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origOut) })

	srv := &Server{db: db, store: NewStore(), accessLog: logger, verbose: true}
	if err := srv.ReloadFromDB(ctx); err != nil {
		t.Fatalf("ReloadFromDB: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /iam/{name}", srv.WrapPublic("iam", srv.iamHandler))
	mux.HandleFunc("GET /iam/{name}/{ip}", srv.WrapPublic("iam", srv.iamHandler))

	sendReq := func(target string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("X-Forwarded-For", "198.51.100.25")
		req.Header.Set("User-Agent", "who-token-test/1.0")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range []struct {
		name    string
		target  string
		headers map[string]string
	}{
		{name: "missing token", target: "/iam/alice/198.51.100.2"},
		{name: "wrong bearer", target: "/iam/alice/198.51.100.2", headers: map[string]string{"Authorization": "Bearer wrong-tok"}},
		{name: "wrong x-who-token", target: "/iam/alice/198.51.100.2", headers: map[string]string{"X-Who-Token": "wrong-tok"}},
		{name: "wrong query token", target: "/iam/alice?token=wrong-tok"},
	} {
		if res := sendReq(tc.target, tc.headers); res.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status = %d, want 401 (body=%q)", tc.name, res.Code, res.Body.String())
		}
	}

	if gotIP, _ := srv.store.Get("alice"); gotIP != "203.0.113.1" {
		t.Fatalf("alice IP changed after unauthorized requests: got %q, want 203.0.113.1", gotIP)
	}

	for _, tc := range []struct {
		name    string
		target  string
		headers map[string]string
		wantIP  string
	}{
		{name: "valid bearer", target: "/iam/alice/198.51.100.10", headers: map[string]string{"Authorization": "Bearer " + secretToken}, wantIP: "198.51.100.10"},
		{name: "valid x-who-token", target: "/iam/alice/198.51.100.11", headers: map[string]string{"X-Who-Token": secretToken}, wantIP: "198.51.100.11"},
		{name: "valid query token", target: "/iam/alice?token=" + secretToken, wantIP: "198.51.100.25"},
		{name: "openhost without token", target: "/iam/openhost/198.51.100.99", wantIP: "198.51.100.99"},
	} {
		res := sendReq(tc.target, tc.headers)
		if res.Code != http.StatusOK || strings.TrimSpace(res.Body.String()) != tc.wantIP {
			t.Fatalf("%s: status=%d body=%q, want 200 %q", tc.name, res.Code, res.Body.String(), tc.wantIP)
		}
	}

	if err := logger.Close(ctx); err != nil {
		t.Fatalf("logger.Close: %v", err)
	}
	assertTokenAccessLogsSanitized(t, db, secretToken, logBuf.String())
}

func seedAliceIntegrations(t *testing.T, db *storage.DB, whURL, touchPath string) {
	t.Helper()
	ctx := context.Background()

	if err := db.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM:        "alice",
		IP:         "203.0.113.50",
		LastUpdate: 1000,
	}); err != nil {
		t.Fatalf("UpsertWhoRecord: %v", err)
	}
	sec, err := db.CreateDDNSSecret(ctx, storage.DDNSSecret{
		Name:     "r53-test",
		Provider: "route53",
		Credentials: map[string]string{
			"access_key": "AKIATEST",
			"secret_key": "SECRETTEST",
		},
	})
	if err != nil {
		t.Fatalf("CreateDDNSSecret: %v", err)
	}
	if _, err := db.CreateDDNSRecord(ctx, storage.DDNSRecord{
		IAM:       "alice",
		Provider:  "route53",
		SecretID:  sec.ID,
		Domain:    "alice.example.com",
		IPVersion: "ipv4",
		ZoneID:    "ZTEST123",
		TTL:       120,
		Enabled:   true,
	}); err != nil {
		t.Fatalf("CreateDDNSRecord: %v", err)
	}
	if _, err := db.CreateWebhookRecord(ctx, storage.WebhookRecord{
		IAM:     "alice",
		URL:     whURL,
		Method:  http.MethodPost,
		Enabled: true,
	}); err != nil {
		t.Fatalf("CreateWebhookRecord: %v", err)
	}
	if _, err := db.CreateTouchRecord(ctx, storage.TouchRecordRow{
		IAM:     "alice",
		Path:    touchPath,
		Enabled: true,
	}); err != nil {
		t.Fatalf("CreateTouchRecord: %v", err)
	}
}

func assertAllThreeDeliveriesOK(t *testing.T, deliveries []storage.DeliveryLogEntry) {
	t.Helper()
	seenKinds := map[string]string{}
	for _, d := range deliveries {
		seenKinds[d.Kind] = d.Status
	}
	for _, wantKind := range []string{"touch", "ddns", "webhook"} {
		if seenKinds[wantKind] != "ok" {
			t.Errorf("delivery kind %q status = %q, want ok (deliveries=%+v)", wantKind, seenKinds[wantKind], deliveries)
		}
	}
}

func waitForAliceHistoryDeliveries(t *testing.T, db *storage.DB, wantCount int) []storage.IPHistoryWithDeliveries {
	t.Helper()
	ctx := context.Background()
	var items []storage.IPHistoryWithDeliveries
	ok := waitFor(t, 3*time.Second, func() bool {
		var err error
		items, _, err = db.QueryIPHistory(ctx, "alice", nil, 10, 0)
		return err == nil && len(items) == wantCount && len(items[0].Deliveries) == 3
	})
	if !ok {
		t.Fatalf("timed out waiting for %d ip_history entries with 3 deliveries, got: %+v", wantCount, items)
	}
	return items
}

func TestIamHandlerRecordsIPHistoryAndDeliveriesInDB(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)

	r53Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintln(w, `<ChangeResourceRecordSetsResponse/>`)
	}))
	defer r53Srv.Close()

	whSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	defer whSrv.Close()

	touchPath := filepath.Join(t.TempDir(), "alice.json")
	seedAliceIntegrations(t, db, whSrv.URL, touchPath)

	srv := &Server{
		db:           db,
		store:        NewStore(),
		ddnsEndpoint: r53Srv.URL,
	}
	if err := srv.ReloadFromDB(ctx); err != nil {
		t.Fatalf("ReloadFromDB: %v", err)
	}

	if preIP, ok := srv.store.Get("alice"); !ok || preIP != "203.0.113.50" {
		t.Fatalf("expected ReloadFromDB to preload alice=203.0.113.50, got %q (%v)", preIP, ok)
	}

	req := httptest.NewRequest(http.MethodGet, "/iam/alice/198.51.100.7", nil)
	req.SetPathValue("name", "alice")
	req.SetPathValue("ip", "198.51.100.7")
	req.Header.Set("X-Forwarded-For", "192.0.2.55")
	rec := httptest.NewRecorder()
	srv.iamHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("iamHandler status = %d, want 200", rec.Code)
	}

	whoRec, err := db.GetWhoRecord(ctx, "alice")
	if err != nil || whoRec.IP != "198.51.100.7" || whoRec.LastUpdate <= 1000 {
		t.Fatalf("who_entries not updated (err=%v): %+v", err, whoRec)
	}

	hist := waitForAliceHistoryDeliveries(t, db, 1)
	h := hist[0]
	if h.OldIP != "203.0.113.50" || h.NewIP != "198.51.100.7" || h.Source != "iam" || h.ClientIP != "192.0.2.55" {
		t.Fatalf("unexpected ip_history entry: %+v", h)
	}
	assertAllThreeDeliveriesOK(t, h.Deliveries)

	// Verify TriggerManualSync records a "sync" history row and re-triggers deliveries.
	syncHistID, err := srv.TriggerManualSync(ctx, "alice", "sync", "192.0.2.99")
	if err != nil || syncHistID <= 0 {
		t.Fatalf("TriggerManualSync = (%d, %v), want (>0, nil)", syncHistID, err)
	}
	syncItems := waitForAliceHistoryDeliveries(t, db, 2)
	if syncItems[0].ID != syncHistID || syncItems[0].Source != "sync" {
		t.Fatalf("expected newest history item to be sync %d, got %+v", syncHistID, syncItems[0])
	}
	assertAllThreeDeliveriesOK(t, syncItems[0].Deliveries)
}

func TestEphemeralIamRecordRemainsInMemoryOnly(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)

	if err := db.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM: "alice",
		IP:  "203.0.113.50",
	}); err != nil {
		t.Fatalf("UpsertWhoRecord: %v", err)
	}

	srv := &Server{
		db:    db,
		store: NewStore(),
	}
	if err := srv.ReloadFromDB(ctx); err != nil {
		t.Fatalf("ReloadFromDB: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/iam/ephem/198.51.100.9", nil)
	req.SetPathValue("name", "ephem")
	req.SetPathValue("ip", "198.51.100.9")
	req.Header.Set("X-Real-Ip", "192.0.2.77")
	rec := httptest.NewRecorder()
	srv.iamHandler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("iamHandler status = %d, want 200", rec.Code)
	}

	if gotIP, ok := srv.store.Get("ephem"); !ok || gotIP != "198.51.100.9" {
		t.Fatalf("Store.Get(ephem) = (%q, %v), want (198.51.100.9, true)", gotIP, ok)
	}

	if _, err := db.GetWhoRecord(ctx, "ephem"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("expected ErrNotFound in who_entries for ephem, got %v", err)
	}

	hist, _, err := db.QueryIPHistory(ctx, "ephem", nil, 10, 0)
	if err != nil {
		t.Fatalf("QueryIPHistory: %v", err)
	}
	if len(hist) != 1 || hist[0].OldIP != "" || hist[0].NewIP != "198.51.100.9" || hist[0].ClientIP != "192.0.2.77" {
		t.Fatalf("unexpected ip_history for ephem: %+v", hist)
	}

	// ReloadFromDB must keep existing ephemeral entries in memory.
	if err := srv.ReloadFromDB(ctx); err != nil {
		t.Fatalf("second ReloadFromDB: %v", err)
	}
	if gotIP, ok := srv.store.Get("ephem"); !ok || gotIP != "198.51.100.9" {
		t.Fatalf("ephem lost after ReloadFromDB: (%q, %v)", gotIP, ok)
	}
}

func TestWrapPublicRecordsWhoamiWhoisAndConcurrentReload(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)

	if err := db.UpsertWhoRecord(ctx, storage.WhoRecord{IAM: "v4", IP: "198.51.100.1"}); err != nil {
		t.Fatalf("UpsertWhoRecord v4: %v", err)
	}
	if err := db.UpsertWhoRecord(ctx, storage.WhoRecord{IAM: "v6", IP: "2001:db8::1"}); err != nil {
		t.Fatalf("UpsertWhoRecord v6: %v", err)
	}
	if err := db.UpsertWhoRecord(ctx, storage.WhoRecord{IAM: "dual", IsAlias: true, Alias: []string{"v4", "v6"}}); err != nil {
		t.Fatalf("UpsertWhoRecord dual: %v", err)
	}

	srv := &Server{
		db:        db,
		store:     NewStore(),
		accessLog: logger,
	}
	if err := srv.ReloadFromDB(ctx); err != nil {
		t.Fatalf("ReloadFromDB: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /whoami", srv.WrapPublic("whoami", srv.whoamiHandler))
	mux.HandleFunc("GET /whoami/headers", srv.WrapPublic("whoami_headers", srv.whoamiHeadersHandler))
	mux.HandleFunc("GET /iam/{name}/{ip}", srv.WrapPublic("iam", srv.iamHandler))
	mux.HandleFunc("GET /whois/{name}", srv.WrapPublic("whois", srv.whoisHandler))

	for _, target := range []string{"/whoami", "/whoami/headers", "/whois/dual", "/whois/unknown"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("X-Real-Ip", "203.0.113.77")
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
	}

	runConcurrentReloadWhoisIam(t, srv, mux)

	if err := logger.Close(ctx); err != nil {
		t.Fatalf("logger.Close: %v", err)
	}

	hdrLogs, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Kind: "whoami_headers", Limit: 10})
	if err != nil || len(hdrLogs.Items) != 1 || hdrLogs.Items[0].ResultIP != "" {
		t.Fatalf("expected whoami_headers ResultIP empty, got %+v (err=%v)", hdrLogs.Items, err)
	}

	whoisLogs, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Kind: "whois", IAM: "dual", Limit: 200})
	if err != nil || len(whoisLogs.Items) == 0 {
		t.Fatalf("expected alias whois logs, got %+v (err=%v)", whoisLogs.Items, err)
	}
	oldestWhois := whoisLogs.Items[len(whoisLogs.Items)-1]
	if oldestWhois.ResultIP != "198.51.100.1,2001:db8::1" {
		t.Fatalf("expected initial alias whois ResultIP '198.51.100.1,2001:db8::1', got %+v", oldestWhois)
	}
}

func runConcurrentReloadWhoisIam(t *testing.T, srv *Server, mux *http.ServeMux) {
	t.Helper()
	ctx := context.Background()

	var wg sync.WaitGroup
	for i := range 9 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for step := range 15 {
				switch id % 3 {
				case 0:
					_ = srv.ReloadFromDB(ctx)
				case 1:
					req := httptest.NewRequest(http.MethodGet, "/whois/dual", nil)
					rec := httptest.NewRecorder()
					mux.ServeHTTP(rec, req)
				default:
					octet := (id*20+step)%250 + 2
					target := fmt.Sprintf("/iam/v4/198.51.100.%d", octet)
					req := httptest.NewRequest(http.MethodGet, target, nil)
					req.Header.Set("X-Real-Ip", "192.0.2.88")
					rec := httptest.NewRecorder()
					mux.ServeHTTP(rec, req)
				}
			}
		}(i)
	}
	wg.Wait()

	storeIP, storeTS, storeOK := srv.store.GetRecord("v4")
	whoRec, err := srv.db.GetWhoRecord(ctx, "v4")
	if !storeOK || err != nil || whoRec.IP != storeIP || whoRec.LastUpdate != storeTS {
		t.Fatalf("Store and who_entries diverged after concurrent /iam + ReloadFromDB: store=(%q,%d,%v) db=(%+v,%v)",
			storeIP, storeTS, storeOK, whoRec, err)
	}
}

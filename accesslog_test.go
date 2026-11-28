package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/tracyhatemice/who/internal/storage"
)

func openAccessLogTestDB(t *testing.T) (db *storage.DB, dir string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "data")
	db, err := storage.Open(dir)
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := db.Close(); closeErr != nil {
			t.Errorf("db.Close: %v", closeErr)
		}
	})
	return db, dir
}

func TestAccessLoggerBatchesAndDrainsOnClose(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)

	beforeMs := time.Now().UnixMilli()
	const total = 250
	for i := range total {
		logger.Record(storage.AccessLogEntry{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       fmt.Sprintf("/iam/host-%03d", i),
			IAM:        fmt.Sprintf("host-%03d", i),
			ClientIP:   "198.51.100.1",
			ResultIP:   "198.51.100.1",
			StatusCode: http.StatusOK,
			Changed:    i%2 == 0,
			DurationUs: 42,
			UserAgent:  "who-test/1.0",
		})
	}

	if err := logger.Close(ctx); err != nil {
		t.Fatalf("logger.Close: %v", err)
	}

	page, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Limit: 500})
	if err != nil {
		t.Fatalf("db.QueryAccessLogs: %v", err)
	}
	if len(page.Items) != total {
		t.Fatalf("expected %d persisted entries, got %d", total, len(page.Items))
	}

	seen := make(map[string]bool, total)
	for _, item := range page.Items {
		seen[item.IAM] = true
		if item.CreatedAt < beforeMs {
			t.Fatalf("expected auto-populated CreatedAt >= %d, got %d for %s", beforeMs, item.CreatedAt, item.IAM)
		}
	}
	if len(seen) != total {
		t.Fatalf("expected %d distinct IAM entries, got %d", total, len(seen))
	}
}

func TestAccessLoggerStripsQueryStringTokens(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "strips token and extra query params",
			in:   "/iam/alice?token=supersecret&foo=bar",
			want: "/iam/alice",
		},
		{
			name: "strips trailing question mark",
			in:   "/iam/alice?",
			want: "/iam/alice",
		},
		{
			name: "preserves clean path",
			in:   "/whoami/headers",
			want: "/whoami/headers",
		},
		{
			name: "query-only input becomes empty",
			in:   "?token=supersecret",
			want: "",
		},
		{
			name: "empty input stays empty",
			in:   "",
			want: "",
		},
	}
	for _, tc := range cases {
		if got := sanitizeLogPath(tc.in); got != tc.want {
			t.Errorf("sanitizeLogPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	ctx := context.Background()
	db, dataDir := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)

	explicitTs := int64(1700000123456)
	logger.Record(storage.AccessLogEntry{
		Kind:       "iam",
		Method:     http.MethodGet,
		Path:       "/iam/alice?token=supersecret&foo=bar",
		IAM:        "alice",
		ClientIP:   "198.51.100.10",
		ResultIP:   "198.51.100.10",
		StatusCode: http.StatusOK,
		Changed:    true,
		DurationUs: 120,
		UserAgent:  "curl/8.5.0",
		CreatedAt:  explicitTs,
	})

	if err := logger.Close(ctx); err != nil {
		t.Fatalf("logger.Close: %v", err)
	}

	page, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Limit: 50})
	if err != nil {
		t.Fatalf("db.QueryAccessLogs: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(page.Items))
	}
	if page.Items[0].Path != "/iam/alice" {
		t.Fatalf("expected stored Path %q, got %q", "/iam/alice", page.Items[0].Path)
	}
	if page.Items[0].CreatedAt != explicitTs {
		t.Fatalf("expected explicit CreatedAt %d preserved, got %d", explicitTs, page.Items[0].CreatedAt)
	}

	secretSearch, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		Query: "supersecret",
		Limit: 50,
	})
	if err != nil {
		t.Fatalf("QueryAccessLogs secret search: %v", err)
	}
	if len(secretSearch.Items) != 0 {
		t.Fatalf("expected 0 entries matching leaked secret, got %d", len(secretSearch.Items))
	}

	for _, name := range []string{"who.db", "who.db-wal"} {
		raw, readErr := os.ReadFile(filepath.Join(dataDir, name))
		if readErr != nil {
			if os.IsNotExist(readErr) {
				continue
			}
			t.Fatalf("read %s: %v", name, readErr)
		}
		if bytes.Contains(raw, []byte("supersecret")) {
			t.Fatalf("secret token leaked into %s on disk", name)
		}
	}
}

func TestAccessLoggerFlushesOnTickerAndBatchSize(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)
	t.Cleanup(func() {
		_ = logger.Close(ctx)
	})

	// 1. Batch-size trigger (128 rows) should flush immediately before the 250ms ticker fires.
	for i := range 128 {
		logger.Record(storage.AccessLogEntry{
			Kind:       "whoami",
			Method:     http.MethodGet,
			Path:       "/whoami",
			ClientIP:   fmt.Sprintf("198.51.100.%d", i%250+1),
			ResultIP:   "198.51.100.1",
			StatusCode: http.StatusOK,
		})
	}

	flushedBatch := waitFor(t, 200*time.Millisecond, func() bool {
		page, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Kind: "whoami", Limit: 200})
		return err == nil && len(page.Items) == 128
	})
	if !flushedBatch {
		t.Fatal("expected 128 entries to flush immediately on batch threshold before 250ms ticker")
	}

	// 2. Periodic ticker (250ms) should flush a small partial batch without Close.
	for i := range 5 {
		logger.Record(storage.AccessLogEntry{
			Kind:       "whois",
			Method:     http.MethodGet,
			Path:       fmt.Sprintf("/whois/node-%d", i),
			IAM:        fmt.Sprintf("node-%d", i),
			ClientIP:   "198.51.100.99",
			ResultIP:   "203.0.113.99",
			StatusCode: http.StatusOK,
		})
	}

	flushedTicker := waitFor(t, 1500*time.Millisecond, func() bool {
		page, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{Kind: "whois", Limit: 50})
		return err == nil && len(page.Items) == 5
	})
	if !flushedTicker {
		t.Fatal("expected 5 partial-batch entries to flush via 250ms periodic ticker")
	}
}

func TestAccessLoggerNilReceiverAndNilDBSafe(t *testing.T) {
	ctx := context.Background()

	var nilLogger *AccessLogger
	nilLogger.Record(storage.AccessLogEntry{Kind: "whoami", Method: http.MethodGet, Path: "/whoami?token=abc"})
	if err := nilLogger.Close(ctx); err != nil {
		t.Fatalf("nil receiver Close returned error: %v", err)
	}

	noopLogger := NewAccessLogger(nil)
	noopLogger.Record(storage.AccessLogEntry{Kind: "whoami", Method: http.MethodGet, Path: "/whoami?token=abc"})
	if err := noopLogger.Close(ctx); err != nil {
		t.Fatalf("NewAccessLogger(nil) Close returned error: %v", err)
	}
}

func TestAccessLoggerConcurrentRecordAndCloseSafety(t *testing.T) {
	ctx := context.Background()
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)

	const preCount = 50
	for i := range preCount {
		logger.Record(storage.AccessLogEntry{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       fmt.Sprintf("/iam/pre-%02d?token=secret", i),
			IAM:        "pre-close",
			ClientIP:   "198.51.100.5",
			ResultIP:   "198.51.100.5",
			StatusCode: http.StatusOK,
		})
	}

	start := make(chan struct{})
	var wg sync.WaitGroup

	const writers = 16
	const perWriter = 200
	for w := range writers {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			<-start
			for j := range perWriter {
				logger.Record(storage.AccessLogEntry{
					Kind:       "whois",
					Method:     http.MethodGet,
					Path:       fmt.Sprintf("/whois/w-%d-%d?token=secret", workerID, j),
					IAM:        "racer",
					ClientIP:   "198.51.100.6",
					StatusCode: http.StatusOK,
				})
			}
		}(w)
	}

	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := logger.Close(ctx); err != nil {
				t.Errorf("concurrent Close: %v", err)
			}
		}()
	}

	close(start)
	wg.Wait()

	// Record and Close after shutdown must be safe no-ops without panicking.
	logger.Record(storage.AccessLogEntry{
		Kind:       "iam",
		Method:     http.MethodGet,
		Path:       "/iam/post-close?token=secret",
		IAM:        "post-close",
		StatusCode: http.StatusOK,
	})
	if err := logger.Close(ctx); err != nil {
		t.Fatalf("idempotent Close after shutdown: %v", err)
	}

	prePage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{IAM: "pre-close", Limit: 500})
	if err != nil {
		t.Fatalf("QueryAccessLogs pre-close: %v", err)
	}
	if len(prePage.Items) != preCount {
		t.Fatalf("expected all %d pre-close entries drained, got %d", preCount, len(prePage.Items))
	}

	postPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{IAM: "post-close", Limit: 50})
	if err != nil {
		t.Fatalf("QueryAccessLogs post-close: %v", err)
	}
	if len(postPage.Items) != 0 {
		t.Fatalf("expected 0 post-close entries persisted, got %d", len(postPage.Items))
	}
}

func TestAccessLoggerCloseRespectsCancelledContext(t *testing.T) {
	db, _ := openAccessLogTestDB(t)
	logger := NewAccessLogger(db)

	for i := range 10 {
		logger.Record(storage.AccessLogEntry{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       fmt.Sprintf("/iam/cancel-%d", i),
			IAM:        "cancel-test",
			StatusCode: http.StatusOK,
		})
	}

	cancelledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	err := logger.Close(cancelledCtx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled from Close, got %v", err)
	}
	<-logger.done
}

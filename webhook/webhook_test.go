package webhook

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type capturedWebhookReq struct {
	method      string
	path        string
	contentType string
	customHdr   string
	payload     Payload
}

func waitWebhookResult(t *testing.T, ch <-chan Result) Result {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for webhook Result")
		return Result{}
	}
}

func assertNoExtraWebhookResult(t *testing.T, ch <-chan Result) {
	t.Helper()
	select {
	case extra := <-ch:
		t.Fatalf("unexpected extra webhook Result: %+v", extra)
	case <-time.After(50 * time.Millisecond):
	}
}

func assertCapturedWebhook(t *testing.T, req *capturedWebhookReq, wantIAM, wantIP string) {
	t.Helper()
	if req.contentType != "application/json" {
		t.Errorf("path %s Content-Type = %q, want application/json", req.path, req.contentType)
	}
	if req.payload.IAM != wantIAM || req.payload.IP != wantIP {
		t.Errorf("path %s payload = %+v", req.path, req.payload)
	}
	if _, err := time.Parse(time.RFC3339, req.payload.Timestamp); err != nil {
		t.Errorf("path %s timestamp %q is not RFC3339: %v", req.path, req.payload.Timestamp, err)
	}
	switch req.path {
	case "/ok":
		if req.method != http.MethodPost || req.customHdr != "s3cr3t" {
			t.Errorf("/ok method=%q X-Secret=%q", req.method, req.customHdr)
		}
	case "/fail":
		if req.method != http.MethodPut || req.customHdr != "s3cr3t-put" {
			t.Errorf("/fail method=%q X-Secret=%q", req.method, req.customHdr)
		}
	default:
		t.Errorf("unexpected request path %q", req.path)
	}
}

func TestWebhookDispatcherCallbackAndNon2xxError(t *testing.T) {
	var (
		mu       sync.Mutex
		captured []capturedWebhookReq
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()

		var p Payload
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Errorf("unmarshaling webhook JSON: %v", err)
		}

		mu.Lock()
		captured = append(captured, capturedWebhookReq{
			method:      r.Method,
			path:        r.URL.Path,
			contentType: r.Header.Get("Content-Type"),
			customHdr:   r.Header.Get("X-Secret"),
			payload:     p,
		})
		mu.Unlock()

		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("upstream exploded"))
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	headers := map[string]string{"X-Secret": "s3cr3t"}
	resCh := make(chan Result, 10)
	d := NewDispatcherWithCallback([]Config{
		{ID: 11, IAM: "home", URL: srv.URL + "/ok", Method: "", Headers: headers},
		{ID: 12, IAM: "home", URL: srv.URL + "/fail", Method: http.MethodPut, Headers: map[string]string{"X-Secret": "s3cr3t-put"}},
	}, func(res Result) {
		resCh <- res
	})
	// Mutating caller map after construction must not affect Entry headers.
	headers["X-Secret"] = "mutated"

	d.TriggerWebhookForHistory(301, "home", "198.51.100.10")

	resultsByID := map[int64]Result{}
	r1 := waitWebhookResult(t, resCh)
	r2 := waitWebhookResult(t, resCh)
	resultsByID[r1.EntryID] = r1
	resultsByID[r2.EntryID] = r2

	okRes := resultsByID[11]
	if okRes.Status != "ok" || okRes.HTTPStatus != http.StatusOK || okRes.HistoryID != 301 || okRes.Error != "" {
		t.Fatalf("unexpected 200 Result: %+v", okRes)
	}

	failRes := resultsByID[12]
	if failRes.Status != "error" || failRes.HTTPStatus != http.StatusInternalServerError || !strings.Contains(failRes.Error, "500") {
		t.Fatalf("unexpected 500 Result: %+v", failRes)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 2 {
		t.Fatalf("captured %d requests, want 2", len(captured))
	}
	for i := range captured {
		assertCapturedWebhook(t, &captured[i], "home", "198.51.100.10")
	}
}

func TestWebhookSkipsDisabledAndSendSingleWorks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		if r.URL.Path == "/boom" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	resCh := make(chan Result, 10)
	d := NewDispatcherWithCallback([]Config{
		{ID: 30, IAM: "srv", URL: srv.URL + "/disabled", Disabled: true},
		{ID: 31, IAM: "srv", URL: srv.URL + "/enabled", Disabled: false},
		{ID: 32, IAM: "srv", URL: srv.URL + "/boom", Disabled: true},
	}, func(res Result) {
		resCh <- res
	})

	d.TriggerWebhookForHistory(400, "srv", "2001:db8::9")
	enabledRes := waitWebhookResult(t, resCh)
	if enabledRes.EntryID != 31 || enabledRes.Status != "ok" || enabledRes.HTTPStatus != http.StatusNoContent {
		t.Fatalf("unexpected enabled webhook result: %+v", enabledRes)
	}
	assertNoExtraWebhookResult(t, resCh)

	singleRes, err := d.SendSingle(30, 401, "srv", "2001:db8::9")
	if err != nil {
		t.Fatalf("SendSingle unexpected error: %v", err)
	}
	if singleRes.EntryID != 30 || singleRes.HistoryID != 401 || singleRes.Status != "ok" || singleRes.HTTPStatus != http.StatusNoContent {
		t.Fatalf("unexpected SendSingle result: %+v", singleRes)
	}
	if cbRes := waitWebhookResult(t, resCh); cbRes != singleRes {
		t.Fatalf("callback result %+v != returned result %+v", cbRes, singleRes)
	}

	errRes, sendErr := d.SendSingle(32, 402, "srv", "2001:db8::9")
	if sendErr == nil || errRes.Status != "error" || errRes.HTTPStatus != http.StatusBadGateway {
		t.Fatalf("expected 502 error result, got res=%+v err=%v", errRes, sendErr)
	}
	_ = waitWebhookResult(t, resCh)

	if _, unknownErr := d.SendSingle(9999, 0, "srv", "2001:db8::9"); unknownErr == nil {
		t.Fatal("expected error for unknown webhook entryID")
	}
}

func TestWebhookNetworkErrorInvalidRequestAndNilSafety(t *testing.T) {
	var nilDisp *Dispatcher
	nilDisp.TriggerWebhook("x", "198.51.100.1")
	if _, err := nilDisp.SendSingle(1, 0, "x", "198.51.100.1"); err == nil {
		t.Fatal("expected error from nil Dispatcher.SendSingle")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	closedURL := srv.URL
	srv.Close()

	resCh := make(chan Result, 4)
	d := NewDispatcherWithCallback([]Config{
		{IAM: "", URL: closedURL},
		{IAM: "onlyname", URL: ""},
		{ID: 40, IAM: "dead", URL: closedURL},
		{ID: 41, IAM: "badmethod", URL: closedURL, Method: "BAD METHOD"},
	}, func(res Result) {
		resCh <- res
	})

	res, err := d.SendSingle(40, 500, "", "198.51.100.1")
	if err == nil || res.Status != "error" || res.HTTPStatus != 0 || res.IAM != "dead" {
		t.Fatalf("unexpected network error Result: res=%+v err=%v", res, err)
	}
	_ = waitWebhookResult(t, resCh)

	badRes, badErr := d.SendSingle(41, 501, "", "198.51.100.1")
	if badErr == nil || badRes.Status != "error" {
		t.Fatalf("expected invalid method error, got res=%+v err=%v", badRes, badErr)
	}
	_ = waitWebhookResult(t, resCh)

	legacy := NewDispatcher([]Config{{IAM: "ok", URL: closedURL}})
	legacy.TriggerWebhook("nonexistent", "198.51.100.1")
}

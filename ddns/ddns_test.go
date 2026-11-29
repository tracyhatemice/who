package ddns

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

var (
	amzDateRe = regexp.MustCompile(`^\d{8}T\d{6}Z$`)
	sigV4Re   = regexp.MustCompile(`^AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/\d{8}/us-east-1/route53/aws4_request, SignedHeaders=content-type;host;x-amz-date, Signature=[0-9a-f]{64}$`)
)

type capturedRoute53Req struct {
	method      string
	path        string
	contentType string
	amzDate     string
	auth        string
	body        string
}

func assertRoute53Headers(t *testing.T, idx int, req capturedRoute53Req) {
	t.Helper()
	if req.method != http.MethodPost {
		t.Errorf("req[%d] method = %q, want POST", idx, req.method)
	}
	if req.path != "/2013-04-01/hostedzone/Z1234567890/rrset" {
		t.Errorf("req[%d] path = %q, want /2013-04-01/hostedzone/Z1234567890/rrset", idx, req.path)
	}
	if req.contentType != "text/xml" {
		t.Errorf("req[%d] Content-Type = %q, want text/xml", idx, req.contentType)
	}
	if !amzDateRe.MatchString(req.amzDate) {
		t.Errorf("req[%d] X-Amz-Date = %q, invalid format", idx, req.amzDate)
	}
	if !sigV4Re.MatchString(req.auth) {
		t.Errorf("req[%d] Authorization = %q, does not match AWS4-HMAC-SHA256 format", idx, req.auth)
	}
}

func assertRoute53XML(t *testing.T, rawXML, wantName, wantType string, wantTTL int, wantIP string) {
	t.Helper()
	var parsed changeRequest
	if err := xml.Unmarshal([]byte(rawXML), &parsed); err != nil {
		t.Fatalf("unmarshal Route53 XML: %v", err)
	}
	if len(parsed.ChangeBatch.Changes) != 1 {
		t.Fatalf("got %d changes, want 1", len(parsed.ChangeBatch.Changes))
	}
	ch := parsed.ChangeBatch.Changes[0]
	if ch.Action != "UPSERT" {
		t.Errorf("Action = %q, want UPSERT", ch.Action)
	}
	rrs := ch.ResourceRecordSet
	if rrs.Name != wantName {
		t.Errorf("Name = %q, want %q", rrs.Name, wantName)
	}
	if rrs.Type != wantType {
		t.Errorf("Type = %q, want %q", rrs.Type, wantType)
	}
	if rrs.TTL != wantTTL {
		t.Errorf("TTL = %d, want %d", rrs.TTL, wantTTL)
	}
	if len(rrs.ResourceRecords) != 1 || rrs.ResourceRecords[0].Value != wantIP {
		t.Errorf("ResourceRecords = %+v, want [%s]", rrs.ResourceRecords, wantIP)
	}
}

func waitDDNSResult(t *testing.T, ch <-chan Result) Result {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for DDNS Result")
		return Result{}
	}
}

func assertNoExtraDDNSResult(t *testing.T, ch <-chan Result) {
	t.Helper()
	select {
	case extra := <-ch:
		t.Fatalf("unexpected extra DDNS Result: %+v", extra)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestRoute53SigV4AndXMLUpsert(t *testing.T) {
	var (
		mu       sync.Mutex
		captured []capturedRoute53Req
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = r.Body.Close()

		mu.Lock()
		captured = append(captured, capturedRoute53Req{
			method:      r.Method,
			path:        r.URL.Path,
			contentType: r.Header.Get("Content-Type"),
			amzDate:     r.Header.Get("X-Amz-Date"),
			auth:        r.Header.Get("Authorization"),
			body:        string(raw),
		})
		mu.Unlock()

		w.Header().Set("Content-Type", "text/xml")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<?xml version="1.0"?><ChangeResourceRecordSetsResponse/>`))
	}))
	defer srv.Close()

	resCh := make(chan Result, 4)
	d := NewDispatcherWithCallback([]Config{
		{
			ID:       10,
			Provider: "route53",
			Domain:   "home.example.com",
			IAM:      "router",
			Credentials: map[string]string{
				"access_key": "AKIAIOSFODNN7EXAMPLE",
				"secret_key": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
			},
			ZoneID: "Z1234567890",
			TTL:    120,
		},
		{
			ID:       11,
			Provider: "route53",
			Domain:   "v6.example.com.",
			IAM:      "router6",
			Credentials: map[string]string{
				"access_key": "AKIAIOSFODNN7EXAMPLE",
				"secret_key": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY",
			},
			ZoneID:   "Z1234567890",
			TTL:      0, // defaults to 300
			Endpoint: srv.URL,
		},
	}, func(res Result) {
		resCh <- res
	})

	r53, ok := d.entries["router"][0].Provider.(*Route53)
	if !ok {
		t.Fatal("expected *Route53 provider")
	}
	r53.SetEndpoint(srv.URL)

	res4, err := d.RunSingle(10, 501, "198.51.100.7")
	if err != nil {
		t.Fatalf("RunSingle IPv4 error: %v", err)
	}
	if res4.Status != "ok" || res4.HTTPStatus != http.StatusOK || res4.EntryID != 10 || res4.HistoryID != 501 || res4.Error != "" {
		t.Fatalf("unexpected IPv4 Result: %+v", res4)
	}

	res6, err := d.RunSingle(11, 502, "2001:db8::42")
	if err != nil {
		t.Fatalf("RunSingle IPv6 error: %v", err)
	}
	if res6.Status != "ok" || res6.HTTPStatus != http.StatusOK {
		t.Fatalf("unexpected IPv6 Result: %+v", res6)
	}

	_ = waitDDNSResult(t, resCh)
	_ = waitDDNSResult(t, resCh)

	mu.Lock()
	defer mu.Unlock()
	if len(captured) != 2 {
		t.Fatalf("captured %d requests, want 2", len(captured))
	}
	assertRoute53Headers(t, 0, captured[0])
	assertRoute53Headers(t, 1, captured[1])
	assertRoute53XML(t, captured[0].body, "home.example.com.", "A", 120, "198.51.100.7")
	assertRoute53XML(t, captured[1].body, "v6.example.com.", "AAAA", 300, "2001:db8::42")
}

func TestDispatcherSkipsMismatchedIPVersion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	resCh := make(chan Result, 10)
	d := NewDispatcherWithCallback([]Config{
		{ID: 1, Provider: "route53", Domain: "v4.example.com", IPVersion: "ipv4", IAM: "dual", Credentials: map[string]string{"access_key": "AKIA1", "secret_key": "s1"}, ZoneID: "Z1"},
		{ID: 2, Provider: "route53", Domain: "v6.example.com", IPVersion: "ipv6", IAM: "dual", Credentials: map[string]string{"access_key": "AKIA2", "secret_key": "s2"}, ZoneID: "Z1"},
		{ID: 3, Provider: "route53", Domain: "any.example.com", IPVersion: "", IAM: "dual", Credentials: map[string]string{"access_key": "AKIA3", "secret_key": "s3"}, ZoneID: "Z1"},
	}, func(res Result) {
		resCh <- res
	})
	d.SetEndpoint(srv.URL)

	collectTwo := func() map[string]Result {
		got := make(map[string]Result, 2)
		r1 := waitDDNSResult(t, resCh)
		r2 := waitDDNSResult(t, resCh)
		got[r1.Domain] = r1
		got[r2.Domain] = r2
		assertNoExtraDDNSResult(t, resCh)
		return got
	}

	d.TriggerUpdateForHistory(101, "dual", "198.51.100.7")
	gotV4 := collectTwo()
	if _, ok := gotV4["v4.example.com"]; !ok {
		t.Errorf("expected v4.example.com for IPv4, got %v", gotV4)
	}
	if _, ok := gotV4["any.example.com"]; !ok {
		t.Errorf("expected any.example.com for IPv4, got %v", gotV4)
	}
	if _, ok := gotV4["v6.example.com"]; ok {
		t.Errorf("v6.example.com must NOT fire for IPv4")
	}

	d.TriggerUpdateForHistory(102, "dual", "2001:db8::1")
	gotV6 := collectTwo()
	if _, ok := gotV6["v6.example.com"]; !ok {
		t.Errorf("expected v6.example.com for IPv6, got %v", gotV6)
	}
	if _, ok := gotV6["any.example.com"]; !ok {
		t.Errorf("expected any.example.com for IPv6, got %v", gotV6)
	}
	if _, ok := gotV6["v4.example.com"]; ok {
		t.Errorf("v4.example.com must NOT fire for IPv6")
	}
}

func TestDispatcherSkipsDisabledAndRunSingleWorks(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	resCh := make(chan Result, 10)
	d := NewDispatcherWithCallback([]Config{
		{ID: 20, Provider: "route53", Domain: "disabled.example.com", IAM: "nas", Credentials: map[string]string{"access_key": "k", "secret_key": "s"}, ZoneID: "Z1", Disabled: true},
		{ID: 21, Provider: "route53", Domain: "enabled.example.com", IAM: "nas", Credentials: map[string]string{"access_key": "k", "secret_key": "s"}, ZoneID: "Z1", Disabled: false},
	}, func(res Result) {
		resCh <- res
	})
	d.SetEndpoint(srv.URL)

	d.TriggerUpdateForHistory(201, "nas", "203.0.113.5")
	enabledRes := waitDDNSResult(t, resCh)
	if enabledRes.EntryID != 21 || enabledRes.Domain != "enabled.example.com" || enabledRes.HistoryID != 201 {
		t.Fatalf("unexpected TriggerUpdateForHistory result: %+v", enabledRes)
	}
	assertNoExtraDDNSResult(t, resCh)

	singleRes, err := d.RunSingle(20, 202, "203.0.113.5")
	if err != nil {
		t.Fatalf("RunSingle on disabled entry failed: %v", err)
	}
	if singleRes.EntryID != 20 || singleRes.HistoryID != 202 || singleRes.Status != "ok" || singleRes.HTTPStatus != http.StatusOK {
		t.Fatalf("unexpected RunSingle result: %+v", singleRes)
	}
	if cbRes := waitDDNSResult(t, resCh); cbRes != singleRes {
		t.Fatalf("callback result %+v != returned result %+v", cbRes, singleRes)
	}

	if _, notFoundErr := d.RunSingle(9999, 0, "203.0.113.5"); notFoundErr == nil {
		t.Fatal("expected error for unknown entryID")
	}
}

func TestRoute53Non2xxAndLegacyWrapper(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`<ErrorResponse><Error><Message>InvalidClientTokenId</Message></Error></ErrorResponse>`))
	}))

	resCh := make(chan Result, 4)
	d := NewDispatcherWithCallback([]Config{
		{IAM: "", Provider: "route53", Domain: "skip.example.com"},
		{IAM: "badprov", Provider: "cloudflare", Domain: "skip2.example.com"},
		{ID: 30, Provider: "route53", Domain: "err.example.com", IAM: "box", Credentials: map[string]string{"access_key": "bad", "secret_key": "bad"}, ZoneID: "ZERR", Endpoint: srv.URL},
	}, func(res Result) {
		resCh <- res
	})

	res, err := d.RunSingle(30, 301, "198.51.100.99")
	if err == nil {
		t.Fatal("expected error on 403 response")
	}
	if res.Status != "error" || res.HTTPStatus != http.StatusForbidden || !strings.Contains(res.Error, "403") {
		t.Fatalf("unexpected error result: %+v", res)
	}
	_ = waitDDNSResult(t, resCh)

	if updateErr := d.entries["box"][0].Provider.Update("err.example.com", "198.51.100.99", 300); updateErr == nil {
		t.Fatal("expected Provider.Update to return error on 403")
	}

	srv.Close()
	netRes, netErr := d.RunSingle(30, 302, "198.51.100.99")
	if netErr == nil {
		t.Fatal("expected error when server is closed")
	}
	if netRes.Status != "error" || netRes.HTTPStatus != 0 || netRes.Error == "" {
		t.Fatalf("unexpected network error result: %+v", netRes)
	}

	legacy := NewDispatcher([]Config{
		{Provider: "route53", Domain: "legacy.example.com", IAM: "legacy", Credentials: map[string]string{"access_key": "k", "secret_key": "s"}, ZoneID: "z"},
	})
	legacy.TriggerUpdate("unknown", "198.51.100.1")
}

func TestProviderRegistryAndMasking(t *testing.T) {
	all := Providers()
	if len(all) == 0 || all[0].ID != "route53" {
		t.Fatalf("Providers() = %+v, want route53 first", all)
	}
	spec, ok := LookupProviderSpec(" ROUTE53 ")
	if !ok || spec.ID != "route53" || spec.Label != "AWS Route53" || !spec.ZoneIDRequired || spec.ZoneIDLabel != "Hosted Zone ID" {
		t.Fatalf("LookupProviderSpec(route53) = %+v, ok=%v", spec, ok)
	}
	if len(spec.CredentialFields) != 2 {
		t.Fatalf("expected 2 route53 credential fields, got %+v", spec.CredentialFields)
	}
	// Mutating returned CredentialFields slice must not mutate global registry.
	spec.CredentialFields[0].Key = "mutated"
	again, _ := LookupProviderSpec("route53")
	if again.CredentialFields[0].Key != "access_key" {
		t.Fatalf("CredentialFields slice was not defensively copied: %+v", again.CredentialFields)
	}
	if _, ok := LookupProviderSpec("unknown"); ok {
		t.Fatal("expected unknown provider lookup to return false")
	}

	masked := MaskCredentials("route53", map[string]string{
		"access_key": "AKIAIOSFODNN7EXAMPLE",
		"secret_key": "top-secret",
		"extra_tok":  "unrecognized-must-mask",
		"empty_sec":  "",
	}, "••••••••")
	if masked["access_key"] != "AKIAIOSFODNN7EXAMPLE" {
		t.Fatalf("access_key was masked: %q", masked["access_key"])
	}
	if masked["secret_key"] != "••••••••" || masked["extra_tok"] != "••••••••" {
		t.Fatalf("expected secret_key and extra_tok masked, got %+v", masked)
	}
	if masked["empty_sec"] != "" {
		t.Fatalf("expected empty secret to remain empty string, got %q", masked["empty_sec"])
	}

	unknownMasked := MaskCredentials("future-provider", map[string]string{"api_token": "tok"}, "••••••••")
	if unknownMasked["api_token"] != "••••••••" {
		t.Fatalf("expected unknown provider field masked safe-by-default, got %+v", unknownMasked)
	}
}

type stubPlainProvider struct {
	err error
}

func (s stubPlainProvider) Update(_, _ string, _ int) error {
	return s.err
}

func TestPlainProviderIPVersionGuardAndNilSafety(t *testing.T) {
	var nilDisp *Dispatcher
	nilDisp.SetEndpoint("http://127.0.0.1:1234")
	nilDisp.TriggerUpdate("x", "198.51.100.1")
	if _, err := nilDisp.RunSingle(1, 0, "198.51.100.1"); err == nil {
		t.Fatal("expected error from nil Dispatcher.RunSingle")
	}

	resCh := make(chan Result, 4)
	d := NewDispatcherWithCallback(nil, func(res Result) {
		resCh <- res
	})
	d.byID[50] = &Entry{ID: 50, IAM: "plain", Domain: "plain.example.com", IPVersion: "ipv6", TTL: 60, Provider: stubPlainProvider{}}
	d.byID[51] = &Entry{ID: 51, IAM: "plain", Domain: "fail.example.com", IPVersion: "unknown-ver", TTL: 60, Provider: stubPlainProvider{err: errors.New("boom")}}

	// Mismatched IPv4 against ipv6 entry in RunSingle
	mismatchRes, mismatchErr := d.RunSingle(50, 9, "198.51.100.1")
	if mismatchErr == nil || mismatchRes.Status != "error" {
		t.Fatalf("expected IPVersion mismatch error, got res=%+v err=%v", mismatchRes, mismatchErr)
	}
	_ = waitDDNSResult(t, resCh)

	// Matching IPv6 against plain Provider (non-StatusProvider)
	okRes, okErr := d.RunSingle(50, 10, "2001:db8::5")
	if okErr != nil || okRes.Status != "ok" || okRes.HTTPStatus != 0 {
		t.Fatalf("expected plain provider success, got res=%+v err=%v", okRes, okErr)
	}
	_ = waitDDNSResult(t, resCh)

	// Unknown ip_version fails closed
	if matchesIPVersion("bogus", "198.51.100.1") {
		t.Fatal("expected unknown ip_version to return false")
	}
}

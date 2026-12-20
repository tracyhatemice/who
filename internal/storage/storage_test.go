package storage_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/tracyhatemice/who/internal/storage"
)

func openTestDB(t *testing.T) *storage.DB {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "nested-data")
	db, err := storage.Open(dir)
	mustNoErr(t, err, "storage.Open")
	t.Cleanup(func() {
		if closeErr := db.Close(); closeErr != nil {
			t.Errorf("db.Close: %v", closeErr)
		}
	})
	return db
}

func mustNoErr(t *testing.T, err error, label string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

func mustNotFound(t *testing.T, err error, label string) {
	t.Helper()
	if !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("%s: expected ErrNotFound, got %v", label, err)
	}
}

func TestOpenCloseDBSizeAndReopenIdempotent(t *testing.T) {
	if _, err := storage.Open(""); err == nil {
		t.Fatal("expected error for empty dataDir")
	}

	var nilDB *storage.DB
	mustNoErr(t, nilDB.Close(), "nil Close")

	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")

	db1, err := storage.Open(dir)
	mustNoErr(t, err, "first Open")

	mustNoErr(t, db1.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM:        "alice",
		IP:         "198.51.100.1",
		LastUpdate: 1700000100,
	}), "UpsertWhoRecord")

	size, err := db1.DBSize()
	mustNoErr(t, err, "DBSize")
	if size <= 0 {
		t.Fatalf("expected DBSize > 0, got %d", size)
	}
	mustNoErr(t, db1.Close(), "first Close")

	db2, err := storage.Open(dir)
	mustNoErr(t, err, "second Open")
	defer func() { _ = db2.Close() }()

	rec, err := db2.GetWhoRecord(ctx, "alice")
	mustNoErr(t, err, "GetWhoRecord after reopen")
	if rec.IP != "198.51.100.1" || rec.LastUpdate != 1700000100 {
		t.Fatalf("unexpected reopened record: %+v", rec)
	}
}

func TestSeedIfEmptyRunsOnce(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	rawLegacyConfig := `{
		"who": [
			{"iam": "juliav4", "ip": "198.51.100.10", "last_update": 1700000001},
			{"iam": "juliav6"},
			{"iam": "julia", "alias": ["juliav4", "juliav6"]}
		],
		"secrets": [{
			"name": "aws-main",
			"provider": "route53",
			"credentials": {
				"access_key": "AKIAEXAMPLE",
				"secret_key": "secret-123"
			}
		}],
		"ddns": [{
			"provider": "route53",
			"secret": "aws-main",
			"domain": "julia.example.com",
			"ip_version": "ipv4",
			"iam": "juliav4",
			"zone_id": "Z123",
			"ttl": 300
		}],
		"webhooks": [{
			"iam": "juliav4",
			"url": "https://example.com/hook",
			"method": "POST",
			"headers": {"Authorization": "Bearer hook-secret"}
		}],
		"touch": [
			{"iam": "julia", "path": "/var/run/who/julia.json"}
		]
	}`

	var payload storage.BackupPayload
	mustNoErr(t, json.Unmarshal([]byte(rawLegacyConfig), &payload), "unmarshal legacy config")

	seeded, err := db.SeedIfEmpty(ctx, payload)
	mustNoErr(t, err, "first SeedIfEmpty")
	if !seeded {
		t.Fatal("expected first SeedIfEmpty to return seeded=true")
	}

	verifySeededState(ctx, t, db)

	// Second call must be a no-op returning seeded=false even if payload differs.
	secondPayload := storage.BackupPayload{
		Who: []storage.BackupWhoEntry{{IAM: "intruder", IP: "203.0.113.99"}},
	}
	seededAgain, err := db.SeedIfEmpty(ctx, secondPayload)
	mustNoErr(t, err, "second SeedIfEmpty")
	if seededAgain {
		t.Fatal("expected second SeedIfEmpty to return seeded=false")
	}
	_, lookupErr := db.GetWhoRecord(ctx, "intruder")
	mustNotFound(t, lookupErr, "GetWhoRecord(intruder)")
}

func verifySeededState(ctx context.Context, t *testing.T, db *storage.DB) {
	t.Helper()

	whoList, err := db.ListWhoRecords(ctx)
	mustNoErr(t, err, "ListWhoRecords")
	if len(whoList) != 3 {
		t.Fatalf("expected 3 who records, got %d", len(whoList))
	}

	juliaAlias, err := db.GetWhoRecord(ctx, "julia")
	mustNoErr(t, err, "GetWhoRecord(julia)")
	if !juliaAlias.IsAlias || !reflect.DeepEqual(juliaAlias.Alias, []string{"juliav4", "juliav6"}) {
		t.Fatalf("unexpected alias record: %+v", juliaAlias)
	}

	juliav4, err := db.GetWhoRecord(ctx, "juliav4")
	mustNoErr(t, err, "GetWhoRecord(juliav4)")
	if juliav4.IP != "198.51.100.10" || juliav4.LastUpdate != 1700000001 || juliav4.IsAlias {
		t.Fatalf("unexpected juliav4 record: %+v", juliav4)
	}

	secList, err := db.ListDDNSSecrets(ctx)
	mustNoErr(t, err, "ListDDNSSecrets")
	if len(secList) != 1 || secList[0].Name != "aws-main" || secList[0].UsageCount != 1 {
		t.Fatalf("unexpected ddns secrets: %+v", secList)
	}
	verifySeededIntegrations(ctx, t, db)
}

func verifySeededIntegrations(ctx context.Context, t *testing.T, db *storage.DB) {
	t.Helper()

	ddnsList, err := db.ListDDNSRecords(ctx)
	mustNoErr(t, err, "ListDDNSRecords")
	if len(ddnsList) != 1 || !ddnsList[0].Enabled || ddnsList[0].SecretName != "aws-main" || ddnsList[0].Credentials["secret_key"] != "secret-123" {
		t.Fatalf("unexpected ddns records: %+v", ddnsList)
	}

	whList, err := db.ListWebhookRecords(ctx)
	mustNoErr(t, err, "ListWebhookRecords")
	if len(whList) != 1 || !whList[0].Enabled || whList[0].Headers["Authorization"] != "Bearer hook-secret" {
		t.Fatalf("unexpected webhook records: %+v", whList)
	}

	touchList, err := db.ListTouchRecords(ctx)
	mustNoErr(t, err, "ListTouchRecords")
	if len(touchList) != 1 || !touchList[0].Enabled || touchList[0].Path != "/var/run/who/julia.json" {
		t.Fatalf("unexpected touch records: %+v", touchList)
	}
}

func TestWhoTouchAndSettingsCRUD(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	settings, err := db.GetSettings(ctx)
	mustNoErr(t, err, "GetSettings")
	if settings != storage.DefaultSettings() {
		t.Fatalf("unexpected default settings: %+v", settings)
	}

	if negErr := db.UpdateSettings(ctx, storage.Settings{AccessLogRetentionDays: -1}); negErr == nil {
		t.Fatal("expected error for negative retention days")
	}

	wantSettings := storage.Settings{
		AccessLogRetentionDays: 14,
		AuditLogRetentionDays:  60,
		IPHistoryRetentionDays: 180,
	}
	mustNoErr(t, db.UpdateSettings(ctx, wantSettings), "UpdateSettings")
	updatedSettings, err := db.GetSettings(ctx)
	mustNoErr(t, err, "GetSettings after update")
	if updatedSettings != wantSettings {
		t.Fatalf("unexpected updated settings: %+v", updatedSettings)
	}

	exerciseWhoAndTouchCRUD(ctx, t, db)
}

func exerciseWhoAndTouchCRUD(ctx context.Context, t *testing.T, db *storage.DB) {
	t.Helper()

	if emptyErr := db.UpsertWhoRecord(ctx, storage.WhoRecord{}); emptyErr == nil {
		t.Fatal("expected error for empty iam")
	}

	mustNoErr(t, db.UpsertWhoRecord(ctx, storage.WhoRecord{IAM: "router", IP: "192.0.2.1"}), "UpsertWhoRecord")
	mustNoErr(t, db.SetWhoTokenHash(ctx, "router", "deadbeef"), "SetWhoTokenHash")
	mustNoErr(t, db.UpdateWhoIP(ctx, "router", "192.0.2.2", 1700000500), "UpdateWhoIP")
	mustNoErr(t, db.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM:        "router",
		IP:         "192.0.2.3",
		LastUpdate: 1700000600,
	}), "UpsertWhoRecord update")

	router, err := db.GetWhoRecord(ctx, "router")
	mustNoErr(t, err, "GetWhoRecord")
	if router.IP != "192.0.2.3" || router.LastUpdate != 1700000600 || router.TokenHash != "deadbeef" {
		t.Fatalf("unexpected router record: %+v", router)
	}

	mustNoErr(t, db.DeleteWhoRecord(ctx, "router"), "DeleteWhoRecord")
	_, getWhoErr := db.GetWhoRecord(ctx, "router")
	mustNotFound(t, getWhoErr, "GetWhoRecord after delete")
	mustNotFound(t, db.DeleteWhoRecord(ctx, "router"), "DeleteWhoRecord missing")
	mustNotFound(t, db.UpdateWhoIP(ctx, "router", "192.0.2.9", 0), "UpdateWhoIP missing")
	mustNotFound(t, db.SetWhoTokenHash(ctx, "router", ""), "SetWhoTokenHash missing")

	touchRec, err := db.CreateTouchRecord(ctx, storage.TouchRecordRow{
		IAM:     "router",
		Path:    "/tmp/router.json",
		Enabled: true,
	})
	mustNoErr(t, err, "CreateTouchRecord")

	touchRec.Path = "/tmp/router-v2.json"
	touchRec.Enabled = false
	mustNoErr(t, db.UpdateTouchRecord(ctx, touchRec), "UpdateTouchRecord")

	gotTouch, err := db.GetTouchRecord(ctx, touchRec.ID)
	mustNoErr(t, err, "GetTouchRecord")
	if gotTouch.Path != "/tmp/router-v2.json" || gotTouch.Enabled {
		t.Fatalf("unexpected touch record: %+v", gotTouch)
	}

	mustNoErr(t, db.DeleteTouchRecord(ctx, touchRec.ID), "DeleteTouchRecord")
	_, getTouchErr := db.GetTouchRecord(ctx, touchRec.ID)
	mustNotFound(t, getTouchErr, "GetTouchRecord after delete")
	mustNotFound(t, db.UpdateTouchRecord(ctx, touchRec), "UpdateTouchRecord missing")
	mustNotFound(t, db.DeleteTouchRecord(ctx, touchRec.ID), "DeleteTouchRecord missing")
}

func TestMaskedSecretPreservedOnUpdate(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	sec, err := db.CreateDDNSSecret(ctx, storage.DDNSSecret{
		Name:     "aws-primary",
		Provider: "route53",
		Credentials: map[string]string{
			"access_key": "AKIA111",
			"secret_key": "real-aws-secret",
		},
	})
	mustNoErr(t, err, "CreateDDNSSecret")

	// Duplicate secret name returns ErrConflict.
	_, dupErr := db.CreateDDNSSecret(ctx, storage.DDNSSecret{
		Name:        "aws-primary",
		Provider:    "route53",
		Credentials: map[string]string{"access_key": "AKIA222", "secret_key": "other"},
	})
	if !errors.Is(dupErr, storage.ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate secret name, got %v", dupErr)
	}

	// Missing secret_id or mismatched provider on CreateDDNSRecord must fail cleanly.
	if _, missingSecErr := db.CreateDDNSRecord(ctx, storage.DDNSRecord{
		IAM:      "alice",
		Provider: "route53",
		SecretID: 9999,
		Domain:   "alice.example.com",
		ZoneID:   "Z111",
		Enabled:  true,
	}); !errors.Is(missingSecErr, storage.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing SecretID, got %v", missingSecErr)
	}

	cfSec, err := db.CreateDDNSSecret(ctx, storage.DDNSSecret{
		Name:        "cf-token",
		Provider:    "cloudflare",
		Credentials: map[string]string{"api_token": storage.SecretMask},
	})
	mustNoErr(t, err, "CreateDDNSSecret(cf-token)")
	if cfSec.Credentials["api_token"] != "" {
		t.Fatalf("expected SecretMask stripped on create, got %q", cfSec.Credentials["api_token"])
	}

	if _, mismatchErr := db.CreateDDNSRecord(ctx, storage.DDNSRecord{
		IAM:      "alice",
		Provider: "route53",
		SecretID: cfSec.ID,
		Domain:   "alice.example.com",
		ZoneID:   "Z111",
		Enabled:  true,
	}); !errors.Is(mismatchErr, storage.ErrProviderMismatch) {
		t.Fatalf("expected ErrProviderMismatch on CreateDDNSRecord, got %v", mismatchErr)
	}

	ddnsRec, err := db.CreateDDNSRecord(ctx, storage.DDNSRecord{
		IAM:       "alice",
		Provider:  "route53",
		SecretID:  sec.ID,
		Domain:    "alice.example.com",
		IPVersion: "ipv4",
		ZoneID:    "Z111",
		Enabled:   true,
	})
	mustNoErr(t, err, "CreateDDNSRecord")
	if ddnsRec.SecretName != "aws-primary" || ddnsRec.Credentials["secret_key"] != "real-aws-secret" {
		t.Fatalf("expected joined SecretName and Credentials on CreateDDNSRecord, got %+v", ddnsRec)
	}

	whRec, err := db.CreateWebhookRecord(ctx, storage.WebhookRecord{
		IAM:     "alice",
		URL:     "https://hooks.example.com/notify",
		Headers: map[string]string{"Authorization": "Bearer real-tok", "X-Old": "drop-me"},
		Enabled: true,
	})
	mustNoErr(t, err, "CreateWebhookRecord")

	// Update secret with SecretMask and empty string -> preserves "real-aws-secret".
	sec.Credentials = map[string]string{
		"access_key": "AKIA111-UPDATED",
		"secret_key": storage.SecretMask,
	}
	mustNoErr(t, db.UpdateDDNSSecret(ctx, sec), "UpdateDDNSSecret(mask)")

	gotSec, err := db.GetDDNSSecret(ctx, sec.ID)
	mustNoErr(t, err, "GetDDNSSecret(mask)")
	if gotSec.Credentials["secret_key"] != "real-aws-secret" || gotSec.Credentials["access_key"] != "AKIA111-UPDATED" || gotSec.UsageCount != 1 {
		t.Fatalf("expected preserved secret & UsageCount=1, got %+v", gotSec)
	}

	sec.Credentials = map[string]string{
		"access_key": "AKIA111-UPDATED",
		"secret_key": "",
	}
	mustNoErr(t, db.UpdateDDNSSecret(ctx, sec), "UpdateDDNSSecret(empty)")
	gotSecByName, err := db.GetDDNSSecretByName(ctx, "aws-primary")
	mustNoErr(t, err, "GetDDNSSecretByName")
	if gotSecByName.Credentials["secret_key"] != "real-aws-secret" {
		t.Fatalf("expected preserved secret on empty string, got %+v", gotSecByName)
	}

	// Changing provider on existing secret returns ErrProviderMismatch; renaming onto existing name returns ErrConflict.
	badProvSec := sec
	badProvSec.Provider = "cloudflare"
	if !errors.Is(db.UpdateDDNSSecret(ctx, badProvSec), storage.ErrProviderMismatch) {
		t.Fatal("expected ErrProviderMismatch when changing secret provider")
	}
	conflictRename := sec
	conflictRename.Name = "cf-token"
	if !errors.Is(db.UpdateDDNSSecret(ctx, conflictRename), storage.ErrConflict) {
		t.Fatal("expected ErrConflict when renaming secret onto existing name")
	}

	// Update DDNS rule TTL & verify provider mismatch / missing secret checks on UpdateDDNSRecord.
	ddnsRec.TTL = 120
	mustNoErr(t, db.UpdateDDNSRecord(ctx, ddnsRec), "UpdateDDNSRecord")
	badDDNS := ddnsRec
	badDDNS.SecretID = cfSec.ID
	if !errors.Is(db.UpdateDDNSRecord(ctx, badDDNS), storage.ErrProviderMismatch) {
		t.Fatal("expected ErrProviderMismatch on UpdateDDNSRecord")
	}

	// Update Webhook with masked Authorization + new header, omitting X-Old.
	verifyWebhookAndSecretLifecycle(ctx, t, db, sec, cfSec, &ddnsRec, whRec)
}

func verifyWebhookAndSecretLifecycle(
	ctx context.Context,
	t *testing.T,
	db *storage.DB,
	sec, cfSec storage.DDNSSecret,
	ddnsRec *storage.DDNSRecord,
	whRec storage.WebhookRecord,
) {
	t.Helper()

	whRec.Headers = map[string]string{
		"Authorization": storage.SecretMask,
		"X-New":         "1",
	}
	mustNoErr(t, db.UpdateWebhookRecord(ctx, whRec), "UpdateWebhookRecord")

	gotWH, err := db.GetWebhookRecord(ctx, whRec.ID)
	mustNoErr(t, err, "GetWebhookRecord")
	wantHeaders := map[string]string{
		"Authorization": "Bearer real-tok",
		"X-New":         "1",
	}
	if !reflect.DeepEqual(gotWH.Headers, wantHeaders) {
		t.Fatalf("webhook headers mismatch: got %+v, want %+v", gotWH.Headers, wantHeaders)
	}

	// Explicit secret rotation propagates through GetDDNSRecord JOIN, and in-use secret deletion is blocked.
	sec.Credentials = map[string]string{
		"access_key": "AKIA111-UPDATED",
		"secret_key": "rotated-aws-secret",
	}
	mustNoErr(t, db.UpdateDDNSSecret(ctx, sec), "UpdateDDNSSecret(rotate)")
	gotDDNS, err := db.GetDDNSRecord(ctx, ddnsRec.ID)
	mustNoErr(t, err, "GetDDNSRecord(rotate)")
	if gotDDNS.Credentials["secret_key"] != "rotated-aws-secret" || gotDDNS.TTL != 120 {
		t.Fatalf("expected rotated secret via JOIN, got %+v", gotDDNS)
	}

	if delInUseErr := db.DeleteDDNSSecret(ctx, sec.ID); !errors.Is(delInUseErr, storage.ErrSecretInUse) {
		t.Fatalf("expected ErrSecretInUse when deleting referenced secret, got %v", delInUseErr)
	}

	mustNoErr(t, db.DeleteDDNSRecord(ctx, ddnsRec.ID), "DeleteDDNSRecord")
	mustNotFound(t, db.DeleteDDNSRecord(ctx, ddnsRec.ID), "DeleteDDNSRecord missing")
	mustNotFound(t, db.UpdateDDNSRecord(ctx, *ddnsRec), "UpdateDDNSRecord missing")

	mustNoErr(t, db.DeleteDDNSSecret(ctx, sec.ID), "DeleteDDNSSecret after rule deleted")
	mustNoErr(t, db.DeleteDDNSSecret(ctx, cfSec.ID), "DeleteDDNSSecret(cf-token)")
	mustNotFound(t, db.DeleteDDNSSecret(ctx, sec.ID), "DeleteDDNSSecret missing")
	mustNotFound(t, db.UpdateDDNSSecret(ctx, sec), "UpdateDDNSSecret missing")

	mustNoErr(t, db.DeleteWebhookRecord(ctx, whRec.ID), "DeleteWebhookRecord")
	mustNotFound(t, db.DeleteWebhookRecord(ctx, whRec.ID), "DeleteWebhookRecord missing")
	mustNotFound(t, db.UpdateWebhookRecord(ctx, whRec), "UpdateWebhookRecord missing")
}

func TestExportBackupMasksSecretsByDefault(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)
	populateSampleConfig(ctx, t, db)

	// SeedIfEmpty returns false when tables already have rows.
	seeded, err := db.SeedIfEmpty(ctx, storage.BackupPayload{})
	mustNoErr(t, err, "SeedIfEmpty on non-empty DB")
	if seeded {
		t.Fatal("expected SeedIfEmpty=false when tables already populated")
	}

	maskedBackup, err := db.ExportBackup(ctx, false)
	mustNoErr(t, err, "ExportBackup(false)")
	if len(maskedBackup.Secrets) != 1 ||
		maskedBackup.Secrets[0].Credentials["access_key"] != "AKIA999" ||
		maskedBackup.Secrets[0].Credentials["secret_key"] != storage.SecretMask {
		t.Fatalf("expected visible access_key and masked secret_key, got %+v", maskedBackup.Secrets)
	}
	if len(maskedBackup.DDNS) != 1 || maskedBackup.DDNS[0].Secret != "aws-999" {
		t.Fatalf("expected DDNS referencing aws-999, got %+v", maskedBackup.DDNS)
	}
	if len(maskedBackup.Webhooks) != 1 || maskedBackup.Webhooks[0].Headers["Authorization"] != storage.SecretMask {
		t.Fatalf("expected masked webhook header, got %+v", maskedBackup.Webhooks)
	}
	if maskedBackup.Webhooks[0].Enabled == nil || *maskedBackup.Webhooks[0].Enabled {
		t.Fatalf("expected disabled webhook preserved in backup, got %+v", maskedBackup.Webhooks[0])
	}

	rawBackup, err := db.ExportBackup(ctx, true)
	mustNoErr(t, err, "ExportBackup(true)")
	if rawBackup.Secrets[0].Credentials["secret_key"] != "top-secret-aws" || rawBackup.Webhooks[0].Headers["Authorization"] != "Bearer secret-tok" {
		t.Fatalf("expected raw secrets in ExportBackup(true), got %+v", rawBackup)
	}

	verifyImportMergeAndReplace(ctx, t, db, &maskedBackup)
}

func populateSampleConfig(ctx context.Context, t *testing.T, db *storage.DB) {
	t.Helper()
	mustNoErr(t, db.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM:        "alice",
		IP:         "198.51.100.5",
		LastUpdate: 1700000111,
	}), "UpsertWhoRecord(alice)")
	mustNoErr(t, db.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM:     "group",
		IsAlias: true,
		Alias:   []string{"alice"},
	}), "UpsertWhoRecord(group)")

	sec, err := db.CreateDDNSSecret(ctx, storage.DDNSSecret{
		Name:     "aws-999",
		Provider: "route53",
		Credentials: map[string]string{
			"access_key": "AKIA999",
			"secret_key": "top-secret-aws",
		},
	})
	mustNoErr(t, err, "CreateDDNSSecret")

	_, err = db.CreateDDNSRecord(ctx, storage.DDNSRecord{
		IAM:      "alice",
		Provider: "route53",
		SecretID: sec.ID,
		Domain:   "alice.example.com",
		ZoneID:   "Z999",
		TTL:      300,
		Enabled:  true,
	})
	mustNoErr(t, err, "CreateDDNSRecord")

	_, err = db.CreateWebhookRecord(ctx, storage.WebhookRecord{
		IAM:     "alice",
		URL:     "https://example.com/webhook",
		Method:  http.MethodPost,
		Headers: map[string]string{"Authorization": "Bearer secret-tok"},
		Enabled: false,
	})
	mustNoErr(t, err, "CreateWebhookRecord")

	_, err = db.CreateTouchRecord(ctx, storage.TouchRecordRow{
		IAM:     "alice",
		Path:    "/var/run/who/alice.json",
		Enabled: true,
	})
	mustNoErr(t, err, "CreateTouchRecord")
}

func verifyImportMergeAndReplace(ctx context.Context, t *testing.T, db *storage.DB, maskedBackup *storage.BackupPayload) {
	t.Helper()

	if badErr := db.ImportBackup(ctx, *maskedBackup, "invalid"); badErr == nil {
		t.Fatal("expected error for invalid import mode")
	}

	mergePayload := *maskedBackup
	mergePayload.Who = append([]storage.BackupWhoEntry(nil), maskedBackup.Who...)
	for i := range mergePayload.Who {
		if mergePayload.Who[i].IAM == "alice" {
			mergePayload.Who[i].LastUpdate = 0
		}
	}
	mergePayload.Who = append(mergePayload.Who, storage.BackupWhoEntry{IAM: "bob", IP: "203.0.113.8"})
	mustNoErr(t, db.ImportBackup(ctx, mergePayload, "merge"), "ImportBackup(merge)")

	aliceAfterMerge, aliceErr := db.GetWhoRecord(ctx, "alice")
	mustNoErr(t, aliceErr, "GetWhoRecord(alice) after merge")
	if aliceAfterMerge.LastUpdate != 1700000111 {
		t.Fatalf("expected merge with unchanged IP and LastUpdate=0 to preserve LastUpdate=1700000111, got %d", aliceAfterMerge.LastUpdate)
	}

	ddnsAfterMerge, err := db.ListDDNSRecords(ctx)
	mustNoErr(t, err, "ListDDNSRecords after merge")
	if len(ddnsAfterMerge) != 1 || ddnsAfterMerge[0].Credentials["secret_key"] != "top-secret-aws" {
		t.Fatalf("expected 1 DDNS record with preserved secret after merge, got %+v", ddnsAfterMerge)
	}
	whAfterMerge, err := db.ListWebhookRecords(ctx)
	mustNoErr(t, err, "ListWebhookRecords after merge")
	if len(whAfterMerge) != 1 || whAfterMerge[0].Headers["Authorization"] != "Bearer secret-tok" {
		t.Fatalf("expected 1 webhook with preserved header after merge, got %+v", whAfterMerge)
	}
	bobRec, bobErr := db.GetWhoRecord(ctx, "bob")
	mustNoErr(t, bobErr, "GetWhoRecord(bob)")
	if bobRec.LastUpdate <= 0 {
		t.Fatalf("expected fresh merge insert with IP and LastUpdate=0 to set LastUpdate > 0, got %d", bobRec.LastUpdate)
	}

	// Replace with masked backup onto DB that currently has FK-linked ddns_entries -> ddns_secrets:
	// must delete in FK-safe order, insert secrets before ddns, and strip SecretMask to "".
	mustNoErr(t, db.ImportBackup(ctx, *maskedBackup, "replace"), "ImportBackup(replace masked)")
	secsAfterMaskedReplace, err := db.ListDDNSSecrets(ctx)
	mustNoErr(t, err, "ListDDNSSecrets after masked replace")
	if len(secsAfterMaskedReplace) != 1 || secsAfterMaskedReplace[0].Credentials["secret_key"] != "" {
		t.Fatalf("expected masked secret stripped to empty string on replace, got %+v", secsAfterMaskedReplace)
	}

	// Importing DDNS referencing unknown secret must fail cleanly.
	badRefErr := db.ImportBackup(ctx, storage.BackupPayload{
		DDNS: []storage.BackupDDNSEntry{{IAM: "alice", Provider: "route53", Secret: "missing-sec", Domain: "alice.example.com", ZoneID: "Z1"}},
	}, "replace")
	if !errors.Is(badRefErr, storage.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for missing backup secret reference, got %v", badRefErr)
	}

	replacePayload := storage.BackupPayload{
		Who: []storage.BackupWhoEntry{{IAM: "charlie", IP: "192.0.2.55"}},
	}
	mustNoErr(t, db.ImportBackup(ctx, replacePayload, "replace"), "ImportBackup(replace)")

	whoAfterReplace, err := db.ListWhoRecords(ctx)
	mustNoErr(t, err, "ListWhoRecords after replace")
	if len(whoAfterReplace) != 1 || whoAfterReplace[0].IAM != "charlie" {
		t.Fatalf("expected only charlie after replace, got %+v", whoAfterReplace)
	}
	ddnsAfterReplace, err := db.ListDDNSRecords(ctx)
	mustNoErr(t, err, "ListDDNSRecords after replace")
	if len(ddnsAfterReplace) != 0 {
		t.Fatalf("expected 0 DDNS records after replace, got %d", len(ddnsAfterReplace))
	}
}

func TestSchemaV1ToV2Migration(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "v1-upgrade")
	rawDBPath := filepath.Join(dir, "who.db")

	dbInit, err := storage.Open(dir)
	mustNoErr(t, err, "initial Open")
	mustNoErr(t, dbInit.UpsertWhoRecord(ctx, storage.WhoRecord{IAM: "keepme", IP: "198.51.100.42", LastUpdate: 1700000123}), "UpsertWhoRecord")
	mustNoErr(t, dbInit.Close(), "Close initial")

	// Downgrade meta['schema_version'] to '1' and replace ddns tables with v1 layout to simulate an existing v1 database.
	rawSQL, err := sql.Open("sqlite", "file:"+filepath.ToSlash(rawDBPath))
	mustNoErr(t, err, "sql.Open raw v1")
	_, err = rawSQL.ExecContext(ctx, `
		DROP TABLE IF EXISTS ddns_entries;
		DROP TABLE IF EXISTS ddns_secrets;
		CREATE TABLE ddns_entries (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			iam TEXT NOT NULL,
			provider TEXT NOT NULL,
			domain TEXT NOT NULL,
			ip_version TEXT NOT NULL DEFAULT '',
			zone_id TEXT NOT NULL DEFAULT '',
			access_key TEXT NOT NULL DEFAULT '',
			secret_key TEXT NOT NULL DEFAULT '',
			ttl INTEGER NOT NULL DEFAULT 300,
			enabled INTEGER NOT NULL DEFAULT 1,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		);
		INSERT INTO ddns_entries (iam, provider, domain, zone_id, access_key, secret_key, ttl, enabled, created_at, updated_at)
		VALUES ('keepme', 'route53', 'old.example.com', 'ZOLD', 'AKIAOLD', 'SECOLD', 300, 1, 1, 1);
		INSERT INTO delivery_logs (iam, kind, target_id, target, status, http_status, error, duration_ms, created_at)
		VALUES
			('keepme', 'ddns', 1, 'old.example.com', 'error', 403, 'stale v1 ddns error', 12, 100),
			('keepme', 'webhook', 1, 'https://hooks.example.com/v1', 'ok', 200, '', 8, 100);
		UPDATE meta SET value = '1' WHERE key = 'schema_version';
	`)
	mustNoErr(t, err, "simulate v1 schema")
	mustNoErr(t, rawSQL.Close(), "rawSQL.Close")

	upgraded, err := storage.Open(dir)
	mustNoErr(t, err, "Open upgraded v1->v2")
	defer func() { _ = upgraded.Close() }()

	kept, err := upgraded.GetWhoRecord(ctx, "keepme")
	mustNoErr(t, err, "GetWhoRecord after v1->v2")
	if kept.IP != "198.51.100.42" {
		t.Fatalf("expected who_entries preserved across v1->v2, got %+v", kept)
	}

	latestByTarget, err := upgraded.LatestDeliveriesByTarget(ctx)
	mustNoErr(t, err, "LatestDeliveriesByTarget")
	if _, hasStaleDDNS := latestByTarget["ddns:1"]; hasStaleDDNS {
		t.Fatalf("expected stale v1 ddns delivery_logs purged on v1->v2, got %+v", latestByTarget["ddns:1"])
	}
	if _, hasWH := latestByTarget["webhook:1"]; !hasWH {
		t.Fatalf("expected non-ddns delivery_logs preserved on v1->v2, got %+v", latestByTarget)
	}

	sec, err := upgraded.CreateDDNSSecret(ctx, storage.DDNSSecret{
		Name:        "v2-sec",
		Provider:    "route53",
		Credentials: map[string]string{"access_key": "AKIAV2", "secret_key": "SECV2"},
	})
	mustNoErr(t, err, "CreateDDNSSecret on migrated DB")
	if sec.ID <= 0 {
		t.Fatalf("expected positive secret ID, got %d", sec.ID)
	}
}

func TestSchemaV2ToV3SessionsEmailVerified(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "v2-upgrade")
	rawDBPath := filepath.Join(dir, "who.db")

	dbInit, err := storage.Open(dir)
	mustNoErr(t, err, "initial Open")
	mustNoErr(t, dbInit.Close(), "Close initial")

	// Downgrade sessions table and schema_version to v2 layout without email_verified.
	futureExp := time.Now().Add(24 * time.Hour).Unix()
	rawSQL, err := sql.Open("sqlite", "file:"+filepath.ToSlash(rawDBPath))
	mustNoErr(t, err, "sql.Open raw v2")
	_, err = rawSQL.ExecContext(ctx, `
		DROP TABLE sessions;
		CREATE TABLE sessions (
			token_hash TEXT PRIMARY KEY,
			sub TEXT NOT NULL,
			email TEXT NOT NULL DEFAULT '',
			name TEXT NOT NULL DEFAULT '',
			ip TEXT NOT NULL DEFAULT '',
			user_agent TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			last_seen_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL
		);
		CREATE INDEX idx_sessions_expires_at ON sessions (expires_at);
		INSERT INTO sessions (token_hash, sub, email, name, ip, user_agent, created_at, last_seen_at, expires_at)
		VALUES ('v2-legacy-hash', 'sub-v2', 'legacy@example.org', 'Legacy User', '198.51.100.2', 'OldUA/1.0', 1700000000, 1700000100, ?);
		UPDATE meta SET value = '2' WHERE key = 'schema_version';
	`, futureExp)
	mustNoErr(t, err, "simulate v2 sessions table")
	mustNoErr(t, rawSQL.Close(), "rawSQL.Close")

	upgraded, err := storage.Open(dir)
	mustNoErr(t, err, "Open upgraded v2->v3")
	defer func() { _ = upgraded.Close() }()

	legacySess, err := upgraded.GetValidSession(ctx, "v2-legacy-hash")
	mustNoErr(t, err, "GetValidSession(v2-legacy-hash)")
	if legacySess.EmailVerified {
		t.Fatalf("expected existing v2 session to default EmailVerified=false, got %+v", legacySess)
	}
	if legacySess.Email != "legacy@example.org" || legacySess.Sub != "sub-v2" {
		t.Fatalf("unexpected legacy session fields: %+v", legacySess)
	}

	mustNoErr(t, upgraded.CreateSession(ctx, storage.Session{
		TokenHash:     "v3-verified-hash",
		Sub:           "sub-v3",
		Email:         "verified@example.org",
		EmailVerified: true,
		Name:          "Verified User",
		ExpiresAt:     futureExp,
	}), "CreateSession(v3-verified-hash)")

	verifiedSess, err := upgraded.GetValidSession(ctx, "v3-verified-hash")
	mustNoErr(t, err, "GetValidSession(v3-verified-hash)")
	if !verifiedSess.EmailVerified {
		t.Fatalf("expected EmailVerified=true round-trip, got %+v", verifiedSess)
	}

	allSessions, err := upgraded.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions")
	if len(allSessions) != 2 {
		t.Fatalf("expected 2 sessions after v2->v3 upgrade, got %d", len(allSessions))
	}
	byHash := map[string]storage.Session{}
	for _, s := range allSessions {
		byHash[s.TokenHash] = s
	}
	if byHash["v2-legacy-hash"].EmailVerified || !byHash["v3-verified-hash"].EmailVerified {
		t.Fatalf("unexpected ListSessions EmailVerified states: %+v", byHash)
	}

	checkSQL, err := sql.Open("sqlite", "file:"+filepath.ToSlash(rawDBPath))
	mustNoErr(t, err, "sql.Open check schema_version")
	defer func() { _ = checkSQL.Close() }()
	var schemaVer string
	mustNoErr(t, checkSQL.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&schemaVer), "read schema_version")
	if schemaVer != "3" {
		t.Fatalf("schema_version = %q, want \"3\"", schemaVer)
	}
}

func TestIPHistoryHydratesDeliveriesAndAliases(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	h1, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "juliav4",
		OldIP:     "198.51.100.1",
		NewIP:     "198.51.100.2",
		Source:    "iam",
		ClientIP:  "198.51.100.2",
		CreatedAt: 1700001000,
	})
	mustNoErr(t, err, "RecordIPChange h1")

	h2, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "juliav6",
		NewIP:     "2001:db8::2",
		Source:    "iam",
		ClientIP:  "2001:db8::2",
		CreatedAt: 1700002000,
	})
	mustNoErr(t, err, "RecordIPChange h2")

	_, err = db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "other",
		NewIP:     "203.0.113.1",
		Source:    "admin",
		CreatedAt: 1700003000,
	})
	mustNoErr(t, err, "RecordIPChange other")

	seedSampleDeliveries(ctx, t, db, h1)

	latest, err := db.LatestDeliveriesByTarget(ctx)
	mustNoErr(t, err, "LatestDeliveriesByTarget")
	if len(latest) != 1 || latest["ddns:42"].Status != "error" || latest["ddns:42"].HTTPStatus != http.StatusForbidden {
		t.Fatalf("unexpected LatestDeliveriesByTarget: %+v", latest)
	}

	verifyIPHistoryQueries(ctx, t, db, h1, h2)
}

func seedSampleDeliveries(ctx context.Context, t *testing.T, db *storage.DB, h1 int64) {
	t.Helper()

	mustNoErr(t, db.InsertDeliveryLog(ctx, storage.DeliveryLogEntry{
		HistoryID:  h1,
		IAM:        "juliav4",
		Kind:       "ddns",
		TargetID:   42,
		Target:     "julia.example.com",
		Status:     "ok",
		HTTPStatus: http.StatusOK,
		DurationMs: 115,
		CreatedAt:  1700001000500,
	}), "InsertDeliveryLog linked")

	mustNoErr(t, db.InsertDeliveryLog(ctx, storage.DeliveryLogEntry{
		HistoryID:  0,
		IAM:        "juliav4",
		Kind:       "ddns",
		TargetID:   42,
		Target:     "julia.example.com",
		Status:     "error",
		HTTPStatus: http.StatusForbidden,
		DurationMs: 80,
		Error:      "InvalidClientTokenId",
		CreatedAt:  1700004000000,
	}), "InsertDeliveryLog standalone")

	mustNoErr(t, db.InsertDeliveryLog(ctx, storage.DeliveryLogEntry{
		HistoryID: 0,
		IAM:       "juliav4",
		Kind:      "touch",
		TargetID:  0,
		Target:    "/tmp/ad-hoc.json",
		Status:    "ok",
		CreatedAt: 1700005000000,
	}), "InsertDeliveryLog target_id=0")
}

func verifyIPHistoryQueries(ctx context.Context, t *testing.T, db *storage.DB, h1, h2 int64) {
	t.Helper()

	v4History, nextCursor, err := db.QueryIPHistory(ctx, "juliav4", nil, 10, 0)
	mustNoErr(t, err, "QueryIPHistory(juliav4)")
	if nextCursor != 0 || len(v4History) != 1 || v4History[0].ID != h1 || len(v4History[0].Deliveries) != 1 {
		t.Fatalf("unexpected juliav4 history: %+v (next=%d)", v4History, nextCursor)
	}

	aliasPage1, cursor1, err := db.QueryIPHistory(ctx, "julia", []string{"juliav4", "juliav6"}, 1, 0)
	mustNoErr(t, err, "QueryIPHistory(alias page1)")
	if len(aliasPage1) != 1 || aliasPage1[0].ID != h2 || cursor1 == 0 {
		t.Fatalf("unexpected alias page1: %+v (cursor=%d)", aliasPage1, cursor1)
	}
	if aliasPage1[0].Deliveries == nil || len(aliasPage1[0].Deliveries) != 0 {
		t.Fatalf("expected non-nil empty Deliveries slice on h2, got %#v", aliasPage1[0].Deliveries)
	}

	aliasPage2, cursor2, err := db.QueryIPHistory(ctx, "julia", []string{"juliav4", "juliav6"}, 1, cursor1)
	mustNoErr(t, err, "QueryIPHistory(alias page2)")
	if len(aliasPage2) != 1 || aliasPage2[0].ID != h1 || cursor2 != 0 || len(aliasPage2[0].Deliveries) != 1 {
		t.Fatalf("unexpected alias page2: %+v (cursor=%d)", aliasPage2, cursor2)
	}
}

func TestAccessLogsFilterHistogramAndPrune(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	// Empty table histogram auto-window + empty batch no-op.
	mustNoErr(t, db.BatchInsertAccessLogs(ctx, nil), "BatchInsertAccessLogs(nil)")
	emptyPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{})
	mustNoErr(t, err, "QueryAccessLogs(empty)")
	if len(emptyPage.Items) != 0 || len(emptyPage.Histogram) != 24 {
		t.Fatalf("unexpected empty access page: %+v", emptyPage)
	}

	nowMs := time.Now().UnixMilli()
	oldMs := nowMs - int64(45*24*time.Hour/time.Millisecond)
	winStart := nowMs - 24_000

	mustNoErr(t, db.BatchInsertAccessLogs(ctx, sampleAccessEntries(winStart, oldMs)), "BatchInsertAccessLogs")

	verifyAccessPaginationAndHistogram(ctx, t, db, winStart, nowMs)
	verifyAccessFieldFilters(ctx, t, db, winStart, nowMs)
	verifyAuditOverviewAndPrune(ctx, t, db, nowMs, oldMs)
}

func sampleAccessEntries(winStart, oldMs int64) []storage.AccessLogEntry {
	return []storage.AccessLogEntry{
		{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       "/iam/alice",
			IAM:        "alice",
			ClientIP:   "198.51.100.1",
			ResultIP:   "198.51.100.1",
			StatusCode: http.StatusOK,
			Changed:    true,
			DurationUs: 320,
			CreatedAt:  winStart + 500,
		},
		{
			Kind:       "whois",
			Method:     http.MethodGet,
			Path:       "/whois/alice",
			IAM:        "alice",
			ClientIP:   "203.0.113.5",
			ResultIP:   "198.51.100.1",
			StatusCode: http.StatusOK,
			DurationUs: 90,
			CreatedAt:  winStart + 1500,
		},
		{
			Kind:       "whoami",
			Method:     http.MethodGet,
			Path:       "/whoami",
			ClientIP:   "203.0.113.5",
			ResultIP:   "203.0.113.5",
			StatusCode: http.StatusOK,
			DurationUs: 40,
			CreatedAt:  winStart + 1600,
		},
		{
			Kind:       "whoami_headers",
			Method:     http.MethodGet,
			Path:       "/whoami/headers",
			ClientIP:   "203.0.113.5",
			StatusCode: http.StatusOK,
			DurationUs: 55,
			CreatedAt:  winStart + 1700,
		},
		{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       "/iam/alice",
			IAM:        "alice",
			ClientIP:   "192.0.2.99",
			StatusCode: http.StatusUnauthorized,
			DurationUs: 35,
			CreatedAt:  winStart + 23_500,
		},
		{
			Kind:       "whoami",
			Method:     http.MethodGet,
			Path:       "/whoami",
			ClientIP:   "192.0.2.1",
			StatusCode: http.StatusOK,
			CreatedAt:  oldMs,
		},
	}
}

func verifyAccessPaginationAndHistogram(ctx context.Context, t *testing.T, db *storage.DB, winStart, winEnd int64) {
	t.Helper()

	page1, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		FromMs:  winStart,
		ToMs:    winEnd,
		Limit:   2,
		Buckets: 24,
	})
	mustNoErr(t, err, "QueryAccessLogs page1")
	if len(page1.Items) != 2 || page1.NextCursor == 0 || len(page1.Histogram) != 24 {
		t.Fatalf("unexpected page1: len=%d cursor=%d buckets=%d", len(page1.Items), page1.NextCursor, len(page1.Histogram))
	}
	if page1.Histogram[0].IAM != 1 || page1.Histogram[1].Whois != 1 || page1.Histogram[1].Whoami != 2 || page1.Histogram[23].IAM != 1 {
		t.Fatalf("unexpected histogram counts: b0=%+v b1=%+v b23=%+v", page1.Histogram[0], page1.Histogram[1], page1.Histogram[23])
	}

	page2, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		FromMs:  winStart,
		ToMs:    winEnd,
		Limit:   10,
		Cursor:  page1.NextCursor,
		Buckets: 24,
	})
	mustNoErr(t, err, "QueryAccessLogs page2")
	if len(page2.Items) != 3 || page2.NextCursor != 0 {
		t.Fatalf("expected 3 items and cursor=0, got len=%d cursor=%d", len(page2.Items), page2.NextCursor)
	}
}

func verifyAccessFieldFilters(ctx context.Context, t *testing.T, db *storage.DB, winStart, winEnd int64) {
	t.Helper()

	changedPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		FromMs:      winStart,
		ToMs:        winEnd,
		ChangedOnly: true,
	})
	mustNoErr(t, err, "QueryAccessLogs(ChangedOnly)")
	if len(changedPage.Items) != 1 || !changedPage.Items[0].Changed {
		t.Fatalf("unexpected ChangedOnly items: %+v", changedPage.Items)
	}

	errPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		FromMs:     winStart,
		ToMs:       winEnd,
		ErrorsOnly: true,
	})
	mustNoErr(t, err, "QueryAccessLogs(ErrorsOnly)")
	if len(errPage.Items) != 1 || errPage.Items[0].StatusCode != http.StatusUnauthorized {
		t.Fatalf("unexpected ErrorsOnly items: %+v", errPage.Items)
	}

	filteredPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		Kind:     "whois",
		IAM:      "alice",
		ClientIP: "203.0.113.5",
		Query:    "alice",
	})
	mustNoErr(t, err, "QueryAccessLogs(field filters)")
	if len(filteredPage.Items) != 1 || filteredPage.Items[0].Kind != "whois" {
		t.Fatalf("unexpected field-filtered items: %+v", filteredPage.Items)
	}
}

func verifyAuditOverviewAndPrune(ctx context.Context, t *testing.T, db *storage.DB, nowMs, oldMs int64) {
	t.Helper()

	mustNoErr(t, db.InsertAuditLog(ctx, storage.AuditLogEntry{
		ActorSub:   "sub-1",
		ActorEmail: "owner@example.org",
		Category:   "auth",
		Action:     "login",
		Summary:    "Signed in via OIDC",
		CreatedAt:  oldMs,
	}), "InsertAuditLog(old)")

	mustNoErr(t, db.InsertAuditLog(ctx, storage.AuditLogEntry{
		ActorSub:   "sub-1",
		ActorEmail: "owner@example.org",
		Category:   "record",
		Action:     "record.create",
		Target:     "alice",
		Summary:    "Created record alice",
		CreatedAt:  nowMs,
	}), "InsertAuditLog(new)")

	auditPage1, auditCursor, err := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Limit: 1})
	mustNoErr(t, err, "QueryAuditLogs(page1)")
	if len(auditPage1) != 1 || auditCursor == 0 {
		t.Fatalf("expected 1 audit item and cursor, got %+v cursor=%d", auditPage1, auditCursor)
	}
	auditPage2, auditCursor2, err := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Limit: 5, Cursor: auditCursor})
	mustNoErr(t, err, "QueryAuditLogs(page2)")
	if len(auditPage2) != 1 || auditCursor2 != 0 {
		t.Fatalf("expected 1 remaining audit item, got %+v cursor=%d", auditPage2, auditCursor2)
	}

	filteredAudit, _, err := db.QueryAuditLogs(ctx, storage.AuditLogFilter{Category: "record", Query: "alice"})
	mustNoErr(t, err, "QueryAuditLogs(filtered)")
	if len(filteredAudit) != 1 || filteredAudit[0].Action != "record.create" {
		t.Fatalf("unexpected filtered audit items: %+v", filteredAudit)
	}

	oldHistID, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "alice",
		NewIP:     "198.51.100.0",
		Source:    "iam",
		CreatedAt: oldMs / 1000,
	})
	mustNoErr(t, err, "RecordIPChange(old)")

	mustNoErr(t, db.InsertDeliveryLog(ctx, storage.DeliveryLogEntry{
		HistoryID: oldHistID,
		IAM:       "alice",
		Kind:      "touch",
		TargetID:  1,
		Target:    "/tmp/alice.json",
		Status:    "error",
		Error:     "permission denied",
		CreatedAt: nowMs,
	}), "InsertDeliveryLog(err)")

	overview, err := db.OverviewStats(ctx, 0)
	mustNoErr(t, err, "OverviewStats")
	if overview.IAMHits24h != 2 || overview.WhoisHits24h != 1 || overview.WhoamiHits24h != 2 || overview.DeliveryErrors24h != 1 {
		t.Fatalf("unexpected OverviewStats: %+v", overview)
	}
	assertOverviewRecentErrorTransition(t, overview.RecentErrors, oldHistID, "198.51.100.0", "iam")

	pruneRes1, err := db.PruneLogs(ctx, storage.Settings{
		AccessLogRetentionDays: 30,
		AuditLogRetentionDays:  30,
		IPHistoryRetentionDays: 0,
	})
	mustNoErr(t, err, "PruneLogs(history=0)")
	if pruneRes1.AccessDeleted != 1 || pruneRes1.AuditDeleted != 1 || pruneRes1.HistoryDeleted != 0 {
		t.Fatalf("unexpected pruneRes1: %+v", pruneRes1)
	}

	pruneRes2, err := db.PruneLogs(ctx, storage.Settings{
		AccessLogRetentionDays: 30,
		AuditLogRetentionDays:  30,
		IPHistoryRetentionDays: 30,
	})
	mustNoErr(t, err, "PruneLogs(history=30)")
	if pruneRes2.HistoryDeleted != 1 {
		t.Fatalf("expected HistoryDeleted=1, got %+v", pruneRes2)
	}
}

func assertOverviewRecentErrorTransition(
	t *testing.T,
	entries []storage.DeliveryLogEntry,
	wantHistoryID int64,
	wantNewIP, wantSource string,
) {
	t.Helper()
	if len(entries) != 1 {
		t.Fatalf("expected 1 recent delivery error, got %+v", entries)
	}
	got := entries[0]
	if got.HistoryID != wantHistoryID || got.NewIP != wantNewIP || got.Source != wantSource {
		t.Fatalf("expected hydrated ip_history fields (history=%d newIP=%q source=%q), got %+v", wantHistoryID, wantNewIP, wantSource, got)
	}
}

func TestSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	if emptyErr := db.CreateSession(ctx, storage.Session{}); emptyErr == nil {
		t.Fatal("expected error for empty session token_hash")
	}

	now := time.Now().Unix()
	activeHash := "abcdef1234567890abcdef1234567890abcdef1234567890abcdef1234567890"
	secondHash := "fedcba0987654321fedcba0987654321fedcba0987654321fedcba0987654321"
	expiredHash := "0000111122223333444455556666777788889999aaaabbbbccccddddeeeeffff"

	mustNoErr(t, db.CreateSession(ctx, storage.Session{
		TokenHash:  activeHash,
		Sub:        "user-1",
		Email:      "owner@example.org",
		Name:       "Owner",
		IP:         "198.51.100.7",
		UserAgent:  "TestBrowser/1.0",
		CreatedAt:  now - 60,
		LastSeenAt: now - 60,
		ExpiresAt:  now + 3600,
	}), "CreateSession(active)")

	mustNoErr(t, db.CreateSession(ctx, storage.Session{
		TokenHash: secondHash,
		Sub:       "user-1",
		ExpiresAt: now + 3600,
	}), "CreateSession(second)")

	mustNoErr(t, db.CreateSession(ctx, storage.Session{
		TokenHash:  expiredHash,
		Sub:        "user-1",
		CreatedAt:  now - 7200,
		LastSeenAt: now - 7200,
		ExpiresAt:  now - 10,
	}), "CreateSession(expired)")

	got, err := db.GetValidSession(ctx, activeHash)
	mustNoErr(t, err, "GetValidSession(active)")
	if got.Email != "owner@example.org" || got.TokenHash != activeHash {
		t.Fatalf("unexpected active session: %+v", got)
	}

	_, expErr := db.GetValidSession(ctx, expiredHash)
	mustNotFound(t, expErr, "GetValidSession(expired)")

	mustNoErr(t, db.TouchSession(ctx, activeHash), "TouchSession")
	mustNotFound(t, db.TouchSession(ctx, "missing"), "TouchSession(missing)")

	sessions, err := db.ListSessions(ctx)
	mustNoErr(t, err, "ListSessions")
	if len(sessions) != 2 {
		t.Fatalf("expected 2 active sessions in ListSessions, got %d", len(sessions))
	}

	pruned, err := db.PruneExpiredSessions(ctx)
	mustNoErr(t, err, "PruneExpiredSessions")
	if pruned != 1 {
		t.Fatalf("expected 1 expired session pruned, got %d", pruned)
	}

	if emptyPrefixErr := db.DeleteSessionByPrefix(ctx, ""); emptyPrefixErr == nil {
		t.Fatal("expected error on empty prefix")
	}
	mustNoErr(t, db.DeleteSessionByPrefix(ctx, "abcdef123456"), "DeleteSessionByPrefix")
	mustNotFound(t, db.DeleteSessionByPrefix(ctx, "abcdef123456"), "DeleteSessionByPrefix again")

	mustNoErr(t, db.DeleteSession(ctx, secondHash), "DeleteSession")
	_, delErr := db.GetValidSession(ctx, secondHash)
	mustNotFound(t, delErr, "GetValidSession after DeleteSession")
}

func TestConcurrentReadsAndWritesNoSQLiteBusy(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	var wg sync.WaitGroup
	errCh := make(chan error, 32)

	for worker := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			name := fmt.Sprintf("host-%d", id)
			if err := db.UpsertWhoRecord(ctx, storage.WhoRecord{IAM: name, IP: "198.51.100.1"}); err != nil {
				errCh <- err
				return
			}
			if _, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
				IAM:    name,
				NewIP:  "198.51.100.2",
				Source: "iam",
			}); err != nil {
				errCh <- err
				return
			}
			if err := db.BatchInsertAccessLogs(ctx, []storage.AccessLogEntry{
				{Kind: "iam", Method: http.MethodGet, Path: "/iam/" + name, IAM: name, StatusCode: http.StatusOK, Changed: true},
			}); err != nil {
				errCh <- err
				return
			}
			if _, err := db.OverviewStats(ctx, 0); err != nil {
				errCh <- err
				return
			}
		}(worker)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent DB operation failed: %v", err)
	}
}

func TestLogsStructuredFiltersPaginationTopAndFacets(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	baseMs := int64(1700000000000)
	verifyStructuredAccessLogs(ctx, t, db, baseMs)
	verifyStructuredAuditLogs(ctx, t, db, baseMs)
	verifyStructuredIPHistoryPage(ctx, t, db)
}

func verifyStructuredAccessLogs(ctx context.Context, t *testing.T, db *storage.DB, baseMs int64) {
	t.Helper()

	mustNoErr(t, db.BatchInsertAccessLogs(ctx, sampleStructuredAccessEntries(baseMs)), "BatchInsertAccessLogs(structured)")

	verifyStructuredAccessFilters(ctx, t, db)
	verifyStructuredAccessPagination(ctx, t, db, baseMs)
	verifyStructuredAccessTopAndFacets(ctx, t, db, baseMs)
}

func sampleStructuredAccessEntries(baseMs int64) []storage.AccessLogEntry {
	return []storage.AccessLogEntry{
		{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       "/iam/alpha",
			IAM:        "alpha",
			ClientIP:   "198.51.100.1",
			ResultIP:   "198.51.100.1",
			StatusCode: http.StatusOK,
			Changed:    true,
			DurationUs: 100,
			UserAgent:  "OpenWrt/23.05 uclient-fetch",
			CreatedAt:  baseMs + 1000,
		},
		{
			Kind:       "iam",
			Method:     http.MethodGet,
			Path:       "/iam/alpha",
			IAM:        "alpha",
			ClientIP:   "198.51.100.2",
			StatusCode: http.StatusUnauthorized,
			Changed:    false,
			DurationUs: 50,
			UserAgent:  "curl/8.5.0",
			CreatedAt:  baseMs + 2000,
		},
		{
			Kind:       "iam",
			Method:     http.MethodHead,
			Path:       "/iam/beta",
			IAM:        "beta",
			ClientIP:   "198.51.100.3",
			StatusCode: http.StatusInternalServerError,
			Changed:    false,
			DurationUs: 70,
			UserAgent:  "OpenWrt/22.03",
			CreatedAt:  baseMs + 3000,
		},
		{
			Kind:       "whois",
			Method:     http.MethodGet,
			Path:       "/whois/alpha",
			IAM:        "alpha",
			ClientIP:   "203.0.113.10",
			ResultIP:   "2001:db8::1",
			StatusCode: http.StatusNotFound,
			Changed:    false,
			DurationUs: 40,
			UserAgent:  "curl/8.5.0",
			CreatedAt:  baseMs + 4000,
		},
		{
			Kind:       "whoami",
			Method:     http.MethodGet,
			Path:       "/whoami",
			ClientIP:   "2001:db8::1",
			ResultIP:   "2001:db8::1",
			StatusCode: http.StatusOK,
			Changed:    false,
			DurationUs: 20,
			UserAgent:  "Mozilla/5.0 (X11; Linux x86_64, rv:120.0)",
			CreatedAt:  baseMs + 5000,
		},
		{
			Kind:       "whoami_headers",
			Method:     http.MethodGet,
			Path:       "/whoami/headers",
			ClientIP:   "203.0.113.20",
			StatusCode: http.StatusOK,
			Changed:    false,
			DurationUs: 30,
			UserAgent:  "Go-http-client/2.0",
			CreatedAt:  baseMs + 6000,
		},
	}
}

func verifyStructuredAccessFilters(ctx context.Context, t *testing.T, db *storage.DB) {
	t.Helper()

	errClassPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		Statuses: []string{"4xx", "5xx"},
	})
	mustNoErr(t, err, "QueryAccessLogs(4xx OR 5xx)")
	if errClassPage.Total != 3 || len(errClassPage.Items) != 3 {
		t.Fatalf("expected 3 rows for 4xx OR 5xx, got total=%d len=%d", errClassPage.Total, len(errClassPage.Items))
	}

	iamErrPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		Endpoints: []string{"/iam"},
		Statuses:  []string{"4xx", "5xx"},
	})
	mustNoErr(t, err, "QueryAccessLogs(/iam AND (4xx OR 5xx))")
	if iamErrPage.Total != 2 || len(iamErrPage.Items) != 2 {
		t.Fatalf("expected 2 rows for /iam errors, got total=%d len=%d", iamErrPage.Total, len(iamErrPage.Items))
	}

	uaPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		UserAgents: []string{"openwrt"},
	})
	mustNoErr(t, err, "QueryAccessLogs(UserAgents=openwrt)")
	if uaPage.Total != 2 || len(uaPage.Items) != 2 {
		t.Fatalf("expected 2 OpenWrt rows, got total=%d len=%d", uaPage.Total, len(uaPage.Items))
	}

	ipPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		IPs: []string{"2001:db8::1"},
	})
	mustNoErr(t, err, "QueryAccessLogs(IPs=2001:db8::1)")
	if ipPage.Total != 2 || len(ipPage.Items) != 2 {
		t.Fatalf("expected 2 rows matching 2001:db8::1 in client_ip or result_ip, got total=%d len=%d", ipPage.Total, len(ipPage.Items))
	}
}

func verifyStructuredAccessPagination(ctx context.Context, t *testing.T, db *storage.DB, baseMs int64) {
	t.Helper()

	changedFalse := false
	unchangedPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		Changed:  &changedFalse,
		Page:     99,
		PageSize: 2,
	})
	mustNoErr(t, err, "QueryAccessLogs(Changed=false clamped page)")
	if unchangedPage.Total != 5 || unchangedPage.TotalPages != 3 || unchangedPage.Page != 3 || len(unchangedPage.Items) != 1 || unchangedPage.NextCursor != 0 {
		t.Fatalf("unexpected clamped unchanged page: total=%d totalPages=%d page=%d len=%d next=%d",
			unchangedPage.Total, unchangedPage.TotalPages, unchangedPage.Page, len(unchangedPage.Items), unchangedPage.NextCursor)
	}

	clampedAll, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		Page:     99,
		PageSize: 2,
	})
	mustNoErr(t, err, "QueryAccessLogs(clamped page=99)")
	if clampedAll.Total != 6 || clampedAll.TotalPages != 3 || clampedAll.Page != 3 || clampedAll.PageSize != 2 || len(clampedAll.Items) != 2 {
		t.Fatalf("unexpected clamped page=99: total=%d totalPages=%d page=%d pageSize=%d len=%d",
			clampedAll.Total, clampedAll.TotalPages, clampedAll.Page, clampedAll.PageSize, len(clampedAll.Items))
	}
	if clampedAll.Items[0].CreatedAt != baseMs+2000 || clampedAll.Items[1].CreatedAt != baseMs+1000 {
		t.Fatalf("expected oldest 2 rows on last page, got %+v", clampedAll.Items)
	}
}

func verifyStructuredAccessTopAndFacets(ctx context.Context, t *testing.T, db *storage.DB, baseMs int64) {
	t.Helper()

	topPage, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		FromMs:        baseMs,
		ToMs:          baseMs + 10_000,
		View:          "top",
		IncludeFacets: true,
	})
	mustNoErr(t, err, "QueryAccessLogs(view=top)")
	if len(topPage.Items) != 0 || topPage.Top == nil || topPage.Top.Total != 6 {
		t.Fatalf("unexpected Top page: items=%d top=%+v", len(topPage.Items), topPage.Top)
	}
	for _, groupKey := range []string{"endpoints", "iams", "clientIps", "statuses", "userAgents"} {
		if len(topPage.Top.Groups[groupKey]) == 0 {
			t.Fatalf("expected non-empty Top group %q, got %+v", groupKey, topPage.Top.Groups)
		}
	}
	assertTopGroupPercentSum(t, "access endpoints", topPage.Top.Groups["endpoints"], 100.0)
	assertTopGroupPercentSum(t, "access statuses", topPage.Top.Groups["statuses"], 100.0)
	firstEP := topPage.Top.Groups["endpoints"][0]
	if firstEP.Value != "iam" || firstEP.Count != 3 || firstEP.FilterKey != "endpoint" {
		t.Fatalf("unexpected top endpoint[0]: %+v", firstEP)
	}

	for _, facetKey := range []string{"iam", "ip", "method", "status", "user-agent"} {
		if len(topPage.Facets[facetKey]) == 0 {
			t.Fatalf("expected non-empty access facet %q, got %+v", facetKey, topPage.Facets)
		}
	}

	filteredTop, err := db.QueryAccessLogs(ctx, storage.AccessLogFilter{
		FromMs:        baseMs,
		ToMs:          baseMs + 10_000,
		Endpoints:     []string{"/iam"},
		View:          "top",
		IncludeFacets: true,
	})
	mustNoErr(t, err, "QueryAccessLogs(filtered top + facets)")
	if filteredTop.Top.Total != 3 {
		t.Fatalf("expected filtered Top.Total=3, got %d", filteredTop.Top.Total)
	}
	if !containsString(filteredTop.Facets["status"], "404") {
		t.Fatalf("expected facets to ignore active endpoint filter and include 404, got %+v", filteredTop.Facets["status"])
	}
}

func verifyStructuredAuditLogs(ctx context.Context, t *testing.T, db *storage.DB, baseMs int64) {
	t.Helper()

	auditEntries := []storage.AuditLogEntry{
		{ActorSub: "sub-1", ActorEmail: "admin@example.org", Category: "auth", Action: "login", Target: "session", IP: "198.51.100.1", Summary: "Login", CreatedAt: baseMs + 1000},
		{ActorSub: "sub-1", ActorEmail: "admin@example.org", Category: "record", Action: "record.create", Target: "alpha", IP: "198.51.100.1", Summary: "Create alpha", CreatedAt: baseMs + 2000},
		{ActorSub: "sub-2", ActorEmail: "ops@example.org", Category: "ddns", Action: "ddns.update", Target: "alpha.example.com", IP: "203.0.113.5", Summary: "Update DDNS", CreatedAt: baseMs + 3000},
		{ActorSub: "sub-2", ActorEmail: "ops@example.org", Category: "record", Action: "record.delete", Target: "beta", IP: "203.0.113.5", Summary: "Delete beta", CreatedAt: baseMs + 4000},
		{ActorSub: "", ActorEmail: "", Category: "settings", Action: "settings.prune", Target: "logs", IP: "", Summary: "Pruned logs", CreatedAt: baseMs + 5000},
	}
	for i := range auditEntries {
		mustNoErr(t, db.InsertAuditLog(ctx, auditEntries[i]), fmt.Sprintf("InsertAuditLog %d", i))
	}

	verifyStructuredAuditFiltersAndPage(ctx, t, db, baseMs)
	verifyStructuredAuditTopAndFacets(ctx, t, db, baseMs)
}

func verifyStructuredAuditFiltersAndPage(ctx context.Context, t *testing.T, db *storage.DB, baseMs int64) {
	t.Helper()

	winPage, err := db.QueryAuditLogsPage(ctx, storage.AuditLogFilter{
		FromMs: baseMs + 2000,
		ToMs:   baseMs + 4000,
	})
	mustNoErr(t, err, "QueryAuditLogsPage(time window)")
	if winPage.Total != 3 || len(winPage.Items) != 3 {
		t.Fatalf("expected 3 audit entries in window, got total=%d len=%d", winPage.Total, len(winPage.Items))
	}

	comboPage, err := db.QueryAuditLogsPage(ctx, storage.AuditLogFilter{
		Categories: []string{"record", "ddns"},
		Actors:     []string{"ops@example.org"},
	})
	mustNoErr(t, err, "QueryAuditLogsPage(category OR + actor AND)")
	if comboPage.Total != 2 || len(comboPage.Items) != 2 {
		t.Fatalf("expected 2 audit rows for (record|ddns) AND ops, got total=%d len=%d", comboPage.Total, len(comboPage.Items))
	}

	sysPage, err := db.QueryAuditLogsPage(ctx, storage.AuditLogFilter{
		Actors: []string{"system"},
	})
	mustNoErr(t, err, "QueryAuditLogsPage(actor=system)")
	if sysPage.Total != 1 || len(sysPage.Items) != 1 || sysPage.Items[0].Action != "settings.prune" {
		t.Fatalf("expected system actor row, got %+v", sysPage)
	}

	clampedAudit, err := db.QueryAuditLogsPage(ctx, storage.AuditLogFilter{
		Page:     99,
		PageSize: 2,
	})
	mustNoErr(t, err, "QueryAuditLogsPage(clamped)")
	if clampedAudit.Total != 5 || clampedAudit.TotalPages != 3 || clampedAudit.Page != 3 || len(clampedAudit.Items) != 1 {
		t.Fatalf("unexpected clamped audit page: total=%d totalPages=%d page=%d len=%d",
			clampedAudit.Total, clampedAudit.TotalPages, clampedAudit.Page, len(clampedAudit.Items))
	}
}

func verifyStructuredAuditTopAndFacets(ctx context.Context, t *testing.T, db *storage.DB, baseMs int64) {
	t.Helper()

	topAudit, err := db.QueryAuditLogsPage(ctx, storage.AuditLogFilter{
		FromMs:        baseMs,
		ToMs:          baseMs + 10_000,
		View:          "top",
		IncludeFacets: true,
	})
	mustNoErr(t, err, "QueryAuditLogsPage(view=top)")
	if len(topAudit.Items) != 0 || topAudit.Top == nil || topAudit.Top.Total != 5 {
		t.Fatalf("unexpected audit top page: items=%d top=%+v", len(topAudit.Items), topAudit.Top)
	}
	for _, groupKey := range []string{"categories", "actions", "actors", "targets", "ips"} {
		if len(topAudit.Top.Groups[groupKey]) == 0 {
			t.Fatalf("expected non-empty audit Top group %q, got %+v", groupKey, topAudit.Top.Groups)
		}
	}
	assertTopGroupPercentSum(t, "audit categories", topAudit.Top.Groups["categories"], 100.0)
	assertTopGroupPercentSum(t, "audit actors", topAudit.Top.Groups["actors"], 100.0)
	for _, facetKey := range []string{"action", "actor", "target", "ip"} {
		if len(topAudit.Facets[facetKey]) == 0 {
			t.Fatalf("expected non-empty audit facet %q, got %+v", facetKey, topAudit.Facets)
		}
	}
	if !containsString(topAudit.Facets["actor"], "system") {
		t.Fatalf("expected audit actor facets to include system for empty actor row, got %+v", topAudit.Facets["actor"])
	}
}

func verifyStructuredIPHistoryPage(ctx context.Context, t *testing.T, db *storage.DB) {
	t.Helper()

	for i := range 3 {
		_, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
			IAM:       "paginated-host",
			OldIP:     fmt.Sprintf("198.51.100.%d", i),
			NewIP:     fmt.Sprintf("198.51.100.%d", i+1),
			Source:    "iam",
			CreatedAt: int64(1700001000 + i*10),
		})
		mustNoErr(t, err, fmt.Sprintf("RecordIPChange %d", i))
	}

	p1, err := db.QueryIPHistoryPage(ctx, "paginated-host", nil, 1, 2, 0)
	mustNoErr(t, err, "QueryIPHistoryPage(page 1)")
	if p1.Total != 3 || p1.Page != 1 || p1.PageSize != 2 || p1.TotalPages != 2 || len(p1.Items) != 2 || p1.NextCursor == 0 {
		t.Fatalf("unexpected ip history page 1: %+v", p1)
	}

	pLast, err := db.QueryIPHistoryPage(ctx, "paginated-host", nil, 99, 2, 0)
	mustNoErr(t, err, "QueryIPHistoryPage(clamped)")
	if pLast.Total != 3 || pLast.Page != 2 || pLast.PageSize != 2 || pLast.TotalPages != 2 || len(pLast.Items) != 1 || pLast.NextCursor != 0 {
		t.Fatalf("unexpected clamped ip history page: %+v", pLast)
	}
}

func assertTopGroupPercentSum(t *testing.T, label string, items []storage.TopItem, want float64) {
	t.Helper()
	var sum float64
	for _, it := range items {
		sum += it.Percent
	}
	if math.Abs(sum-want) > 0.5 {
		t.Fatalf("%s percent sum = %.1f, want ~%.1f (%+v)", label, sum, want, items)
	}
}

func containsString(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

func TestIPHistoryFilteredQueriesTopAndFacets(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	nowSec := time.Now().Unix()

	h1, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "home-a",
		OldIP:     "198.51.100.1",
		NewIP:     "203.0.113.10",
		Source:    "iam",
		ClientIP:  "203.0.113.10",
		CreatedAt: nowSec - 7200,
	})
	mustNoErr(t, err, "RecordIPChange h1")

	h2, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "home-b",
		OldIP:     "2001:db8::1",
		NewIP:     "2001:db8::2",
		Source:    "admin",
		ClientIP:  "198.51.100.99",
		CreatedAt: nowSec - 1800,
	})
	mustNoErr(t, err, "RecordIPChange h2")

	h3, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "home-a",
		OldIP:     "203.0.113.10",
		NewIP:     "203.0.113.11",
		Source:    "sync",
		ClientIP:  "198.51.100.5",
		CreatedAt: nowSec - 600,
	})
	mustNoErr(t, err, "RecordIPChange h3")

	h4, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "office",
		OldIP:     "",
		NewIP:     "198.51.100.50",
		Source:    "iam",
		ClientIP:  "198.51.100.50",
		CreatedAt: nowSec - 300,
	})
	mustNoErr(t, err, "RecordIPChange h4")

	mustNoErr(t, db.InsertDeliveryLog(ctx, storage.DeliveryLogEntry{
		HistoryID: h1,
		IAM:       "home-a",
		Kind:      "ddns",
		Target:    "a.example.com",
		Status:    "ok",
		CreatedAt: (nowSec - 7200) * 1000,
	}), "InsertDeliveryLog h1 ddns")

	mustNoErr(t, db.InsertDeliveryLog(ctx, storage.DeliveryLogEntry{
		HistoryID: h2,
		IAM:       "home-b",
		Kind:      "ddns",
		Target:    "b.example.com",
		Status:    "ok",
		CreatedAt: (nowSec - 1800) * 1000,
	}), "InsertDeliveryLog h2 ddns")

	mustNoErr(t, db.InsertDeliveryLog(ctx, storage.DeliveryLogEntry{
		HistoryID: h2,
		IAM:       "home-b",
		Kind:      "webhook",
		Target:    "http://mock/hook",
		Status:    "error",
		Error:     "boom",
		CreatedAt: (nowSec-1800)*1000 + 1,
	}), "InsertDeliveryLog h2 webhook")

	mustNoErr(t, db.InsertDeliveryLog(ctx, storage.DeliveryLogEntry{
		HistoryID: h4,
		IAM:       "office",
		Kind:      "touch",
		Target:    "/touch/office.json",
		Status:    "error",
		Error:     "denied",
		CreatedAt: (nowSec - 300) * 1000,
	}), "InsertDeliveryLog h4 touch")

	assertHistoryIDs := func(label string, filter storage.IPHistoryFilter, want ...int64) {
		t.Helper()
		page, qErr := db.QueryIPHistoryPageFiltered(ctx, filter)
		mustNoErr(t, qErr, label)
		got := make([]int64, len(page.Items))
		for i, item := range page.Items {
			got[i] = item.ID
		}
		if !reflect.DeepEqual(got, want) || page.Total != int64(len(want)) {
			t.Fatalf("%s: got IDs=%v total=%d, want IDs=%v", label, got, page.Total, want)
		}
	}

	// 1. Time window (sec conversion, excludes h1 & h4).
	assertHistoryIDs("time window", storage.IPHistoryFilter{
		FromMs: (nowSec - 3600) * 1000,
		ToMs:   (nowSec - 500) * 1000,
	}, h3, h2)

	// 2-5. Delivery outcome filters.
	assertHistoryIDs("deliveries=ok", storage.IPHistoryFilter{Deliveries: []string{"ok"}}, h1)
	assertHistoryIDs("deliveries=error", storage.IPHistoryFilter{Deliveries: []string{"error"}}, h4, h2)
	assertHistoryIDs("deliveries=none", storage.IPHistoryFilter{Deliveries: []string{"none"}}, h3)
	assertHistoryIDs("deliveries=ok,none", storage.IPHistoryFilter{Deliveries: []string{"ok", "none"}}, h3, h1)

	// 6. Case-insensitive source filter.
	assertHistoryIDs("sources=SYNC", storage.IPHistoryFilter{Sources: []string{"SYNC"}}, h3)

	// 7. IP filters (canonical IPv6 on new_ip, client_ip, old_ip).
	assertHistoryIDs("ips=canonical ipv6", storage.IPHistoryFilter{IPs: []string{"2001:0db8::0002"}}, h2)
	assertHistoryIDs("ips=client_ip", storage.IPHistoryFilter{IPs: []string{"198.51.100.99"}}, h2)
	assertHistoryIDs("ips=old_ip", storage.IPHistoryFilter{IPs: []string{"198.51.100.1"}}, h1)

	// 8. Query substring filter.
	assertHistoryIDs("query=office", storage.IPHistoryFilter{Query: "office"}, h4)

	// 9. Top breakdown and facets.
	topPage, err := db.QueryIPHistoryPageFiltered(ctx, storage.IPHistoryFilter{
		View:          "top",
		IncludeFacets: true,
	})
	mustNoErr(t, err, "QueryIPHistoryPageFiltered(view=top)")
	if len(topPage.Items) != 0 || topPage.Top == nil || topPage.Top.Total != 4 {
		t.Fatalf("unexpected ip_history top page: items=%d top=%+v", len(topPage.Items), topPage.Top)
	}
	for _, groupKey := range []string{"iams", "sources", "newIps", "clientIps"} {
		if len(topPage.Top.Groups[groupKey]) == 0 {
			t.Fatalf("expected non-empty ip_history Top group %q, got %+v", groupKey, topPage.Top.Groups)
		}
	}
	assertTopGroupPercentSum(t, "ip_history iams", topPage.Top.Groups["iams"], 100.0)
	for _, facetKey := range []string{"iam", "ip"} {
		if len(topPage.Facets[facetKey]) == 0 {
			t.Fatalf("expected non-empty ip_history facet %q, got %+v", facetKey, topPage.Facets)
		}
	}
	if !containsString(topPage.Facets["ip"], "2001:db8::2") || !containsString(topPage.Facets["ip"], "198.51.100.99") {
		t.Fatalf("expected merged new_ip and client_ip in ip facet, got %+v", topPage.Facets["ip"])
	}
}

func TestDeliveryLogsFilteredQueriesTopAndFacets(t *testing.T) {
	ctx := context.Background()
	db := openTestDB(t)

	nowMs := time.Now().UnixMilli()
	h1 := seedDeliveryLogsFixture(ctx, t, db, nowMs)
	ids := verifyDeliveryLogsDefaultAndJoin(ctx, t, db, h1)
	verifyDeliveryLogsFiltersAndTop(ctx, t, db, nowMs, ids)
}

func seedDeliveryLogsFixture(ctx context.Context, t *testing.T, db *storage.DB, nowMs int64) int64 {
	t.Helper()

	h1, err := db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       "home-a",
		OldIP:     "198.51.100.1",
		NewIP:     "203.0.113.10",
		Source:    "iam",
		ClientIP:  "203.0.113.10",
		CreatedAt: (nowMs - 6000) / 1000,
	})
	mustNoErr(t, err, "RecordIPChange h1")

	entries := []storage.DeliveryLogEntry{
		{
			HistoryID:  h1,
			IAM:        "home-a",
			Kind:       "ddns",
			TargetID:   1,
			Target:     "a.example.com",
			Status:     "ok",
			HTTPStatus: http.StatusOK,
			DurationMs: 42,
			CreatedAt:  nowMs - 5000,
		},
		{
			HistoryID:  h1,
			IAM:        "home-a",
			Kind:       "webhook",
			TargetID:   2,
			Target:     "http://mock/hook",
			Status:     "error",
			HTTPStatus: http.StatusInternalServerError,
			Error:      "boom",
			CreatedAt:  nowMs - 4000,
		},
		{
			HistoryID:  0,
			IAM:        "home-a",
			Kind:       "ddns",
			TargetID:   1,
			Target:     "a.example.com",
			Status:     "ok",
			HTTPStatus: http.StatusOK,
			DurationMs: 31,
			CreatedAt:  nowMs - 3000,
		},
		{
			HistoryID: 0,
			IAM:       "office",
			Kind:      "touch",
			TargetID:  3,
			Target:    "/touch/office.json",
			Status:    "error",
			Error:     "permission denied",
			CreatedAt: nowMs - 1000,
		},
	}
	for i := range entries {
		mustNoErr(t, db.InsertDeliveryLog(ctx, entries[i]), fmt.Sprintf("InsertDeliveryLog d%d", i+1))
	}
	return h1
}

func verifyDeliveryLogsDefaultAndJoin(ctx context.Context, t *testing.T, db *storage.DB, h1 int64) [4]int64 {
	t.Helper()

	allPage, err := db.QueryDeliveryLogsPage(ctx, storage.DeliveryLogFilter{})
	mustNoErr(t, err, "QueryDeliveryLogsPage(all)")
	if allPage.Total != 4 || len(allPage.Items) != 4 {
		t.Fatalf("expected 4 delivery logs, got total=%d len=%d", allPage.Total, len(allPage.Items))
	}

	// Ordered newest first: [d4, d3, d2, d1].
	ids := [4]int64{allPage.Items[0].ID, allPage.Items[1].ID, allPage.Items[2].ID, allPage.Items[3].ID}
	for _, item := range allPage.Items[:2] {
		if item.HistoryID != 0 || item.OldIP != "" || item.NewIP != "" || item.Source != "" {
			t.Fatalf("expected empty joined history fields for standalone row, got %+v", item)
		}
	}
	for _, item := range allPage.Items[2:] {
		if item.HistoryID != h1 || item.OldIP != "198.51.100.1" || item.NewIP != "203.0.113.10" || item.Source != "iam" {
			t.Fatalf("expected joined history fields for linked row, got %+v", item)
		}
	}

	verifyDeliveryLogsCursor(ctx, t, db, ids)
	return ids
}

func verifyDeliveryLogsCursor(ctx context.Context, t *testing.T, db *storage.DB, ids [4]int64) {
	t.Helper()

	cPage1, err := db.QueryDeliveryLogsPage(ctx, storage.DeliveryLogFilter{PageSize: 2})
	mustNoErr(t, err, "QueryDeliveryLogsPage(cursor page 1)")
	if len(cPage1.Items) != 2 || cPage1.NextCursor != ids[1] {
		t.Fatalf("unexpected cursor page 1: len=%d nextCursor=%d want=%d", len(cPage1.Items), cPage1.NextCursor, ids[1])
	}
	cPage2, err := db.QueryDeliveryLogsPage(ctx, storage.DeliveryLogFilter{PageSize: 2, Cursor: cPage1.NextCursor})
	mustNoErr(t, err, "QueryDeliveryLogsPage(cursor page 2)")
	if len(cPage2.Items) != 2 || cPage2.Items[0].ID != ids[2] || cPage2.Items[1].ID != ids[3] || cPage2.NextCursor != 0 {
		t.Fatalf("unexpected cursor page 2: %+v", cPage2)
	}
}

func verifyDeliveryLogsFiltersAndTop(ctx context.Context, t *testing.T, db *storage.DB, nowMs int64, ids [4]int64) {
	t.Helper()

	d4ID, d3ID, d2ID, d1ID := ids[0], ids[1], ids[2], ids[3]
	assertDeliveryIDs := func(label string, filter storage.DeliveryLogFilter, want ...int64) {
		t.Helper()
		page, qErr := db.QueryDeliveryLogsPage(ctx, filter)
		mustNoErr(t, qErr, label)
		got := make([]int64, len(page.Items))
		for i, item := range page.Items {
			got[i] = item.ID
		}
		if !reflect.DeepEqual(got, want) || page.Total != int64(len(want)) {
			t.Fatalf("%s: got IDs=%v total=%d, want IDs=%v", label, got, page.Total, want)
		}
	}

	assertDeliveryIDs("triggers=manual", storage.DeliveryLogFilter{Triggers: []string{"manual"}}, d4ID, d3ID)
	assertDeliveryIDs("triggers=change", storage.DeliveryLogFilter{Triggers: []string{"change"}}, d2ID, d1ID)
	assertDeliveryIDs("statuses=error kinds=webhook,touch", storage.DeliveryLogFilter{
		Statuses: []string{"error"},
		Kinds:    []string{"webhook", "touch"},
	}, d4ID, d2ID)
	assertDeliveryIDs("time window", storage.DeliveryLogFilter{
		FromMs: nowMs - 4500,
		ToMs:   nowMs - 2500,
	}, d3ID, d2ID)
	assertDeliveryIDs("query=permission", storage.DeliveryLogFilter{Query: "permission"}, d4ID)
	assertDeliveryIDs("targets=a.example.com", storage.DeliveryLogFilter{Targets: []string{"a.example.com"}}, d3ID, d1ID)

	topPage, err := db.QueryDeliveryLogsPage(ctx, storage.DeliveryLogFilter{
		View:          "top",
		IncludeFacets: true,
	})
	mustNoErr(t, err, "QueryDeliveryLogsPage(view=top)")
	if len(topPage.Items) != 0 || topPage.Top == nil || topPage.Top.Total != 4 {
		t.Fatalf("unexpected delivery_logs top page: items=%d top=%+v", len(topPage.Items), topPage.Top)
	}
	for _, groupKey := range []string{"targets", "iams", "kinds", "statuses"} {
		if len(topPage.Top.Groups[groupKey]) == 0 {
			t.Fatalf("expected non-empty delivery_logs Top group %q, got %+v", groupKey, topPage.Top.Groups)
		}
	}
	assertTopGroupPercentSum(t, "delivery_logs statuses", topPage.Top.Groups["statuses"], 100.0)
	for _, facetKey := range []string{"iam", "target"} {
		if len(topPage.Facets[facetKey]) == 0 {
			t.Fatalf("expected non-empty delivery_logs facet %q, got %+v", facetKey, topPage.Facets)
		}
	}
}

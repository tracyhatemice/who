package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/tracyhatemice/who/ddns"
	"github.com/tracyhatemice/who/internal/storage"
	"github.com/tracyhatemice/who/webhook"
)

// ReloadFromDB loads persisted configuration from SQLite, compiles DDNS and webhook
// dispatchers wired to delivery logging, preloads persisted plain IPs into Store,
// and atomically swaps the runtime snapshot.
func (s *Server) ReloadFromDB(ctx context.Context) error {
	if s.db == nil {
		return errors.New("server: database is nil")
	}

	whoRecs, err := s.db.ListWhoRecords(ctx)
	if err != nil {
		return err
	}
	ddnsRecs, err := s.db.ListDDNSRecords(ctx)
	if err != nil {
		return err
	}
	webhookRecs, err := s.db.ListWebhookRecords(ctx)
	if err != nil {
		return err
	}
	touchRecs, err := s.db.ListTouchRecords(ctx)
	if err != nil {
		return err
	}

	s.cfgMu.RLock()
	endpoint := s.ddnsEndpoint
	s.cfgMu.RUnlock()

	whoNames, aliases, tokenHashes := s.syncWhoRecordsSnapshot(whoRecs)

	ddnsConfigs := make([]ddns.Config, 0, len(ddnsRecs))
	for _, r := range ddnsRecs {
		ddnsConfigs = append(ddnsConfigs, ddns.Config{
			ID:        r.ID,
			Provider:  r.Provider,
			Domain:    r.Domain,
			IPVersion: r.IPVersion,
			IAM:       r.IAM,
			AccessKey: r.AccessKey,
			SecretKey: r.SecretKey,
			ZoneID:    r.ZoneID,
			TTL:       r.TTL,
			Disabled:  !r.Enabled,
			Endpoint:  endpoint,
		})
	}
	ddnsDisp := ddns.NewDispatcherWithCallback(ddnsConfigs, s.onDDNSResult)

	webhookConfigs := make([]webhook.Config, 0, len(webhookRecs))
	for _, r := range webhookRecs {
		webhookConfigs = append(webhookConfigs, webhook.Config{
			ID:       r.ID,
			IAM:      r.IAM,
			URL:      r.URL,
			Method:   r.Method,
			Headers:  r.Headers,
			Disabled: !r.Enabled,
		})
	}
	webhookDisp := webhook.NewDispatcherWithCallback(webhookConfigs, s.onWebhookResult)

	touchEntries := make([]TouchEntry, 0, len(touchRecs))
	for _, r := range touchRecs {
		touchEntries = append(touchEntries, TouchEntry{
			ID:       r.ID,
			IAM:      r.IAM,
			Path:     r.Path,
			Disabled: !r.Enabled,
		})
	}

	s.cfgMu.Lock()
	if s.ddnsEndpoint != endpoint && s.ddnsEndpoint != "" {
		ddnsDisp.SetEndpoint(s.ddnsEndpoint)
	}
	s.whoNames = whoNames
	s.aliases = aliases
	s.tokenHashes = tokenHashes
	s.touch = touchEntries
	s.ddns = ddnsDisp
	s.webhook = webhookDisp
	s.cfgMu.Unlock()

	return nil
}

// TriggerManualSync records a manual sync ip_history row for name and triggers
// touch, DDNS, and webhook deliveries for its current in-memory IP.
func (s *Server) TriggerManualSync(ctx context.Context, name, source, clientIP string) (int64, error) {
	if name == "" {
		return 0, errors.New("iam name is required")
	}
	if s.isAlias(name) {
		return 0, errors.New("cannot sync alias")
	}
	if s.store == nil {
		return 0, errors.New("store is not initialized")
	}

	ip, ok := s.store.Get(name)
	if !ok || ip == "" {
		return 0, fmt.Errorf("no current IP for %q", name)
	}

	if source == "" {
		source = "sync"
	}

	var historyID int64
	if s.db != nil {
		var err error
		historyID, err = s.db.RecordIPChange(ctx, storage.IPHistoryEntry{
			IAM:       name,
			OldIP:     ip,
			NewIP:     ip,
			Source:    source,
			ClientIP:  clientIP,
			CreatedAt: time.Now().Unix(),
		})
		if err != nil {
			return 0, err
		}
	}

	s.dispatchSideEffects(historyID, name, ip) //nolint:contextcheck // side-effect goroutines outlive the caller context.
	return historyID, nil
}

func (s *Server) syncWhoRecordsSnapshot(
	whoRecs []storage.WhoRecord,
) (whoNames map[string]bool, aliases map[string][]string, tokenHashes map[string]string) {
	whoNames = make(map[string]bool, len(whoRecs))
	aliases = make(map[string][]string)
	tokenHashes = make(map[string]string)

	for _, rec := range whoRecs {
		if rec.IAM == "" {
			continue
		}
		whoNames[rec.IAM] = true
		if rec.TokenHash != "" {
			tokenHashes[rec.IAM] = rec.TokenHash
		}
		if rec.IsAlias || len(rec.Alias) > 0 {
			aliases[rec.IAM] = append([]string(nil), rec.Alias...)
			if s.store != nil {
				s.store.Delete(rec.IAM)
			}
			continue
		}
		if rec.IP != "" && s.store != nil {
			curIP, curTS, ok := s.store.GetRecord(rec.IAM)
			if !ok || curIP != rec.IP || curTS != rec.LastUpdate {
				s.store.Load(rec.IAM, rec.IP, rec.LastUpdate)
			}
		}
	}

	return whoNames, aliases, tokenHashes
}

func (s *Server) dispatchSideEffects(historyID int64, name, ip string) {
	for _, entry := range s.touchEntriesFor(name) {
		go func(e TouchEntry) {
			_ = s.WriteTouchSingle(e, historyID)
		}(entry)
	}
	if d := s.currentDDNS(); d != nil {
		d.TriggerUpdateForHistory(historyID, name, ip)
	}
	if wh := s.currentWebhook(); wh != nil {
		wh.TriggerWebhookForHistory(historyID, name, ip)
	}
}

//nolint:gocritic // hugeParam: value semantics match storage.InsertDeliveryLog API contract.
func (s *Server) recordDelivery(entry storage.DeliveryLogEntry) {
	if s.db == nil {
		return
	}
	if entry.CreatedAt <= 0 {
		entry.CreatedAt = time.Now().UnixMilli()
	}
	if err := s.db.InsertDeliveryLog(context.Background(), entry); err != nil {
		log.Printf("DELIVERY: failed to record %s delivery for %s (%s): %v", entry.Kind, entry.IAM, entry.Target, err)
	}
}

func (s *Server) onDDNSResult(res ddns.Result) {
	s.recordDelivery(storage.DeliveryLogEntry{
		HistoryID:  res.HistoryID,
		IAM:        res.IAM,
		Kind:       "ddns",
		TargetID:   res.EntryID,
		Target:     res.Domain,
		Status:     res.Status,
		HTTPStatus: res.HTTPStatus,
		DurationMs: res.DurationMs,
		Error:      res.Error,
		CreatedAt:  time.Now().UnixMilli(),
	})
}

func (s *Server) onWebhookResult(res webhook.Result) {
	s.recordDelivery(storage.DeliveryLogEntry{
		HistoryID:  res.HistoryID,
		IAM:        res.IAM,
		Kind:       "webhook",
		TargetID:   res.EntryID,
		Target:     res.URL,
		Status:     res.Status,
		HTTPStatus: res.HTTPStatus,
		DurationMs: res.DurationMs,
		Error:      res.Error,
		CreatedAt:  time.Now().UnixMilli(),
	})
}

func (s *Server) aliasMembers(name string) ([]string, bool) {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if s.aliases == nil {
		return nil, false
	}
	members, ok := s.aliases[name]
	return members, ok
}

func (s *Server) isAlias(name string) bool {
	_, ok := s.aliasMembers(name)
	return ok
}

func (s *Server) lookupIamConfig(name string) (isAlias, isPersisted bool, tokenHash string) {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	if s.aliases != nil {
		_, isAlias = s.aliases[name]
	}
	if s.whoNames != nil {
		isPersisted = s.whoNames[name]
	}
	if s.tokenHashes != nil {
		tokenHash = s.tokenHashes[name]
	}
	return isAlias, isPersisted, tokenHash
}

func (s *Server) currentDDNS() *ddns.Dispatcher {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.ddns
}

func (s *Server) currentWebhook() *webhook.Dispatcher {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.webhook
}

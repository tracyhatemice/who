package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/tracyhatemice/who/internal/storage"
)

// TouchRecord is the JSON document written to a touch file.
// The same flattened shape is used for plain names and aliases:
// ip always holds an array (one element for plain names, one per
// resolved alias member), and last_update is the latest change
// among the included names, as a unix timestamp in seconds.
type TouchRecord struct {
	IAM        string   `json:"iam"`
	IP         []string `json:"ip"`
	LastUpdate int64    `json:"last_update"`
}

// WriteTouchSingle writes a single touch entry on demand (even if Disabled) and
// records a delivery_logs entry when backed by SQLite and entry.ID != 0.
func (s *Server) WriteTouchSingle(entry TouchEntry, historyID int64) error {
	start := time.Now()
	err := s.writeTouchData(entry)
	durationMs := time.Since(start).Milliseconds()

	if s.db != nil && entry.ID != 0 {
		status := "ok"
		errMsg := ""
		if err != nil {
			status = "error"
			errMsg = err.Error()
		}
		s.recordDelivery(storage.DeliveryLogEntry{
			HistoryID:  historyID,
			IAM:        entry.IAM,
			Kind:       "touch",
			TargetID:   entry.ID,
			Target:     entry.Path,
			Status:     status,
			DurationMs: durationMs,
			Error:      errMsg,
			CreatedAt:  time.Now().UnixMilli(),
		})
	}

	return err
}

// buildTouchRecord assembles the current record for a name,
// resolving alias members from the store.
func (s *Server) buildTouchRecord(name string) TouchRecord {
	rec := TouchRecord{IAM: name, IP: []string{}}

	names := []string{name}
	if members, isAlias := s.aliasMembers(name); isAlias {
		names = members
	}
	for _, n := range names {
		ip, lastUpdate, ok := s.store.GetRecord(n)
		if !ok || ip == "" {
			continue
		}
		rec.IP = append(rec.IP, ip)
		if lastUpdate > rec.LastUpdate {
			rec.LastUpdate = lastUpdate
		}
	}
	return rec
}

func (s *Server) writeTouchData(entry TouchEntry) error {
	if entry.IAM == "" || entry.Path == "" {
		return errors.New("touch: iam and path are required")
	}

	rec := s.buildTouchRecord(entry.IAM)
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		log.Printf("TOUCH: failed to marshal record for %s: %v", entry.IAM, err)
		return fmt.Errorf("marshaling touch record: %w", err)
	}

	s.touchMu.Lock()
	writeErr := os.WriteFile(entry.Path, append(data, '\n'), 0o644)
	s.touchMu.Unlock()
	if writeErr != nil {
		log.Printf("TOUCH: failed to write %s for %s: %v", entry.Path, entry.IAM, writeErr)
		return fmt.Errorf("writing touch file: %w", writeErr)
	}

	log.Printf("TOUCH: wrote %s for %s", entry.Path, entry.IAM)
	return nil
}

// writeTouchFile writes the current record for a touch entry to its path.
func (s *Server) writeTouchFile(entry TouchEntry) {
	_ = s.writeTouchData(entry)
}

// writeAllTouchFiles writes every enabled touch file, skipping
// disabled entries and entries that lack an iam or path. Called on startup.
func (s *Server) writeAllTouchFiles() {
	s.cfgMu.RLock()
	entries := append([]TouchEntry(nil), s.touch...)
	s.cfgMu.RUnlock()

	for _, entry := range entries {
		if entry.Disabled {
			continue
		}
		if entry.IAM == "" || entry.Path == "" {
			log.Printf("TOUCH: skipping entry with missing iam or path: %+v", entry)
			continue
		}
		s.writeTouchFile(entry)
	}
}

// touchEntriesFor returns the enabled touch entries affected by a change to name:
// entries for the name itself and for any alias that includes it.
func (s *Server) touchEntriesFor(name string) []TouchEntry {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()

	var entries []TouchEntry
	for _, entry := range s.touch {
		if entry.Disabled || entry.IAM == "" || entry.Path == "" {
			continue
		}
		if entry.IAM == name {
			entries = append(entries, entry)
			continue
		}
		for _, member := range s.aliases[entry.IAM] {
			if member == name {
				entries = append(entries, entry)
				break
			}
		}
	}
	return entries
}

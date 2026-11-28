package main

import (
	"sync"
	"time"
)

// StoreSnapshot holds an immutable copy of a stored IP record and its last-change timestamp.
type StoreSnapshot struct {
	IP         string
	LastUpdate int64
}

// record holds an IP and the unix timestamp of its last change.
type record struct {
	ip         string
	lastUpdate int64
}

// Store provides thread-safe name-to-IP storage.
type Store struct {
	mu   sync.RWMutex
	data map[string]record
}

// NewStore creates a new thread-safe store.
func NewStore() *Store {
	return &Store{data: make(map[string]record)}
}

// Set stores a name-IP mapping and returns true if the IP changed.
// The last-change timestamp is updated only when the IP actually changes.
func (s *Store) Set(name, ip string) bool {
	_, _, changed := s.SetWithPrev(name, ip)
	return changed
}

// SetWithPrev stores a name-IP mapping and returns the previous IP, the effective
// last-change unix timestamp, and whether the IP changed.
func (s *Store) SetWithPrev(name, ip string) (oldIP string, lastUpdate int64, changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	old, exists := s.data[name]
	if exists && old.ip == ip {
		return old.ip, old.lastUpdate, false
	}

	ts := time.Now().Unix()
	s.data[name] = record{ip: ip, lastUpdate: ts}
	return old.ip, ts, true
}

// Load pre-loads a name-IP mapping with a known last-change timestamp,
// without stamping the current time. Used when restoring from config.
func (s *Store) Load(name, ip string, lastUpdate int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[name] = record{ip: ip, lastUpdate: lastUpdate}
}

// LoadIfAbsent pre-loads a name-IP mapping only when name is not already present
// in the store, avoiding overwriting live /iam updates during concurrent reloads.
func (s *Store) LoadIfAbsent(name, ip string, lastUpdate int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.data[name]; !exists {
		s.data[name] = record{ip: ip, lastUpdate: lastUpdate}
	}
}

// Delete removes a name-IP mapping from the store if present.
func (s *Store) Delete(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.data, name)
}

// Snapshot returns a shallow copy of all currently stored name-IP mappings.
func (s *Store) Snapshot() map[string]StoreSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make(map[string]StoreSnapshot, len(s.data))
	for k, v := range s.data {
		out[k] = StoreSnapshot{
			IP:         v.ip,
			LastUpdate: v.lastUpdate,
		}
	}
	return out
}

// Get retrieves an IP by name. Returns empty string and false if not found.
func (s *Store) Get(name string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.data[name]
	return rec.ip, ok
}

// GetRecord retrieves an IP and its last-change unix timestamp by name.
func (s *Store) GetRecord(name string) (ip string, lastUpdate int64, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rec, ok := s.data[name]
	return rec.ip, rec.lastUpdate, ok
}

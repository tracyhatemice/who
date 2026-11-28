package main

import (
	"testing"
	"time"
)

func TestSetStampsTimestampOnChange(t *testing.T) {
	s := NewStore()

	before := time.Now().Unix()
	changed := s.Set("alice", "203.0.113.50")
	after := time.Now().Unix()

	if !changed {
		t.Fatal("Set on new name should report changed")
	}
	ip, ts, ok := s.GetRecord("alice")
	if !ok {
		t.Fatal("GetRecord should find alice")
	}
	if ip != "203.0.113.50" {
		t.Errorf("ip = %q, want 203.0.113.50", ip)
	}
	if ts < before || ts > after {
		t.Errorf("timestamp %d not in [%d, %d]", ts, before, after)
	}
}

func TestSetKeepsTimestampWhenIPUnchanged(t *testing.T) {
	s := NewStore()
	s.Load("alice", "203.0.113.50", 12345)

	changed := s.Set("alice", "203.0.113.50")

	if changed {
		t.Error("Set with same IP should not report changed")
	}
	_, ts, _ := s.GetRecord("alice")
	if ts != 12345 {
		t.Errorf("timestamp = %d, want unchanged 12345", ts)
	}
}

func TestSetUpdatesTimestampWhenIPChanges(t *testing.T) {
	s := NewStore()
	s.Load("alice", "203.0.113.50", 12345)

	before := time.Now().Unix()
	changed := s.Set("alice", "198.51.100.7")

	if !changed {
		t.Fatal("Set with new IP should report changed")
	}
	ip, ts, _ := s.GetRecord("alice")
	if ip != "198.51.100.7" {
		t.Errorf("ip = %q, want 198.51.100.7", ip)
	}
	if ts < before {
		t.Errorf("timestamp = %d, want >= %d", ts, before)
	}
}

func TestLoadPreloadsIPAndTimestamp(t *testing.T) {
	s := NewStore()
	s.Load("alice", "203.0.113.50", 12345)

	ip, ok := s.Get("alice")
	if !ok || ip != "203.0.113.50" {
		t.Errorf("Get = %q, %v; want 203.0.113.50, true", ip, ok)
	}
	_, ts, _ := s.GetRecord("alice")
	if ts != 12345 {
		t.Errorf("timestamp = %d, want 12345", ts)
	}
}

func TestGetRecordMissingName(t *testing.T) {
	s := NewStore()
	if _, _, ok := s.GetRecord("nobody"); ok {
		t.Error("GetRecord on missing name should return ok=false")
	}
}

func assertSetWithPrev(t *testing.T, s *Store, name, ip, wantOld string, wantChanged bool) int64 {
	t.Helper()
	oldIP, ts, changed := s.SetWithPrev(name, ip)
	if changed != wantChanged || oldIP != wantOld || ts <= 0 {
		t.Fatalf("SetWithPrev(%q, %q) = (%q, %d, %v), want (%q, >0, %v)",
			name, ip, oldIP, ts, changed, wantOld, wantChanged)
	}
	return ts
}

func TestStoreSnapshotAndDelete(t *testing.T) {
	s := NewStore()

	ts1 := assertSetWithPrev(t, s, "alice", "203.0.113.50", "", true)
	tsSame := assertSetWithPrev(t, s, "alice", "203.0.113.50", "203.0.113.50", false)
	if tsSame != ts1 {
		t.Fatalf("unchanged SetWithPrev timestamp = %d, want %d", tsSame, ts1)
	}
	ts2 := assertSetWithPrev(t, s, "alice", "198.51.100.7", "203.0.113.50", true)
	if ts2 < ts1 {
		t.Fatalf("updated timestamp = %d, want >= %d", ts2, ts1)
	}

	s.Load("bob", "2001:db8::2", 999)
	s.LoadIfAbsent("bob", "2001:db8::ffff", 111)
	s.LoadIfAbsent("carol", "192.0.2.44", 777)

	snap := s.Snapshot()
	wantSnap := map[string]StoreSnapshot{
		"alice": {IP: "198.51.100.7", LastUpdate: ts2},
		"bob":   {IP: "2001:db8::2", LastUpdate: 999},
		"carol": {IP: "192.0.2.44", LastUpdate: 777},
	}
	if len(snap) != len(wantSnap) || snap["alice"] != wantSnap["alice"] || snap["bob"] != wantSnap["bob"] || snap["carol"] != wantSnap["carol"] {
		t.Fatalf("Snapshot() = %+v, want %+v", snap, wantSnap)
	}

	// Mutating returned snapshot map must not mutate Store.
	snap["alice"] = StoreSnapshot{IP: "0.0.0.0", LastUpdate: 0}
	if gotIP, ok := s.Get("alice"); !ok || gotIP != "198.51.100.7" {
		t.Errorf("Store mutated through snapshot: got %q, %v", gotIP, ok)
	}

	s.Delete("alice")
	s.Delete("carol")
	s.Delete("missing")
	if _, ok := s.Get("alice"); ok {
		t.Error("expected alice to be deleted")
	}
	if len(s.Snapshot()) != 1 {
		t.Fatalf("len(Snapshot) after delete = %d, want 1", len(s.Snapshot()))
	}
}

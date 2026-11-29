// Package ddns dispatches dynamic DNS record updates and reports delivery outcomes.
package ddns

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

// Provider defines the interface for DNS providers.
type Provider interface {
	Update(domain, ip string, ttl int) error
}

// StatusProvider is an optional interface implemented by providers that report
// the upstream HTTP status code alongside any error.
type StatusProvider interface {
	UpdateWithStatus(domain, ip string, ttl int) (int, error)
}

// Entry represents a DDNS configuration matched to a provider.
type Entry struct {
	ID        int64
	IAM       string
	Domain    string
	IPVersion string
	TTL       int
	Disabled  bool
	Provider  Provider
}

// Config holds provider-specific configuration.
type Config struct {
	ID          int64
	Provider    string
	Domain      string
	IPVersion   string
	IAM         string
	Credentials map[string]string
	ZoneID      string
	TTL         int
	Disabled    bool
	Endpoint    string
}

// Result describes the outcome of a single DDNS update attempt.
type Result struct {
	EntryID    int64
	HistoryID  int64
	IAM        string
	Domain     string
	Status     string
	HTTPStatus int
	DurationMs int64
	Error      string
}

// Dispatcher manages DDNS entries and triggers updates.
type Dispatcher struct {
	entries  map[string][]*Entry // keyed by IAM name, multiple entries per IAM
	byID     map[int64]*Entry
	onResult func(Result)
}

// NewDispatcher creates a Dispatcher from configuration without a result callback.
func NewDispatcher(configs []Config) *Dispatcher {
	return NewDispatcherWithCallback(configs, nil)
}

// NewDispatcherWithCallback creates a Dispatcher from configuration and invokes
// onResult (if non-nil) after every executed DDNS update.
func NewDispatcherWithCallback(configs []Config, onResult func(Result)) *Dispatcher {
	d := &Dispatcher{
		entries:  make(map[string][]*Entry),
		byID:     make(map[int64]*Entry),
		onResult: onResult,
	}

	for _, cfg := range configs {
		if cfg.IAM == "" {
			log.Printf("DDNS: skipping entry with empty IAM")
			continue
		}

		var provider Provider
		switch cfg.Provider {
		case "route53":
			r53 := NewRoute53(cfg.Credentials["access_key"], cfg.Credentials["secret_key"], cfg.ZoneID)
			if cfg.Endpoint != "" {
				r53.SetEndpoint(cfg.Endpoint)
			}
			provider = r53
		default:
			log.Printf("DDNS: unknown provider %q for IAM %q, skipping", cfg.Provider, cfg.IAM)
			continue
		}

		ttl := cfg.TTL
		if ttl <= 0 {
			ttl = 300 // default TTL
		}

		entry := &Entry{
			ID:        cfg.ID,
			IAM:       cfg.IAM,
			Domain:    cfg.Domain,
			IPVersion: cfg.IPVersion,
			TTL:       ttl,
			Disabled:  cfg.Disabled,
			Provider:  provider,
		}

		d.entries[cfg.IAM] = append(d.entries[cfg.IAM], entry)
		if cfg.ID != 0 {
			d.byID[cfg.ID] = entry
		}
	}

	return d
}

// SetEndpoint overrides the Route53 base URL on all Route53 entries in the dispatcher.
func (d *Dispatcher) SetEndpoint(baseURL string) {
	if d == nil {
		return
	}
	for _, list := range d.entries {
		for _, entry := range list {
			if r53, ok := entry.Provider.(*Route53); ok {
				r53.SetEndpoint(baseURL)
			}
		}
	}
}

// TriggerUpdate checks if the name has DDNS configs and updates asynchronously.
func (d *Dispatcher) TriggerUpdate(name, ip string) {
	d.TriggerUpdateForHistory(0, name, ip)
}

// TriggerUpdateForHistory checks if the name has enabled DDNS configs matching
// the IP family and spawns an asynchronous update goroutine for each match.
func (d *Dispatcher) TriggerUpdateForHistory(historyID int64, name, ip string) {
	if d == nil {
		return
	}

	entries, ok := d.entries[name]
	if !ok {
		return // No DDNS config for this name
	}

	for _, entry := range entries {
		if entry.Disabled {
			continue
		}
		if !matchesIPVersion(entry.IPVersion, ip) {
			continue
		}

		// Async update - don't block the HTTP handler
		go func() {
			_, _ = d.execute(entry, historyID, ip)
		}()
	}
}

// RunSingle executes a single DDNS entry synchronously by ID (even if disabled)
// for on-demand testing/syncing and reports the outcome via onResult.
func (d *Dispatcher) RunSingle(entryID, historyID int64, ip string) (Result, error) {
	if d == nil {
		return Result{}, errors.New("ddns: nil dispatcher")
	}

	entry, ok := d.byID[entryID]
	if !ok {
		return Result{}, fmt.Errorf("ddns: entry %d not found", entryID)
	}

	if !matchesIPVersion(entry.IPVersion, ip) {
		err := fmt.Errorf("ddns: ip %q does not match ip_version %q", ip, entry.IPVersion)
		res := Result{
			EntryID:   entry.ID,
			HistoryID: historyID,
			IAM:       entry.IAM,
			Domain:    entry.Domain,
			Status:    "error",
			Error:     err.Error(),
		}
		if d.onResult != nil {
			d.onResult(res)
		}
		return res, err
	}

	return d.execute(entry, historyID, ip)
}

func (d *Dispatcher) execute(entry *Entry, historyID int64, ip string) (Result, error) {
	start := time.Now()
	log.Printf("DDNS: updating %s -> %s for IAM %s", entry.Domain, ip, entry.IAM)

	var (
		httpStatus int
		err        error
	)
	if sp, ok := entry.Provider.(StatusProvider); ok {
		httpStatus, err = sp.UpdateWithStatus(entry.Domain, ip, entry.TTL)
	} else {
		err = entry.Provider.Update(entry.Domain, ip, entry.TTL)
	}

	durationMs := time.Since(start).Milliseconds()
	res := Result{
		EntryID:    entry.ID,
		HistoryID:  historyID,
		IAM:        entry.IAM,
		Domain:     entry.Domain,
		HTTPStatus: httpStatus,
		DurationMs: durationMs,
	}

	if err != nil {
		log.Printf("DDNS: failed to update %s: %v", entry.Domain, err)
		res.Status = "error"
		res.Error = err.Error()
	} else {
		log.Printf("DDNS: successfully updated %s -> %s", entry.Domain, ip)
		res.Status = "ok"
	}

	if d.onResult != nil {
		d.onResult(res)
	}

	return res, err
}

func matchesIPVersion(ipVersion, ip string) bool {
	switch strings.ToLower(strings.TrimSpace(ipVersion)) {
	case "":
		return true
	case "ipv4":
		return ip != "" && !strings.Contains(ip, ":")
	case "ipv6":
		return strings.Contains(ip, ":")
	default:
		return false
	}
}

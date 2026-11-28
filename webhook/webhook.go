// Package webhook dispatches HTTP webhook notifications and reports delivery outcomes.
package webhook

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"strings"
	"time"
)

// Entry represents a webhook configuration.
type Entry struct {
	ID       int64
	IAM      string
	URL      string
	Method   string
	Headers  map[string]string
	Disabled bool
}

// Config holds webhook configuration from main config or storage.
type Config struct {
	ID       int64
	IAM      string
	URL      string
	Method   string
	Headers  map[string]string
	Disabled bool
}

// Result describes the outcome of a single webhook delivery attempt.
type Result struct {
	EntryID    int64
	HistoryID  int64
	IAM        string
	URL        string
	Status     string
	HTTPStatus int
	DurationMs int64
	Error      string
}

// Dispatcher manages webhook entries and triggers notifications.
type Dispatcher struct {
	entries  map[string][]*Entry // IAM -> webhooks
	byID     map[int64]*Entry
	client   *http.Client
	onResult func(Result)
}

// Payload is the webhook notification payload.
type Payload struct {
	IAM       string `json:"iam"`
	IP        string `json:"ip"`
	Timestamp string `json:"timestamp"`
}

// NewDispatcher creates a Dispatcher from configuration without a result callback.
func NewDispatcher(configs []Config) *Dispatcher {
	return NewDispatcherWithCallback(configs, nil)
}

// NewDispatcherWithCallback creates a Dispatcher from configuration and invokes
// onResult (if non-nil) after every executed webhook delivery.
func NewDispatcherWithCallback(configs []Config, onResult func(Result)) *Dispatcher {
	d := &Dispatcher{
		entries:  make(map[string][]*Entry),
		byID:     make(map[int64]*Entry),
		client:   &http.Client{Timeout: 5 * time.Second},
		onResult: onResult,
	}

	for _, cfg := range configs {
		if cfg.IAM == "" || cfg.URL == "" {
			log.Printf("WEBHOOK: skipping entry with empty IAM or URL")
			continue
		}

		method := cfg.Method
		if method == "" {
			method = http.MethodPost
		}

		entry := &Entry{
			ID:       cfg.ID,
			IAM:      cfg.IAM,
			URL:      cfg.URL,
			Method:   method,
			Headers:  maps.Clone(cfg.Headers),
			Disabled: cfg.Disabled,
		}

		d.entries[cfg.IAM] = append(d.entries[cfg.IAM], entry)
		if cfg.ID != 0 {
			d.byID[cfg.ID] = entry
		}
	}

	return d
}

// TriggerWebhook checks if the name has webhook configs and sends notifications asynchronously.
func (d *Dispatcher) TriggerWebhook(name, ip string) {
	d.TriggerWebhookForHistory(0, name, ip)
}

// TriggerWebhookForHistory checks if the name has enabled webhook configs and
// spawns an asynchronous notification goroutine for each match.
func (d *Dispatcher) TriggerWebhookForHistory(historyID int64, name, ip string) {
	if d == nil {
		return
	}

	entries, ok := d.entries[name]
	if !ok {
		return
	}

	for _, entry := range entries {
		if entry.Disabled {
			continue
		}
		go func() {
			_, _ = d.send(entry, historyID, name, ip)
		}()
	}
}

// SendSingle sends a single webhook entry synchronously by ID (even if disabled)
// for on-demand testing and reports the outcome via onResult.
func (d *Dispatcher) SendSingle(entryID, historyID int64, name, ip string) (Result, error) {
	if d == nil {
		return Result{}, errors.New("webhook: nil dispatcher")
	}

	entry, ok := d.byID[entryID]
	if !ok {
		return Result{}, fmt.Errorf("webhook: entry %d not found", entryID)
	}

	if name == "" {
		name = entry.IAM
	}

	return d.send(entry, historyID, name, ip)
}

// send sends a webhook notification and returns its structured Result.
func (d *Dispatcher) send(entry *Entry, historyID int64, name, ip string) (Result, error) {
	start := time.Now()
	payload := Payload{
		IAM:       name,
		IP:        ip,
		Timestamp: start.UTC().Format(time.RFC3339),
	}

	body, err := json.Marshal(payload)
	if err != nil {
		log.Printf("WEBHOOK: failed to marshal payload for %s: %v", entry.URL, err)
		res := Result{
			EntryID:    entry.ID,
			HistoryID:  historyID,
			IAM:        name,
			URL:        entry.URL,
			Status:     "error",
			DurationMs: time.Since(start).Milliseconds(),
			Error:      err.Error(),
		}
		if d.onResult != nil {
			d.onResult(res)
		}
		return res, fmt.Errorf("marshaling payload: %w", err)
	}

	req, err := http.NewRequest(entry.Method, entry.URL, bytes.NewReader(body))
	if err != nil {
		log.Printf("WEBHOOK: failed to create request for %s: %v", entry.URL, err)
		reqErr := fmt.Errorf("creating request: %w", err)
		res := Result{
			EntryID:    entry.ID,
			HistoryID:  historyID,
			IAM:        name,
			URL:        entry.URL,
			Status:     "error",
			DurationMs: time.Since(start).Milliseconds(),
			Error:      reqErr.Error(),
		}
		if d.onResult != nil {
			d.onResult(res)
		}
		return res, reqErr
	}

	// Set default content-type
	req.Header.Set("Content-Type", "application/json")

	// Apply custom headers
	for k, v := range entry.Headers {
		req.Header.Set(k, v)
	}

	log.Printf("WEBHOOK: sending %s to %s for IAM %s", entry.Method, entry.URL, name)

	resp, err := d.client.Do(req)
	durationMs := time.Since(start).Milliseconds()
	if err != nil {
		log.Printf("WEBHOOK: failed to send to %s: %v", entry.URL, err)
		sendErr := fmt.Errorf("sending webhook: %w", err)
		res := Result{
			EntryID:    entry.ID,
			HistoryID:  historyID,
			IAM:        name,
			URL:        entry.URL,
			Status:     "error",
			DurationMs: durationMs,
			Error:      sendErr.Error(),
		}
		if d.onResult != nil {
			d.onResult(res)
		}
		return res, sendErr
	}
	defer func() { _ = resp.Body.Close() }()

	res := Result{
		EntryID:    entry.ID,
		HistoryID:  historyID,
		IAM:        name,
		URL:        entry.URL,
		HTTPStatus: resp.StatusCode,
		DurationMs: durationMs,
	}

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, resp.Body)
		log.Printf("WEBHOOK: successfully sent to %s (status %d)", entry.URL, resp.StatusCode)
		res.Status = "ok"
		if d.onResult != nil {
			d.onResult(res)
		}
		return res, nil
	}

	respSnippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	var statusErr error
	if trimmed := strings.TrimSpace(string(respSnippet)); trimmed != "" {
		statusErr = fmt.Errorf("webhook returned status %d: %s", resp.StatusCode, trimmed)
	} else {
		statusErr = fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}
	log.Printf("WEBHOOK: received non-2xx response from %s: %d", entry.URL, resp.StatusCode)
	res.Status = "error"
	res.Error = statusErr.Error()
	if d.onResult != nil {
		d.onResult(res)
	}
	return res, statusErr
}

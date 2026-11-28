package main

import (
	"context"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tracyhatemice/who/internal/storage"
)

const (
	accessLogBufferSize    = 4096
	accessLogBatchSize     = 128
	accessLogFlushInterval = 250 * time.Millisecond
)

// AccessLogger buffers public HTTP access log entries and flushes them to SQLite in batches.
type AccessLogger struct {
	db          *storage.DB
	ch          chan storage.AccessLogEntry
	done        chan struct{}
	sendMu      sync.RWMutex
	closeOnce   sync.Once
	closed      atomic.Bool
	shutdownCtx atomic.Pointer[context.Context]
	closeErr    error
}

// NewAccessLogger creates and starts a background batched access logger.
// Passing a nil *storage.DB returns a safe no-op logger without spawning a goroutine.
func NewAccessLogger(db *storage.DB) *AccessLogger {
	if db == nil {
		return &AccessLogger{}
	}
	l := &AccessLogger{
		db:   db,
		ch:   make(chan storage.AccessLogEntry, accessLogBufferSize),
		done: make(chan struct{}),
	}
	go l.run()
	return l
}

// sanitizeLogPath strips any query string starting at '?' so query tokens never enter access_logs.
func sanitizeLogPath(rawPath string) string {
	path, _, _ := strings.Cut(rawPath, "?")
	return path
}

// Record sanitizes e.Path, populates CreatedAt when zero, and enqueues the entry without blocking.
// Safe on a nil *AccessLogger, a no-op logger, or concurrently with/after Close.
//
//nolint:gocritic // hugeParam: value semantics match AccessLogger API contract and avoid mutating caller state.
func (l *AccessLogger) Record(e storage.AccessLogEntry) {
	if l == nil || l.db == nil || l.closed.Load() {
		return
	}

	e.Path = sanitizeLogPath(e.Path)
	if e.CreatedAt <= 0 {
		e.CreatedAt = time.Now().UnixMilli()
	}

	l.sendMu.RLock()
	if l.closed.Load() {
		l.sendMu.RUnlock()
		return
	}
	select {
	case l.ch <- e:
	default:
	}
	l.sendMu.RUnlock()
}

// Close stops accepting new entries and flushes remaining buffered entries until complete or ctx expires.
func (l *AccessLogger) Close(ctx context.Context) error {
	if l == nil || l.db == nil {
		return nil
	}

	l.closeOnce.Do(func() {
		if ctx != nil {
			l.shutdownCtx.Store(&ctx)
		}
		l.closed.Store(true)
		l.sendMu.Lock()
		close(l.ch)
		l.sendMu.Unlock()
	})

	select {
	case <-l.done:
		return l.closeErr
	default:
	}

	var ctxDone <-chan struct{}
	if ctx != nil {
		ctxDone = ctx.Done()
	}

	select {
	case <-l.done:
		return l.closeErr
	case <-ctxDone:
		return ctx.Err()
	}
}

func (l *AccessLogger) flushContext() context.Context {
	if p := l.shutdownCtx.Load(); p != nil {
		return *p
	}
	return context.Background()
}

func (l *AccessLogger) flushBatch(ctx context.Context, batch []storage.AccessLogEntry) error {
	if len(batch) == 0 {
		return nil
	}
	if err := l.db.BatchInsertAccessLogs(ctx, batch); err != nil {
		log.Printf("ACCESSLOG: failed to flush %d entries: %v", len(batch), err)
		return err
	}
	return nil
}

func (l *AccessLogger) flushAndReset(batch *[]storage.AccessLogEntry) bool {
	if len(*batch) == 0 {
		return false
	}
	ctx := l.flushContext()
	err := l.flushBatch(ctx, *batch)
	clear(*batch)
	*batch = (*batch)[:0]
	if err != nil && l.closed.Load() {
		if l.closeErr == nil {
			l.closeErr = err
		}
		return ctx.Err() != nil
	}
	return false
}

func (l *AccessLogger) run() {
	defer close(l.done)

	ticker := time.NewTicker(accessLogFlushInterval)
	defer ticker.Stop()

	batch := make([]storage.AccessLogEntry, 0, accessLogBatchSize)

	for {
		select {
		case entry, ok := <-l.ch:
			if !ok {
				_ = l.flushAndReset(&batch)
				return
			}
			batch = append(batch, entry)
			if len(batch) >= accessLogBatchSize && l.flushAndReset(&batch) {
				return
			}
		case <-ticker.C:
			if l.flushAndReset(&batch) {
				return
			}
		}
	}
}

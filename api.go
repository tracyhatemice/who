package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tracyhatemice/who/ddns"
	"github.com/tracyhatemice/who/internal/auth"
	"github.com/tracyhatemice/who/internal/storage"
	"github.com/tracyhatemice/who/webhook"
)

const (
	maxAdminBodyBytes   = 2 << 20
	iamTokenRandomBytes = 24
	sessionPrefixShow   = 12
	minSessionPrefixLen = 8
	maxIAMNameLen       = 253
	maxSecretNameLen    = 128
)

// DeliveryDTO is the camelCase JSON representation of a side-effect delivery outcome.
type DeliveryDTO struct {
	ID         int64  `json:"id"`
	HistoryID  int64  `json:"historyId"`
	IAM        string `json:"iam"`
	Kind       string `json:"kind"`
	TargetID   int64  `json:"targetId"`
	Target     string `json:"target"`
	Status     string `json:"status"`
	HTTPStatus int    `json:"httpStatus"`
	DurationMs int64  `json:"durationMs"`
	Error      string `json:"error"`
	CreatedAt  int64  `json:"createdAt"`
	OldIP      string `json:"oldIp,omitempty"`
	NewIP      string `json:"newIp,omitempty"`
	Source     string `json:"source,omitempty"`
}

// IPChangeDTO is the camelCase JSON representation of an IP transition with child deliveries.
type IPChangeDTO struct {
	ID         int64         `json:"id"`
	IAM        string        `json:"iam"`
	OldIP      string        `json:"oldIp"`
	NewIP      string        `json:"newIp"`
	Source     string        `json:"source"`
	ClientIP   string        `json:"clientIp"`
	CreatedAt  int64         `json:"createdAt"`
	Deliveries []DeliveryDTO `json:"deliveries"`
}

// HistogramBucketDTO is the camelCase JSON representation of a time-bucketed traffic count.
type HistogramBucketDTO struct {
	BucketStartMs int64 `json:"bucketStartMs"`
	IAM           int64 `json:"iam"`
	Whois         int64 `json:"whois"`
	Whoami        int64 `json:"whoami"`
}

// OverviewDTO is the JSON response returned by GET /api/v1/overview.
type OverviewDTO struct {
	TotalRecords      int                  `json:"totalRecords"`
	AliasCount        int                  `json:"aliasCount"`
	EphemeralCount    int                  `json:"ephemeralCount"`
	DDNSCount         int                  `json:"ddnsCount"`
	WebhookCount      int                  `json:"webhookCount"`
	TouchCount        int                  `json:"touchCount"`
	Changes24h        int64                `json:"changes24h"`
	IAMHits24h        int64                `json:"iamHits24h"`
	WhoisHits24h      int64                `json:"whoisHits24h"`
	WhoamiHits24h     int64                `json:"whoamiHits24h"`
	DeliveryErrors24h int64                `json:"deliveryErrors24h"`
	RecentChanges     []IPChangeDTO        `json:"recentChanges"`
	RecentErrors      []DeliveryDTO        `json:"recentErrors"`
	TrafficBuckets    []HistogramBucketDTO `json:"trafficBuckets"`
}

// RecordDTO is the JSON representation of a persisted, alias, or ephemeral IAM record.
type RecordDTO struct {
	IAM          string       `json:"iam"`
	IP           string       `json:"ip"`
	IPs          []string     `json:"ips"`
	IsAlias      bool         `json:"isAlias"`
	Alias        []string     `json:"alias"`
	Ephemeral    bool         `json:"ephemeral"`
	HasToken     bool         `json:"hasToken"`
	LastUpdate   int64        `json:"lastUpdate"`
	DDNSCount    int          `json:"ddnsCount"`
	WebhookCount int          `json:"webhookCount"`
	TouchCount   int          `json:"touchCount"`
	LastDelivery *DeliveryDTO `json:"lastDelivery"`
	CreatedAt    int64        `json:"createdAt"`
	UpdatedAt    int64        `json:"updatedAt"`
}

// DDNSSecretDTO is the JSON representation of a reusable DDNS provider credential bundle with masked secret fields.
type DDNSSecretDTO struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Provider    string            `json:"provider"`
	Credentials map[string]string `json:"credentials"`
	UsageCount  int               `json:"usageCount"`
	CreatedAt   int64             `json:"createdAt"`
	UpdatedAt   int64             `json:"updatedAt"`
}

// DDNSDTO is the JSON representation of a DDNS rule referencing a saved provider secret.
type DDNSDTO struct {
	ID           int64        `json:"id"`
	IAM          string       `json:"iam"`
	Provider     string       `json:"provider"`
	SecretID     int64        `json:"secretId"`
	SecretName   string       `json:"secretName"`
	Domain       string       `json:"domain"`
	IPVersion    string       `json:"ipVersion"`
	ZoneID       string       `json:"zoneId"`
	TTL          int          `json:"ttl"`
	Enabled      bool         `json:"enabled"`
	LastDelivery *DeliveryDTO `json:"lastDelivery"`
	CreatedAt    int64        `json:"createdAt"`
	UpdatedAt    int64        `json:"updatedAt"`
}

// WebhookDTO is the JSON representation of a webhook rule with masked header values.
type WebhookDTO struct {
	ID           int64             `json:"id"`
	IAM          string            `json:"iam"`
	URL          string            `json:"url"`
	Method       string            `json:"method"`
	Headers      map[string]string `json:"headers"`
	Enabled      bool              `json:"enabled"`
	LastDelivery *DeliveryDTO      `json:"lastDelivery"`
	CreatedAt    int64             `json:"createdAt"`
	UpdatedAt    int64             `json:"updatedAt"`
}

// TouchDTO is the JSON representation of a touch-file rule with live TouchRecord preview.
type TouchDTO struct {
	ID           int64        `json:"id"`
	IAM          string       `json:"iam"`
	Path         string       `json:"path"`
	Enabled      bool         `json:"enabled"`
	Preview      TouchRecord  `json:"preview"`
	LastDelivery *DeliveryDTO `json:"lastDelivery"`
	CreatedAt    int64        `json:"createdAt"`
	UpdatedAt    int64        `json:"updatedAt"`
}

// DeliveryTestResultDTO is returned by synchronous DDNS, webhook, and touch test/write actions.
type DeliveryTestResultDTO struct {
	Kind       string       `json:"kind"`
	TargetID   int64        `json:"targetId"`
	IAM        string       `json:"iam"`
	Target     string       `json:"target"`
	IP         string       `json:"ip,omitempty"`
	Status     string       `json:"status"`
	HTTPStatus int          `json:"httpStatus"`
	DurationMs int64        `json:"durationMs"`
	Error      string       `json:"error"`
	Preview    *TouchRecord `json:"preview,omitempty"`
}

// AccessLogDTO is the camelCase JSON representation of an HTTP access log entry.
type AccessLogDTO struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	IAM        string `json:"iam"`
	ClientIP   string `json:"clientIp"`
	ResultIP   string `json:"resultIp"`
	StatusCode int    `json:"statusCode"`
	Changed    bool   `json:"changed"`
	DurationUs int64  `json:"durationUs"`
	UserAgent  string `json:"userAgent"`
	CreatedAt  int64  `json:"createdAt"`
}

// AuditLogDTO is the camelCase JSON representation of an administrative or auth audit event.
type AuditLogDTO struct {
	ID         int64  `json:"id"`
	ActorSub   string `json:"actorSub"`
	ActorEmail string `json:"actorEmail"`
	Category   string `json:"category"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	Summary    string `json:"summary"`
	IP         string `json:"ip"`
	UserAgent  string `json:"userAgent"`
	CreatedAt  int64  `json:"createdAt"`
}

// AccessLogPageDTO is the camelCase JSON response returned by GET /api/v1/access-logs.
type AccessLogPageDTO struct {
	Items      []AccessLogDTO        `json:"items"`
	Total      int64                 `json:"total"`
	Page       int                   `json:"page"`
	PageSize   int                   `json:"pageSize"`
	TotalPages int                   `json:"totalPages"`
	NextCursor int64                 `json:"nextCursor"`
	Histogram  []HistogramBucketDTO  `json:"histogram"`
	Top        *storage.TopBreakdown `json:"top,omitempty"`
	Facets     map[string][]string   `json:"facets,omitempty"`
}

// AuditLogPageDTO is the camelCase JSON response returned by GET /api/v1/audit-logs.
type AuditLogPageDTO struct {
	Items      []AuditLogDTO         `json:"items"`
	Total      int64                 `json:"total"`
	Page       int                   `json:"page"`
	PageSize   int                   `json:"pageSize"`
	TotalPages int                   `json:"totalPages"`
	NextCursor int64                 `json:"nextCursor"`
	Top        *storage.TopBreakdown `json:"top,omitempty"`
	Facets     map[string][]string   `json:"facets,omitempty"`
}

// IPHistoryPageDTO is the camelCase JSON response returned by record and global IP history endpoints.
type IPHistoryPageDTO struct {
	Items      []IPChangeDTO         `json:"items"`
	Total      int64                 `json:"total"`
	Page       int                   `json:"page"`
	PageSize   int                   `json:"pageSize"`
	TotalPages int                   `json:"totalPages"`
	NextCursor int64                 `json:"nextCursor"`
	Top        *storage.TopBreakdown `json:"top,omitempty"`
	Facets     map[string][]string   `json:"facets,omitempty"`
}

// DeliveryLogPageDTO is the camelCase JSON response returned by GET /api/v1/delivery-logs.
type DeliveryLogPageDTO struct {
	Items      []DeliveryDTO         `json:"items"`
	Total      int64                 `json:"total"`
	Page       int                   `json:"page"`
	PageSize   int                   `json:"pageSize"`
	TotalPages int                   `json:"totalPages"`
	NextCursor int64                 `json:"nextCursor"`
	Top        *storage.TopBreakdown `json:"top,omitempty"`
	Facets     map[string][]string   `json:"facets,omitempty"`
}

// SessionDTO is the safe JSON representation of an active admin session without raw or full hashed tokens.
type SessionDTO struct {
	IDPrefix   string `json:"idPrefix"`
	Current    bool   `json:"current"`
	Sub        string `json:"sub"`
	Email      string `json:"email"`
	Name       string `json:"name"`
	IP         string `json:"ip"`
	UserAgent  string `json:"userAgent"`
	CreatedAt  int64  `json:"createdAt"`
	LastSeenAt int64  `json:"lastSeenAt"`
	ExpiresAt  int64  `json:"expiresAt"`
}

// SettingsDTO is the JSON representation of retention settings and SQLite database size.
type SettingsDTO struct {
	AccessLogRetentionDays int   `json:"accessLogRetentionDays"`
	AuditLogRetentionDays  int   `json:"auditLogRetentionDays"`
	IPHistoryRetentionDays int   `json:"ipHistoryRetentionDays"`
	DBSizeBytes            int64 `json:"dbSizeBytes"`
}

type recordRequest struct {
	IAM          string   `json:"iam"`
	IP           string   `json:"ip"`
	IsAlias      *bool    `json:"isAlias"`
	IsAliasSnake *bool    `json:"is_alias"`
	Alias        []string `json:"alias"`
}

func (r *recordRequest) effectiveIsAlias() bool {
	if r.IsAlias != nil {
		return *r.IsAlias
	}
	if r.IsAliasSnake != nil {
		return *r.IsAliasSnake
	}
	return len(r.Alias) > 0
}

type secretRequest struct {
	Name        string            `json:"name"`
	Provider    string            `json:"provider"`
	Credentials map[string]string `json:"credentials"`
}

type ddnsRequest struct {
	IAM            string `json:"iam"`
	Provider       string `json:"provider"`
	SecretID       int64  `json:"secretId"`
	SecretIDSnake  int64  `json:"secret_id"`
	Domain         string `json:"domain"`
	IPVersion      string `json:"ipVersion"`
	IPVersionSnake string `json:"ip_version"`
	ZoneID         string `json:"zoneId"`
	ZoneIDSnake    string `json:"zone_id"`
	TTL            int    `json:"ttl"`
	Enabled        *bool  `json:"enabled"`
}

type webhookRequest struct {
	IAM     string            `json:"iam"`
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Enabled *bool             `json:"enabled"`
}

type touchRequest struct {
	IAM     string `json:"iam"`
	Path    string `json:"path"`
	Enabled *bool  `json:"enabled"`
}

type tokenActionRequest struct {
	Clear bool `json:"clear"`
}

type testTriggerRequest struct {
	IP string `json:"ip"`
}

type settingsRequest struct {
	AccessDays       *int `json:"accessLogRetentionDays"`
	AccessDaysSnake  *int `json:"access_log_retention_days"`
	AuditDays        *int `json:"auditLogRetentionDays"`
	AuditDaysSnake   *int `json:"audit_log_retention_days"`
	HistoryDays      *int `json:"ipHistoryRetentionDays"`
	HistoryDaysSnake *int `json:"ip_history_retention_days"`
}

type backupImportRequest struct {
	Mode     string                       `json:"mode"`
	Backup   *storage.BackupPayload       `json:"backup"`
	Who      []storage.BackupWhoEntry     `json:"who"`
	Secrets  []storage.BackupSecretEntry  `json:"secrets"`
	DDNS     []storage.BackupDDNSEntry    `json:"ddns"`
	Webhooks []storage.BackupWebhookEntry `json:"webhooks"`
	Touch    []storage.BackupTouchEntry   `json:"touch"`
}

// AdminAPIHandler mounts all /api/v1/* management, observability, session, and backup routes
// under basePath, guarded by s.auth.RequireAdmin.
func (s *Server) AdminAPIHandler(basePath string) http.Handler {
	apiPrefix := normalizeAPIBasePrefix(basePath)
	mux := s.buildAdminAPIMux()
	stripped := http.StripPrefix(apiPrefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if s.db == nil {
			writeAPIError(w, http.StatusServiceUnavailable, "database is not configured")
			return
		}
		mux.ServeHTTP(w, r)
	}))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s == nil || s.auth == nil {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Referrer-Policy", "same-origin")
			writeAPIError(w, http.StatusServiceUnavailable, "oidc authentication is not configured")
			return
		}
		s.auth.RequireAdmin(stripped).ServeHTTP(w, r)
	})
}

func normalizeAPIBasePrefix(basePath string) string {
	trimmed := strings.Trim(strings.TrimSpace(basePath), "/")
	if trimmed == "" {
		return "/api/v1"
	}
	return "/" + trimmed + "/api/v1"
}

func (s *Server) buildAdminAPIMux() *http.ServeMux {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /overview", s.handleAPIOverview)

	mux.HandleFunc("GET /records", s.handleAPIListRecords)
	mux.HandleFunc("POST /records", s.handleAPICreateRecord)
	mux.HandleFunc("PUT /records/{iam}", s.handleAPIUpdateRecord)
	mux.HandleFunc("DELETE /records/{iam}", s.handleAPIDeleteRecord)
	mux.HandleFunc("POST /records/{iam}/persist", s.handleAPIPersistRecord)
	mux.HandleFunc("POST /records/{iam}/token", s.handleAPIRotateOrClearToken)
	mux.HandleFunc("DELETE /records/{iam}/token", s.handleAPIClearToken)
	mux.HandleFunc("POST /records/{iam}/sync", s.handleAPISyncRecord)
	mux.HandleFunc("GET /records/{iam}/history", s.handleAPIRecordHistory)

	mux.HandleFunc("GET /secrets", s.handleAPIListSecrets)
	mux.HandleFunc("POST /secrets", s.handleAPICreateSecret)
	mux.HandleFunc("PUT /secrets/{id}", s.handleAPIUpdateSecret)
	mux.HandleFunc("DELETE /secrets/{id}", s.handleAPIDeleteSecret)

	mux.HandleFunc("GET /ddns", s.handleAPIListDDNS)
	mux.HandleFunc("POST /ddns", s.handleAPICreateDDNS)
	mux.HandleFunc("PUT /ddns/{id}", s.handleAPIUpdateDDNS)
	mux.HandleFunc("DELETE /ddns/{id}", s.handleAPIDeleteDDNS)
	mux.HandleFunc("POST /ddns/{id}/test", s.handleAPITestDDNS)

	mux.HandleFunc("GET /webhooks", s.handleAPIListWebhooks)
	mux.HandleFunc("POST /webhooks", s.handleAPICreateWebhook)
	mux.HandleFunc("PUT /webhooks/{id}", s.handleAPIUpdateWebhook)
	mux.HandleFunc("DELETE /webhooks/{id}", s.handleAPIDeleteWebhook)
	mux.HandleFunc("POST /webhooks/{id}/test", s.handleAPITestWebhook)

	mux.HandleFunc("GET /touch", s.handleAPIListTouch)
	mux.HandleFunc("POST /touch", s.handleAPICreateTouch)
	mux.HandleFunc("PUT /touch/{id}", s.handleAPIUpdateTouch)
	mux.HandleFunc("DELETE /touch/{id}", s.handleAPIDeleteTouch)
	mux.HandleFunc("POST /touch/{id}/write", s.handleAPIWriteTouch)

	mux.HandleFunc("GET /access-logs", s.handleAPIAccessLogs)
	mux.HandleFunc("GET /ip-history", s.handleAPIIPHistory)
	mux.HandleFunc("GET /delivery-logs", s.handleAPIDeliveryLogs)
	mux.HandleFunc("GET /audit-logs", s.handleAPIAuditLogs)

	mux.HandleFunc("GET /settings", s.handleAPIGetSettings)
	mux.HandleFunc("PUT /settings", s.handleAPIUpdateSettings)
	mux.HandleFunc("POST /settings/prune", s.handleAPIPruneLogs)

	mux.HandleFunc("GET /sessions", s.handleAPIListSessions)
	mux.HandleFunc("DELETE /sessions/{prefix}", s.handleAPIDeleteSession)

	mux.HandleFunc("GET /backup/export", s.handleAPIBackupExport)
	mux.HandleFunc("POST /backup/import", s.handleAPIBackupImport)

	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeAPIError(w, http.StatusNotFound, "endpoint not found")
	})
	return mux
}

func (s *Server) handleAPIOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	sinceMs, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)

	stats, err := s.db.OverviewStats(ctx, sinceMs)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load overview")
		return
	}

	writeAPIJSON(w, http.StatusOK, OverviewDTO{
		TotalRecords:      stats.TotalRecords,
		AliasCount:        stats.AliasCount,
		EphemeralCount:    s.countEphemeralRecords(),
		DDNSCount:         stats.DDNSCount,
		WebhookCount:      stats.WebhookCount,
		TouchCount:        stats.TouchCount,
		Changes24h:        stats.Changes24h,
		IAMHits24h:        stats.IAMHits24h,
		WhoisHits24h:      stats.WhoisHits24h,
		WhoamiHits24h:     stats.WhoamiHits24h,
		DeliveryErrors24h: stats.DeliveryErrors24h,
		RecentChanges:     toIPChangeDTOs(stats.RecentChanges),
		RecentErrors:      toDeliveryDTOs(stats.RecentErrors),
		TrafficBuckets:    toHistogramDTOs(stats.TrafficBuckets),
	})
}

func (s *Server) countEphemeralRecords() int {
	if s.store == nil {
		return 0
	}
	snap := s.store.Snapshot()
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()

	count := 0
	for name, rec := range snap {
		if rec.IP == "" {
			continue
		}
		if s.whoNames != nil && s.whoNames[name] {
			continue
		}
		if s.aliases != nil {
			if _, isAlias := s.aliases[name]; isAlias {
				continue
			}
		}
		count++
	}
	return count
}

type recordMetaIndex struct {
	ddnsCount    map[string]int
	webhookCount map[string]int
	touchCount   map[string]int
	lastDelivery map[string]DeliveryDTO
}

func (s *Server) loadRecordMetaIndex(ctx context.Context) (recordMetaIndex, error) {
	idx := recordMetaIndex{
		ddnsCount:    make(map[string]int),
		webhookCount: make(map[string]int),
		touchCount:   make(map[string]int),
		lastDelivery: make(map[string]DeliveryDTO),
	}

	ddnsRows, err := s.db.ListDDNSRecords(ctx)
	if err != nil {
		return idx, err
	}
	whRows, err := s.db.ListWebhookRecords(ctx)
	if err != nil {
		return idx, err
	}
	touchRows, err := s.db.ListTouchRecords(ctx)
	if err != nil {
		return idx, err
	}
	latest, err := s.db.LatestDeliveriesByTarget(ctx)
	if err != nil {
		return idx, err
	}

	for i := range ddnsRows {
		row := &ddnsRows[i]
		idx.ddnsCount[row.IAM]++
		mergeLatestIAMDelivery(idx.lastDelivery, row.IAM, latest, "ddns", row.ID)
	}
	for i := range whRows {
		row := &whRows[i]
		idx.webhookCount[row.IAM]++
		mergeLatestIAMDelivery(idx.lastDelivery, row.IAM, latest, "webhook", row.ID)
	}
	for i := range touchRows {
		row := &touchRows[i]
		idx.touchCount[row.IAM]++
		mergeLatestIAMDelivery(idx.lastDelivery, row.IAM, latest, "touch", row.ID)
	}
	return idx, nil
}

func mergeLatestIAMDelivery(
	dest map[string]DeliveryDTO,
	iam string,
	latest map[string]storage.DeliveryLogEntry,
	kind string,
	targetID int64,
) {
	d, ok := latest[kind+":"+strconv.FormatInt(targetID, 10)]
	if !ok {
		return
	}
	cur, exists := dest[iam]
	if !exists || d.CreatedAt > cur.CreatedAt || (d.CreatedAt == cur.CreatedAt && d.ID > cur.ID) {
		dest[iam] = toDeliveryDTO(&d)
	}
}

func (s *Server) buildRecordDTO(rec *storage.WhoRecord, snap map[string]StoreSnapshot, idx *recordMetaIndex) RecordDTO {
	dto := RecordDTO{
		IAM:          rec.IAM,
		IPs:          []string{},
		IsAlias:      rec.IsAlias,
		Alias:        []string{},
		Ephemeral:    false,
		HasToken:     !rec.IsAlias && rec.TokenHash != "",
		DDNSCount:    idx.ddnsCount[rec.IAM],
		WebhookCount: idx.webhookCount[rec.IAM],
		TouchCount:   idx.touchCount[rec.IAM],
		CreatedAt:    rec.CreatedAt,
		UpdatedAt:    rec.UpdatedAt,
	}
	if d, ok := idx.lastDelivery[rec.IAM]; ok {
		copyD := d
		dto.LastDelivery = &copyD
	}

	if rec.IsAlias {
		dto.Alias = append([]string{}, rec.Alias...)
		for _, member := range rec.Alias {
			if mSnap, ok := snap[member]; ok && mSnap.IP != "" {
				dto.IPs = append(dto.IPs, mSnap.IP)
				if mSnap.LastUpdate > dto.LastUpdate {
					dto.LastUpdate = mSnap.LastUpdate
				}
			}
		}
		return dto
	}

	ip := rec.IP
	lastUpdate := rec.LastUpdate
	if sSnap, ok := snap[rec.IAM]; ok && sSnap.IP != "" {
		ip = sSnap.IP
		lastUpdate = sSnap.LastUpdate
	}
	dto.IP = ip
	dto.LastUpdate = lastUpdate
	if ip != "" {
		dto.IPs = []string{ip}
	}
	return dto
}

func (s *Server) loadSingleRecordDTO(ctx context.Context, iam string) (RecordDTO, error) {
	rec, err := s.db.GetWhoRecord(ctx, iam)
	if err != nil {
		return RecordDTO{}, err
	}
	idx, err := s.loadRecordMetaIndex(ctx)
	if err != nil {
		return RecordDTO{}, err
	}
	var snap map[string]StoreSnapshot
	if s.store != nil {
		snap = s.store.Snapshot()
	}
	return s.buildRecordDTO(&rec, snap, &idx), nil
}

func (s *Server) handleAPIListRecords(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	whoRows, err := s.db.ListWhoRecords(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list records")
		return
	}
	idx, err := s.loadRecordMetaIndex(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load record metadata")
		return
	}

	var snap map[string]StoreSnapshot
	if s.store != nil {
		snap = s.store.Snapshot()
	}

	persistedSet := make(map[string]bool, len(whoRows))
	items := make([]RecordDTO, 0, len(whoRows)+len(snap))
	for i := range whoRows {
		persistedSet[whoRows[i].IAM] = true
		items = append(items, s.buildRecordDTO(&whoRows[i], snap, &idx))
	}

	for name, sSnap := range snap {
		if persistedSet[name] || sSnap.IP == "" {
			continue
		}
		ephem := RecordDTO{
			IAM:          name,
			IP:           sSnap.IP,
			IPs:          []string{sSnap.IP},
			Alias:        []string{},
			Ephemeral:    true,
			LastUpdate:   sSnap.LastUpdate,
			DDNSCount:    idx.ddnsCount[name],
			WebhookCount: idx.webhookCount[name],
			TouchCount:   idx.touchCount[name],
		}
		if d, ok := idx.lastDelivery[name]; ok {
			copyD := d
			ephem.LastDelivery = &copyD
		}
		items = append(items, ephem)
	}

	sort.Slice(items, func(i, j int) bool {
		return items[i].IAM < items[j].IAM
	})
	writeAPIJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAPICreateRecord(w http.ResponseWriter, r *http.Request) {
	var req recordRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	iam := strings.TrimSpace(req.IAM)
	if err := validateIAMName(iam); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	if _, err := s.db.GetWhoRecord(ctx, iam); err == nil {
		writeAPIError(w, http.StatusConflict, "record already exists")
		return
	} else if !errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusInternalServerError, "failed to inspect existing record")
		return
	}

	isAlias, cleanAlias, normIP, valErr := s.validateRecordMutation(ctx, iam, &req)
	if valErr != nil {
		writeAPIError(w, http.StatusBadRequest, valErr.Error())
		return
	}

	prevIP, lastUpdate, changed, upsertErr := s.applyRecordUpsert(ctx, iam, isAlias, cleanAlias, normIP, 0, false)
	if upsertErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to create record")
		return
	}
	if err := s.ReloadFromDB(ctx); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.postRecordMutationEffects(r, iam, prevIP, normIP, lastUpdate, isAlias, changed, nil)
	s.recordAdminAudit(r, "record", "record.create", iam, summarizeRecordMutation("Created", iam, isAlias, cleanAlias, normIP))

	dto, err := s.loadSingleRecordDTO(ctx, iam)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load created record")
		return
	}
	writeAPIJSON(w, http.StatusCreated, dto)
}

func (s *Server) handleAPIUpdateRecord(w http.ResponseWriter, r *http.Request) {
	iam := strings.TrimSpace(r.PathValue("iam"))
	if err := validateIAMName(iam); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req recordRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.IAM != "" && strings.TrimSpace(req.IAM) != iam {
		writeAPIError(w, http.StatusBadRequest, "iam in path and body must match")
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetWhoRecord(ctx, iam)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "record not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load record")
		return
	}

	isAlias, cleanAlias, normIP, valErr := s.validateRecordMutation(ctx, iam, &req)
	if valErr != nil {
		writeAPIError(w, http.StatusBadRequest, valErr.Error())
		return
	}

	preTouch := s.touchEntriesFor(iam)
	clearToken := isAlias && existing.TokenHash != ""
	prevIP, lastUpdate, changed, upsertErr := s.applyRecordUpsert(ctx, iam, isAlias, cleanAlias, normIP, existing.CreatedAt, clearToken)
	if upsertErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to update record")
		return
	}
	if reloadErr := s.ReloadFromDB(ctx); reloadErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.postRecordMutationEffects(r, iam, prevIP, normIP, lastUpdate, isAlias, changed, preTouch)
	s.recordAdminAudit(r, "record", "record.update", iam, summarizeRecordMutation("Updated", iam, isAlias, cleanAlias, normIP))

	dto, err := s.loadSingleRecordDTO(ctx, iam)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load updated record")
		return
	}
	writeAPIJSON(w, http.StatusOK, dto)
}

func (s *Server) applyRecordUpsert(
	ctx context.Context,
	iam string,
	isAlias bool,
	cleanAlias []string,
	normIP string,
	createdAt int64,
	clearToken bool,
) (prevIP string, lastUpdate int64, changed bool, err error) {
	s.configMu.Lock()
	defer s.configMu.Unlock()

	if clearToken {
		_ = s.db.SetWhoTokenHash(ctx, iam, "")
	}

	if isAlias {
		if s.store != nil {
			s.store.Delete(iam)
		}
		err = s.db.UpsertWhoRecord(ctx, storage.WhoRecord{
			IAM:       iam,
			IsAlias:   true,
			Alias:     cleanAlias,
			CreatedAt: createdAt,
		})
		return "", 0, false, err
	}

	if normIP == "" {
		if s.store != nil {
			s.store.Delete(iam)
		}
		err = s.db.UpsertWhoRecord(ctx, storage.WhoRecord{
			IAM:       iam,
			IP:        "",
			CreatedAt: createdAt,
		})
		return "", 0, false, err
	}

	if s.store != nil {
		prevIP, lastUpdate, changed = s.store.SetWithPrev(iam, normIP)
	} else {
		lastUpdate = time.Now().Unix()
		changed = true
	}
	err = s.db.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM:        iam,
		IP:         normIP,
		LastUpdate: lastUpdate,
		CreatedAt:  createdAt,
	})
	return prevIP, lastUpdate, changed, err
}

func (s *Server) postRecordMutationEffects(
	r *http.Request,
	iam, prevIP, normIP string,
	lastUpdate int64,
	isAlias, changed bool,
	preTouch []TouchEntry,
) {
	if !isAlias && normIP != "" && changed {
		bgCtx := context.WithoutCancel(r.Context())
		histID := s.recordAdminIPChange(bgCtx, iam, prevIP, normIP, "admin", getClientIP(r), lastUpdate)
		s.dispatchSideEffects(histID, iam, normIP) //nolint:contextcheck // side-effect goroutines outlive the HTTP request.
		return
	}
	s.rewriteMergedTouchAsync(preTouch, s.touchEntriesFor(iam)) //nolint:contextcheck // touch rewrite goroutines outlive the HTTP request.
}

func (s *Server) handleAPIDeleteRecord(w http.ResponseWriter, r *http.Request) {
	iam := strings.TrimSpace(r.PathValue("iam"))
	if iam == "" {
		writeAPIError(w, http.StatusBadRequest, "iam is required")
		return
	}

	ctx := r.Context()
	preTouch := s.touchEntriesFor(iam)

	s.configMu.Lock()
	var hadStore bool
	if s.store != nil {
		_, hadStore = s.store.Get(iam)
		s.store.Delete(iam)
	}
	delErr := s.db.DeleteWhoRecord(ctx, iam)
	s.configMu.Unlock()

	if errors.Is(delErr, storage.ErrNotFound) && !hadStore {
		writeAPIError(w, http.StatusNotFound, "record not found")
		return
	}
	if delErr != nil && !errors.Is(delErr, storage.ErrNotFound) {
		writeAPIError(w, http.StatusInternalServerError, "failed to delete record")
		return
	}

	if err := s.ReloadFromDB(ctx); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}
	s.rewriteMergedTouchAsync(preTouch, s.touchEntriesFor(iam)) //nolint:contextcheck // touch rewrite goroutines outlive the HTTP request.
	s.recordAdminAudit(r, "record", "record.delete", iam, fmt.Sprintf("Deleted record %q", iam))

	writeAPIJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAPIPersistRecord(w http.ResponseWriter, r *http.Request) {
	iam := strings.TrimSpace(r.PathValue("iam"))
	if err := validateIAMName(iam); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	if _, err := s.db.GetWhoRecord(ctx, iam); err == nil {
		writeAPIError(w, http.StatusConflict, "record is already persisted")
		return
	} else if !errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusInternalServerError, "failed to inspect record")
		return
	}

	if s.store == nil {
		writeAPIError(w, http.StatusNotFound, "ephemeral record not found")
		return
	}

	s.configMu.Lock()
	ip, lastUpdate, ok := s.store.GetRecord(iam)
	if !ok || ip == "" {
		s.configMu.Unlock()
		writeAPIError(w, http.StatusNotFound, "ephemeral record not found")
		return
	}
	err := s.db.UpsertWhoRecord(ctx, storage.WhoRecord{
		IAM:        iam,
		IP:         ip,
		LastUpdate: lastUpdate,
	})
	s.configMu.Unlock()

	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to persist record")
		return
	}
	if reloadErr := s.ReloadFromDB(ctx); reloadErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.recordAdminAudit(r, "record", "record.persist", iam, fmt.Sprintf("Persisted ephemeral record %q (%s)", iam, ip))
	dto, err := s.loadSingleRecordDTO(ctx, iam)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load persisted record")
		return
	}
	writeAPIJSON(w, http.StatusOK, dto)
}

func (s *Server) handleAPIRotateOrClearToken(w http.ResponseWriter, r *http.Request) {
	var req tokenActionRequest
	if err := decodeOptionalJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.Clear {
		s.clearRecordToken(w, r)
		return
	}
	s.rotateRecordToken(w, r)
}

func (s *Server) handleAPIClearToken(w http.ResponseWriter, r *http.Request) {
	s.clearRecordToken(w, r)
}

func (s *Server) rotateRecordToken(w http.ResponseWriter, r *http.Request) {
	iam := strings.TrimSpace(r.PathValue("iam"))
	ctx := r.Context()

	rec, err := s.db.GetWhoRecord(ctx, iam)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "persisted record not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load record")
		return
	}
	if rec.IsAlias {
		writeAPIError(w, http.StatusBadRequest, "aliases do not support update tokens")
		return
	}

	rawBytes := make([]byte, iamTokenRandomBytes)
	if _, randErr := rand.Read(rawBytes); randErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}
	rawToken := base64.RawURLEncoding.EncodeToString(rawBytes)
	sum := sha256.Sum256([]byte(rawToken))
	tokenHash := hex.EncodeToString(sum[:])

	if err := s.db.SetWhoTokenHash(ctx, iam, tokenHash); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to save token")
		return
	}
	if err := s.ReloadFromDB(ctx); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.recordAdminAudit(r, "record", "record.token_rotate", iam, fmt.Sprintf("Rotated update token for %q", iam))
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"token":    rawToken,
		"hasToken": true,
	})
}

func (s *Server) clearRecordToken(w http.ResponseWriter, r *http.Request) {
	iam := strings.TrimSpace(r.PathValue("iam"))
	ctx := r.Context()

	rec, err := s.db.GetWhoRecord(ctx, iam)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "persisted record not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load record")
		return
	}
	if rec.IsAlias {
		writeAPIError(w, http.StatusBadRequest, "aliases do not support update tokens")
		return
	}

	if err := s.db.SetWhoTokenHash(ctx, iam, ""); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to clear token")
		return
	}
	if err := s.ReloadFromDB(ctx); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.recordAdminAudit(r, "record", "record.token_clear", iam, fmt.Sprintf("Cleared update token for %q", iam))
	writeAPIJSON(w, http.StatusOK, map[string]any{"hasToken": false})
}

func (s *Server) handleAPISyncRecord(w http.ResponseWriter, r *http.Request) {
	iam := strings.TrimSpace(r.PathValue("iam"))
	if iam == "" {
		writeAPIError(w, http.StatusBadRequest, "iam is required")
		return
	}

	var ip string
	if s.store != nil {
		ip, _ = s.store.Get(iam)
	}
	histID, err := s.TriggerManualSync(context.WithoutCancel(r.Context()), iam, "sync", getClientIP(r))
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	s.recordAdminAudit(r, "record", "record.sync", iam, fmt.Sprintf("Triggered manual sync for %q (%s)", iam, ip))
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"historyId": histID,
		"ip":        ip,
	})
}

func (s *Server) handleAPIRecordHistory(w http.ResponseWriter, r *http.Request) {
	iam := strings.TrimSpace(r.PathValue("iam"))
	pageNum, pageSize, cursor := parsePaginationParams(r)

	var members []string
	if aliasList, isAlias := s.aliasMembers(iam); isAlias {
		members = aliasList
	}

	page, err := s.db.QueryIPHistoryPage(r.Context(), iam, members, pageNum, pageSize, cursor)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to query record history")
		return
	}

	writeAPIJSON(w, http.StatusOK, IPHistoryPageDTO{
		Items:      toIPChangeDTOs(page.Items),
		Total:      page.Total,
		Page:       page.Page,
		PageSize:   page.PageSize,
		TotalPages: page.TotalPages,
		NextCursor: page.NextCursor,
	})
}

func (s *Server) handleAPIListSecrets(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.ListDDNSSecrets(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list secrets")
		return
	}
	items := make([]DDNSSecretDTO, 0, len(rows))
	for i := range rows {
		items = append(items, toSecretDTO(&rows[i]))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAPICreateSecret(w http.ResponseWriter, r *http.Request) {
	var req secretRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	sec, spec, err := buildSecretFromRequest(&req, nil, true)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	created, err := s.db.CreateDDNSSecret(ctx, sec)
	if errors.Is(err, storage.ErrConflict) {
		writeAPIError(w, http.StatusConflict, fmt.Sprintf("secret %q already exists", sec.Name))
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to create secret")
		return
	}

	s.recordAdminAudit(
		r,
		"secret",
		"secret.create",
		created.Name,
		fmt.Sprintf("Created %s secret %q", spec.Label, created.Name),
	)
	writeAPIJSON(w, http.StatusCreated, toSecretDTO(&created))
}

func (s *Server) handleAPIUpdateSecret(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req secretRequest
	if decErr := decodeJSONBody(w, r, &req); decErr != nil {
		writeAPIError(w, http.StatusBadRequest, decErr.Error())
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetDDNSSecret(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "secret not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load secret")
		return
	}

	sec, spec, err := buildSecretFromRequest(&req, &existing, false)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	sec.ID = id

	if updErr := s.db.UpdateDDNSSecret(ctx, sec); errors.Is(updErr, storage.ErrConflict) {
		writeAPIError(w, http.StatusConflict, fmt.Sprintf("secret %q already exists", sec.Name))
		return
	} else if errors.Is(updErr, storage.ErrProviderMismatch) {
		writeAPIError(w, http.StatusBadRequest, "secret provider cannot be changed")
		return
	} else if updErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to update secret")
		return
	}
	if relErr := s.ReloadFromDB(ctx); relErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	updated, err := s.db.GetDDNSSecret(ctx, id)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload secret")
		return
	}

	s.recordAdminAudit(
		r,
		"secret",
		"secret.update",
		updated.Name,
		fmt.Sprintf("Updated %s secret %q", spec.Label, updated.Name),
	)
	writeAPIJSON(w, http.StatusOK, toSecretDTO(&updated))
}

func (s *Server) handleAPIDeleteSecret(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetDDNSSecret(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "secret not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load secret")
		return
	}

	if delErr := s.db.DeleteDDNSSecret(ctx, id); errors.Is(delErr, storage.ErrSecretInUse) {
		writeAPIError(
			w,
			http.StatusConflict,
			fmt.Sprintf("secret %q is used by %d DDNS rule(s); reassign or delete those rules first", existing.Name, existing.UsageCount),
		)
		return
	} else if delErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to delete secret")
		return
	}

	s.recordAdminAudit(r, "secret", "secret.delete", existing.Name, fmt.Sprintf("Deleted secret %q", existing.Name))
	writeAPIJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAPIListDDNS(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := s.db.ListDDNSRecords(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list ddns rules")
		return
	}
	latest, err := s.db.LatestDeliveriesByTarget(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load delivery status")
		return
	}

	items := make([]DDNSDTO, 0, len(rows))
	for i := range rows {
		items = append(items, toDDNSDTO(&rows[i], latest))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAPICreateDDNS(w http.ResponseWriter, r *http.Request) {
	var req ddnsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	rec, spec, err := s.buildDDNSRecordFromRequest(ctx, &req, true)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	created, err := s.db.CreateDDNSRecord(ctx, rec)
	if errors.Is(err, storage.ErrNotFound) || errors.Is(err, storage.ErrProviderMismatch) {
		writeAPIError(w, http.StatusBadRequest, "referenced secret does not exist or does not match provider")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to create ddns rule")
		return
	}
	if reloadErr := s.ReloadFromDB(ctx); reloadErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.recordAdminAudit(
		r,
		"ddns",
		"ddns.create",
		created.Domain,
		fmt.Sprintf("Created %s DDNS rule %q for %q", spec.Label, created.Domain, created.IAM),
	)
	writeAPIJSON(w, http.StatusCreated, toDDNSDTO(&created, nil))
}

func (s *Server) handleAPIUpdateDDNS(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req ddnsRequest
	if decErr := decodeJSONBody(w, r, &req); decErr != nil {
		writeAPIError(w, http.StatusBadRequest, decErr.Error())
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetDDNSRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "ddns rule not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load ddns rule")
		return
	}

	rec, spec, err := s.buildDDNSRecordFromRequest(ctx, &req, existing.Enabled)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec.ID = id

	if updErr := s.db.UpdateDDNSRecord(ctx, rec); errors.Is(updErr, storage.ErrNotFound) || errors.Is(updErr, storage.ErrProviderMismatch) {
		writeAPIError(w, http.StatusBadRequest, "referenced secret does not exist or does not match provider")
		return
	} else if updErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to update ddns rule")
		return
	}
	if relErr := s.ReloadFromDB(ctx); relErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	updated, err := s.db.GetDDNSRecord(ctx, id)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload ddns rule")
		return
	}
	latest, _ := s.db.LatestDeliveriesByTarget(ctx)

	s.recordAdminAudit(
		r,
		"ddns",
		"ddns.update",
		updated.Domain,
		fmt.Sprintf("Updated %s DDNS rule %q for %q", spec.Label, updated.Domain, updated.IAM),
	)
	writeAPIJSON(w, http.StatusOK, toDDNSDTO(&updated, latest))
}

func (s *Server) handleAPIDeleteDDNS(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetDDNSRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "ddns rule not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load ddns rule")
		return
	}

	if err := s.db.DeleteDDNSRecord(ctx, id); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to delete ddns rule")
		return
	}
	if err := s.ReloadFromDB(ctx); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.recordAdminAudit(r, "ddns", "ddns.delete", existing.Domain, fmt.Sprintf("Deleted %s DDNS rule %q", ddnsProviderLabel(existing.Provider), existing.Domain))
	writeAPIJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAPITestDDNS(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req testTriggerRequest
	if decErr := decodeOptionalJSONBody(w, r, &req); decErr != nil {
		writeAPIError(w, http.StatusBadRequest, decErr.Error())
		return
	}

	ctx := r.Context()
	row, err := s.db.GetDDNSRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "ddns rule not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load ddns rule")
		return
	}

	ip, err := s.resolveTestIP(row.IAM, req.IP)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	disp := s.currentDDNS()
	if disp == nil {
		_ = s.ReloadFromDB(ctx)
		disp = s.currentDDNS()
	}
	res, runErr := disp.RunSingle(id, 0, ip)
	if runErr != nil && res.Status == "" {
		res.Status = "error"
		res.Error = runErr.Error()
	}

	s.recordAdminAudit(
		r,
		"ddns",
		"ddns.test",
		row.Domain,
		fmt.Sprintf("Tested %s DDNS rule %q with IP %s (%s)", ddnsProviderLabel(row.Provider), row.Domain, ip, res.Status),
	)
	writeAPIJSON(w, http.StatusOK, ddnsResultToTestDTO(&res, ip))
}

func ddnsResultToTestDTO(res *ddns.Result, ip string) DeliveryTestResultDTO {
	return DeliveryTestResultDTO{
		Kind:       "ddns",
		TargetID:   res.EntryID,
		IAM:        res.IAM,
		Target:     res.Domain,
		IP:         ip,
		Status:     res.Status,
		HTTPStatus: res.HTTPStatus,
		DurationMs: res.DurationMs,
		Error:      res.Error,
	}
}

func (s *Server) handleAPIListWebhooks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := s.db.ListWebhookRecords(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list webhooks")
		return
	}
	latest, err := s.db.LatestDeliveriesByTarget(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load delivery status")
		return
	}

	items := make([]WebhookDTO, 0, len(rows))
	for i := range rows {
		items = append(items, toWebhookDTO(&rows[i], latest))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAPICreateWebhook(w http.ResponseWriter, r *http.Request) {
	var req webhookRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	rec, err := buildWebhookRecordFromRequest(&req, true, nil)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	created, err := s.db.CreateWebhookRecord(ctx, rec)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to create webhook")
		return
	}
	if reloadErr := s.ReloadFromDB(ctx); reloadErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.recordAdminAudit(
		r,
		"webhook",
		"webhook.create",
		created.URL,
		fmt.Sprintf("Created webhook %s %q for %q", created.Method, created.URL, created.IAM),
	)
	writeAPIJSON(w, http.StatusCreated, toWebhookDTO(&created, nil))
}

func (s *Server) handleAPIUpdateWebhook(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req webhookRequest
	if decErr := decodeJSONBody(w, r, &req); decErr != nil {
		writeAPIError(w, http.StatusBadRequest, decErr.Error())
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetWebhookRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "webhook not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load webhook")
		return
	}

	rec, err := buildWebhookRecordFromRequest(&req, existing.Enabled, existing.Headers)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec.ID = id

	if updErr := s.db.UpdateWebhookRecord(ctx, rec); updErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to update webhook")
		return
	}
	if relErr := s.ReloadFromDB(ctx); relErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	updated, err := s.db.GetWebhookRecord(ctx, id)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload webhook")
		return
	}
	latest, _ := s.db.LatestDeliveriesByTarget(ctx)

	s.recordAdminAudit(
		r,
		"webhook",
		"webhook.update",
		updated.URL,
		fmt.Sprintf("Updated webhook %s %q for %q", updated.Method, updated.URL, updated.IAM),
	)
	writeAPIJSON(w, http.StatusOK, toWebhookDTO(&updated, latest))
}

func (s *Server) handleAPIDeleteWebhook(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetWebhookRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "webhook not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load webhook")
		return
	}

	if err := s.db.DeleteWebhookRecord(ctx, id); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to delete webhook")
		return
	}
	if err := s.ReloadFromDB(ctx); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.recordAdminAudit(r, "webhook", "webhook.delete", existing.URL, fmt.Sprintf("Deleted webhook %q", existing.URL))
	writeAPIJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAPITestWebhook(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req testTriggerRequest
	if decErr := decodeOptionalJSONBody(w, r, &req); decErr != nil {
		writeAPIError(w, http.StatusBadRequest, decErr.Error())
		return
	}

	ctx := r.Context()
	row, err := s.db.GetWebhookRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "webhook not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load webhook")
		return
	}

	ip, err := s.resolveTestIP(row.IAM, req.IP)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	disp := s.currentWebhook()
	if disp == nil {
		_ = s.ReloadFromDB(ctx)
		disp = s.currentWebhook()
	}
	res, runErr := disp.SendSingle(id, 0, row.IAM, ip)
	if runErr != nil && res.Status == "" {
		res.Status = "error"
		res.Error = runErr.Error()
	}

	s.recordAdminAudit(
		r,
		"webhook",
		"webhook.test",
		row.URL,
		fmt.Sprintf("Tested webhook %q with IP %s (%s)", row.URL, ip, res.Status),
	)
	writeAPIJSON(w, http.StatusOK, webhookResultToTestDTO(&res, ip))
}

func webhookResultToTestDTO(res *webhook.Result, ip string) DeliveryTestResultDTO {
	return DeliveryTestResultDTO{
		Kind:       "webhook",
		TargetID:   res.EntryID,
		IAM:        res.IAM,
		Target:     res.URL,
		IP:         ip,
		Status:     res.Status,
		HTTPStatus: res.HTTPStatus,
		DurationMs: res.DurationMs,
		Error:      res.Error,
	}
}

func (s *Server) handleAPIListTouch(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := s.db.ListTouchRecords(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list touch files")
		return
	}
	latest, err := s.db.LatestDeliveriesByTarget(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load delivery status")
		return
	}

	items := make([]TouchDTO, 0, len(rows))
	for i := range rows {
		items = append(items, s.toTouchDTO(&rows[i], latest))
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAPICreateTouch(w http.ResponseWriter, r *http.Request) {
	var req touchRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	rec, err := buildTouchRecordFromRequest(&req, true)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	created, err := s.db.CreateTouchRecord(ctx, rec)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to create touch file")
		return
	}
	if reloadErr := s.ReloadFromDB(ctx); reloadErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}
	if created.Enabled {
		_ = s.WriteTouchSingle(TouchEntry{ //nolint:contextcheck // WriteTouchSingle persists delivery_logs on background context.
			ID:       created.ID,
			IAM:      created.IAM,
			Path:     created.Path,
			Disabled: false,
		}, 0)
	}
	latest, _ := s.db.LatestDeliveriesByTarget(ctx)

	s.recordAdminAudit(
		r,
		"touch",
		"touch.create",
		created.Path,
		fmt.Sprintf("Created touch file %q for %q", created.Path, created.IAM),
	)
	writeAPIJSON(w, http.StatusCreated, s.toTouchDTO(&created, latest))
}

func (s *Server) handleAPIUpdateTouch(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	var req touchRequest
	if decErr := decodeJSONBody(w, r, &req); decErr != nil {
		writeAPIError(w, http.StatusBadRequest, decErr.Error())
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetTouchRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "touch file not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load touch file")
		return
	}

	rec, err := buildTouchRecordFromRequest(&req, existing.Enabled)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec.ID = id

	if updErr := s.db.UpdateTouchRecord(ctx, rec); updErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to update touch file")
		return
	}
	if relErr := s.ReloadFromDB(ctx); relErr != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}
	if rec.Enabled {
		_ = s.WriteTouchSingle(TouchEntry{ //nolint:contextcheck // WriteTouchSingle persists delivery_logs on background context.
			ID:       rec.ID,
			IAM:      rec.IAM,
			Path:     rec.Path,
			Disabled: false,
		}, 0)
	}

	updated, err := s.db.GetTouchRecord(ctx, id)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload touch file")
		return
	}
	latest, _ := s.db.LatestDeliveriesByTarget(ctx)

	s.recordAdminAudit(
		r,
		"touch",
		"touch.update",
		updated.Path,
		fmt.Sprintf("Updated touch file %q for %q", updated.Path, updated.IAM),
	)
	writeAPIJSON(w, http.StatusOK, s.toTouchDTO(&updated, latest))
}

func (s *Server) handleAPIDeleteTouch(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	existing, err := s.db.GetTouchRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "touch file not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load touch file")
		return
	}

	if err := s.db.DeleteTouchRecord(ctx, id); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to delete touch file")
		return
	}
	if err := s.ReloadFromDB(ctx); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to reload runtime snapshot")
		return
	}

	s.recordAdminAudit(r, "touch", "touch.delete", existing.Path, fmt.Sprintf("Deleted touch file %q", existing.Path))
	writeAPIJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleAPIWriteTouch(w http.ResponseWriter, r *http.Request) {
	id, err := parsePathID(r, "id")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	row, err := s.db.GetTouchRecord(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "touch file not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load touch file")
		return
	}

	start := time.Now()
	writeErr := s.WriteTouchSingle(TouchEntry{ //nolint:contextcheck // WriteTouchSingle persists delivery_logs on background context.
		ID:       row.ID,
		IAM:      row.IAM,
		Path:     row.Path,
		Disabled: !row.Enabled,
	}, 0)
	durationMs := time.Since(start).Milliseconds()

	status := "ok"
	errMsg := ""
	if writeErr != nil {
		status = "error"
		errMsg = writeErr.Error()
	}
	preview := s.buildTouchRecord(row.IAM)

	s.recordAdminAudit(
		r,
		"touch",
		"touch.write",
		row.Path,
		fmt.Sprintf("Wrote touch file %q for %q (%s)", row.Path, row.IAM, status),
	)
	writeAPIJSON(w, http.StatusOK, DeliveryTestResultDTO{
		Kind:       "touch",
		TargetID:   row.ID,
		IAM:        row.IAM,
		Target:     row.Path,
		Status:     status,
		DurationMs: durationMs,
		Error:      errMsg,
		Preview:    &preview,
	})
}

func (s *Server) handleAPIAccessLogs(w http.ResponseWriter, r *http.Request) {
	filter := parseAccessLogFilter(r)
	page, err := s.db.QueryAccessLogs(r.Context(), filter)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to query access logs")
		return
	}

	items := make([]AccessLogDTO, 0, len(page.Items))
	for i := range page.Items {
		e := &page.Items[i]
		items = append(items, AccessLogDTO{
			ID:         e.ID,
			Kind:       e.Kind,
			Method:     e.Method,
			Path:       e.Path,
			IAM:        e.IAM,
			ClientIP:   e.ClientIP,
			ResultIP:   e.ResultIP,
			StatusCode: e.StatusCode,
			Changed:    e.Changed,
			DurationUs: e.DurationUs,
			UserAgent:  e.UserAgent,
			CreatedAt:  e.CreatedAt,
		})
	}

	writeAPIJSON(w, http.StatusOK, AccessLogPageDTO{
		Items:      items,
		Total:      page.Total,
		Page:       page.Page,
		PageSize:   page.PageSize,
		TotalPages: page.TotalPages,
		NextCursor: page.NextCursor,
		Histogram:  toHistogramDTOs(page.Histogram),
		Top:        page.Top,
		Facets:     page.Facets,
	})
}

func parseAccessLogFilter(r *http.Request) storage.AccessLogFilter {
	q := r.URL.Query()
	page, pageSize, cursor := parsePaginationParams(r)
	buckets, _ := strconv.Atoi(q.Get("buckets"))
	fromMs, toMs := parseTimeWindow(q)
	changed, changedOnly := parseChangedFilter(q)

	ips := parseCSVOrRepeat(q, "ip")
	clientIPs := parseCSVOrRepeat(q, "clientIp", "client_ip")
	var clientIP string
	if len(clientIPs) == 1 {
		clientIP = clientIPs[0]
	} else if len(clientIPs) > 1 {
		ips = append(ips, clientIPs...)
	}

	return storage.AccessLogFilter{
		FromMs:        fromMs,
		ToMs:          toMs,
		ClientIP:      clientIP,
		Query:         strings.TrimSpace(coalesceStr(q.Get("q"), q.Get("query"))),
		ChangedOnly:   changedOnly,
		ErrorsOnly:    parseBoolParam(coalesceStr(q.Get("errors"), q.Get("errorsOnly"))),
		Cursor:        cursor,
		Buckets:       buckets,
		Endpoints:     parseCSVOrRepeat(q, "endpoint", "kind"),
		IAMs:          parseCSVOrRepeat(q, "iam"),
		Methods:       parseCSVOrRepeat(q, "method"),
		Statuses:      parseCSVOrRepeat(q, "status"),
		IPs:           ips,
		UserAgents:    parseRepeatValues(q, "userAgent", "user_agent", "user-agent", "ua"),
		Changed:       changed,
		Page:          page,
		PageSize:      pageSize,
		View:          strings.ToLower(strings.TrimSpace(q.Get("view"))),
		IncludeFacets: parseBoolParam(q.Get("facets")),
	}
}

func rangeParamToFromMs(raw string) int64 {
	nowMs := time.Now().UnixMilli()
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1h":
		return nowMs - time.Hour.Milliseconds()
	case "24h":
		return nowMs - 24*time.Hour.Milliseconds()
	case "7d":
		return nowMs - 7*24*time.Hour.Milliseconds()
	case "30d":
		return nowMs - 30*24*time.Hour.Milliseconds()
	default:
		return 0
	}
}

func (s *Server) handleAPIIPHistory(w http.ResponseWriter, r *http.Request) {
	filter := parseIPHistoryFilter(r)
	filter.IAMs = s.expandIAMAliases(filter.IAMs)

	page, err := s.db.QueryIPHistoryPageFiltered(r.Context(), filter)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to query ip history")
		return
	}

	writeAPIJSON(w, http.StatusOK, IPHistoryPageDTO{
		Items:      toIPChangeDTOs(page.Items),
		Total:      page.Total,
		Page:       page.Page,
		PageSize:   page.PageSize,
		TotalPages: page.TotalPages,
		NextCursor: page.NextCursor,
		Top:        page.Top,
		Facets:     page.Facets,
	})
}

func parseIPHistoryFilter(r *http.Request) storage.IPHistoryFilter {
	q := r.URL.Query()
	page, pageSize, cursor := parsePaginationParams(r)
	fromMs, toMs := parseTimeWindow(q)

	return storage.IPHistoryFilter{
		FromMs:        fromMs,
		ToMs:          toMs,
		IAMs:          parseCSVOrRepeat(q, "iam"),
		Sources:       parseCSVOrRepeat(q, "source"),
		IPs:           parseCSVOrRepeat(q, "ip"),
		Deliveries:    parseCSVOrRepeat(q, "delivery"),
		Query:         strings.TrimSpace(coalesceStr(q.Get("q"), q.Get("query"))),
		Page:          page,
		PageSize:      pageSize,
		Cursor:        cursor,
		View:          strings.ToLower(strings.TrimSpace(q.Get("view"))),
		IncludeFacets: parseBoolParam(q.Get("facets")),
	}
}

func (s *Server) expandIAMAliases(iams []string) []string {
	if len(iams) == 0 {
		return nil
	}
	out := make([]string, 0, len(iams))
	seen := make(map[string]bool, len(iams))
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, iam := range iams {
		add(iam)
		if members, isAlias := s.aliasMembers(iam); isAlias {
			for _, m := range members {
				add(m)
			}
		}
	}
	return out
}

func (s *Server) handleAPIDeliveryLogs(w http.ResponseWriter, r *http.Request) {
	filter := parseDeliveryLogFilter(r)
	page, err := s.db.QueryDeliveryLogsPage(r.Context(), filter)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to query delivery logs")
		return
	}

	writeAPIJSON(w, http.StatusOK, DeliveryLogPageDTO{
		Items:      toDeliveryDTOs(page.Items),
		Total:      page.Total,
		Page:       page.Page,
		PageSize:   page.PageSize,
		TotalPages: page.TotalPages,
		NextCursor: page.NextCursor,
		Top:        page.Top,
		Facets:     page.Facets,
	})
}

func parseDeliveryLogFilter(r *http.Request) storage.DeliveryLogFilter {
	q := r.URL.Query()
	page, pageSize, cursor := parsePaginationParams(r)
	fromMs, toMs := parseTimeWindow(q)

	return storage.DeliveryLogFilter{
		FromMs:        fromMs,
		ToMs:          toMs,
		IAMs:          parseCSVOrRepeat(q, "iam"),
		Kinds:         parseCSVOrRepeat(q, "kind"),
		Statuses:      parseCSVOrRepeat(q, "status"),
		Targets:       parseCSVOrRepeat(q, "target"),
		Triggers:      parseCSVOrRepeat(q, "trigger"),
		Query:         strings.TrimSpace(coalesceStr(q.Get("q"), q.Get("query"))),
		Page:          page,
		PageSize:      pageSize,
		Cursor:        cursor,
		View:          strings.ToLower(strings.TrimSpace(q.Get("view"))),
		IncludeFacets: parseBoolParam(q.Get("facets")),
	}
}

func (s *Server) handleAPIAuditLogs(w http.ResponseWriter, r *http.Request) {
	filter := parseAuditLogFilter(r)
	page, err := s.db.QueryAuditLogsPage(r.Context(), filter)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to query audit logs")
		return
	}

	items := make([]AuditLogDTO, 0, len(page.Items))
	for i := range page.Items {
		e := &page.Items[i]
		items = append(items, AuditLogDTO{
			ID:         e.ID,
			ActorSub:   e.ActorSub,
			ActorEmail: e.ActorEmail,
			Category:   e.Category,
			Action:     e.Action,
			Target:     e.Target,
			Summary:    e.Summary,
			IP:         e.IP,
			UserAgent:  e.UserAgent,
			CreatedAt:  e.CreatedAt,
		})
	}

	writeAPIJSON(w, http.StatusOK, AuditLogPageDTO{
		Items:      items,
		Total:      page.Total,
		Page:       page.Page,
		PageSize:   page.PageSize,
		TotalPages: page.TotalPages,
		NextCursor: page.NextCursor,
		Top:        page.Top,
		Facets:     page.Facets,
	})
}

func parseAuditLogFilter(r *http.Request) storage.AuditLogFilter {
	q := r.URL.Query()
	page, pageSize, cursor := parsePaginationParams(r)
	fromMs, toMs := parseTimeWindow(q)

	return storage.AuditLogFilter{
		FromMs:        fromMs,
		ToMs:          toMs,
		Categories:    parseCSVOrRepeat(q, "category"),
		Actions:       parseCSVOrRepeat(q, "action"),
		Actors:        parseCSVOrRepeat(q, "actor"),
		Targets:       parseCSVOrRepeat(q, "target"),
		IPs:           parseCSVOrRepeat(q, "ip"),
		Query:         strings.TrimSpace(coalesceStr(q.Get("q"), q.Get("query"))),
		Page:          page,
		PageSize:      pageSize,
		Cursor:        cursor,
		View:          strings.ToLower(strings.TrimSpace(q.Get("view"))),
		IncludeFacets: parseBoolParam(q.Get("facets")),
	}
}

func (s *Server) handleAPIGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.db.GetSettings(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load settings")
		return
	}
	dbSize, _ := s.db.DBSize()

	writeAPIJSON(w, http.StatusOK, SettingsDTO{
		AccessLogRetentionDays: settings.AccessLogRetentionDays,
		AuditLogRetentionDays:  settings.AuditLogRetentionDays,
		IPHistoryRetentionDays: settings.IPHistoryRetentionDays,
		DBSizeBytes:            dbSize,
	})
}

func (s *Server) handleAPIUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req settingsRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	cur, err := s.db.GetSettings(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load current settings")
		return
	}

	next := storage.Settings{
		AccessLogRetentionDays: coalesceIntPtr(req.AccessDays, req.AccessDaysSnake, cur.AccessLogRetentionDays),
		AuditLogRetentionDays:  coalesceIntPtr(req.AuditDays, req.AuditDaysSnake, cur.AuditLogRetentionDays),
		IPHistoryRetentionDays: coalesceIntPtr(req.HistoryDays, req.HistoryDaysSnake, cur.IPHistoryRetentionDays),
	}
	if next.AccessLogRetentionDays < 0 || next.AuditLogRetentionDays < 0 || next.IPHistoryRetentionDays < 0 {
		writeAPIError(w, http.StatusBadRequest, "retention days must be >= 0")
		return
	}

	if err := s.db.UpdateSettings(ctx, next); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to save settings")
		return
	}
	dbSize, _ := s.db.DBSize()

	s.recordAdminAudit(
		r,
		"settings",
		"settings.update",
		"retention",
		fmt.Sprintf(
			"Updated log retention (access=%dd, audit=%dd, history=%dd)",
			next.AccessLogRetentionDays,
			next.AuditLogRetentionDays,
			next.IPHistoryRetentionDays,
		),
	)
	writeAPIJSON(w, http.StatusOK, SettingsDTO{
		AccessLogRetentionDays: next.AccessLogRetentionDays,
		AuditLogRetentionDays:  next.AuditLogRetentionDays,
		IPHistoryRetentionDays: next.IPHistoryRetentionDays,
		DBSizeBytes:            dbSize,
	})
}

func (s *Server) handleAPIPruneLogs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	settings, err := s.db.GetSettings(ctx)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to load settings")
		return
	}

	res, err := s.db.PruneLogs(ctx, settings)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to prune logs")
		return
	}
	sessionsDeleted, _ := s.db.PruneExpiredSessions(ctx)
	dbSize, _ := s.db.DBSize()

	s.recordAdminAudit(
		r,
		"settings",
		"settings.prune",
		"logs",
		fmt.Sprintf(
			"Pruned logs (access=%d, audit=%d, history=%d)",
			res.AccessDeleted,
			res.AuditDeleted,
			res.HistoryDeleted,
		),
	)
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"accessDeleted":   res.AccessDeleted,
		"auditDeleted":    res.AuditDeleted,
		"historyDeleted":  res.HistoryDeleted,
		"sessionsDeleted": sessionsDeleted,
		"dbSizeBytes":     dbSize,
	})
}

func (s *Server) handleAPIListSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.db.ListSessions(r.Context())
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to list sessions")
		return
	}

	actor, _ := auth.ActorFromContext(r.Context())
	items := make([]SessionDTO, 0, len(sessions))
	for i := range sessions {
		sess := &sessions[i]
		prefix := sess.TokenHash
		if len(prefix) > sessionPrefixShow {
			prefix = prefix[:sessionPrefixShow]
		}
		items = append(items, SessionDTO{
			IDPrefix:   prefix,
			Current:    actor.SessionHash != "" && sess.TokenHash == actor.SessionHash,
			Sub:        sess.Sub,
			Email:      sess.Email,
			Name:       sess.Name,
			IP:         sess.IP,
			UserAgent:  sess.UserAgent,
			CreatedAt:  sess.CreatedAt,
			LastSeenAt: sess.LastSeenAt,
			ExpiresAt:  sess.ExpiresAt,
		})
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (s *Server) handleAPIDeleteSession(w http.ResponseWriter, r *http.Request) {
	prefix := strings.ToLower(strings.TrimSpace(r.PathValue("prefix")))
	if !isValidSessionHexPrefix(prefix) {
		writeAPIError(w, http.StatusBadRequest, "session prefix must be at least 8 hexadecimal characters")
		return
	}

	err := s.db.DeleteSessionByPrefix(r.Context(), prefix)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to revoke session")
		return
	}

	s.recordAdminAudit(r, "auth", "session.revoke", prefix, "Revoked session "+prefix)
	writeAPIJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func isValidSessionHexPrefix(prefix string) bool {
	if len(prefix) < minSessionPrefixLen || len(prefix) > 64 {
		return false
	}
	for i := range len(prefix) {
		ch := prefix[i]
		isDigit := ch >= '0' && ch <= '9'
		isHexLower := ch >= 'a' && ch <= 'f'
		if !isDigit && !isHexLower {
			return false
		}
	}
	return true
}

func (s *Server) handleAPIBackupExport(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get(auth.CSRFHeader) != "1" {
		writeAPIError(w, http.StatusForbidden, "missing or invalid CSRF header")
		return
	}

	q := r.URL.Query()
	includeSecrets := parseBoolParam(coalesceStr(q.Get("include_secrets"), q.Get("includeSecrets")))

	payload, err := s.db.ExportBackup(r.Context(), includeSecrets)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to export backup")
		return
	}

	if includeSecrets {
		s.recordAdminAudit(r, "settings", "backup.export", "secrets", "Exported configuration backup including secrets")
	}

	w.Header().Set("Content-Disposition", `attachment; filename="who-backup.json"`)
	writeAPIJSON(w, http.StatusOK, payload)
}

func (s *Server) handleAPIBackupImport(w http.ResponseWriter, r *http.Request) {
	var req backupImportRequest
	if err := decodeJSONBody(w, r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	mode := strings.ToLower(strings.TrimSpace(coalesceStr(req.Mode, r.URL.Query().Get("mode"))))
	if mode == "" {
		mode = "merge"
	}
	if mode != "merge" && mode != "replace" {
		writeAPIError(w, http.StatusBadRequest, "mode must be \"merge\" or \"replace\"")
		return
	}

	payload := storage.BackupPayload{
		Who:      req.Who,
		Secrets:  req.Secrets,
		DDNS:     req.DDNS,
		Webhooks: req.Webhooks,
		Touch:    req.Touch,
	}
	if req.Backup != nil {
		payload = *req.Backup
	}

	ctx := r.Context()
	normalized, err := s.validateAndNormalizeBackup(ctx, &payload, mode)
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := s.applyBackupImport(ctx, &normalized, mode, getClientIP(r)); err != nil {
		writeAPIError(w, http.StatusInternalServerError, "failed to import backup")
		return
	}

	s.recordAdminAudit(
		r,
		"settings",
		"backup.import",
		mode,
		fmt.Sprintf(
			"Imported backup (%s: %d records, %d secrets, %d ddns, %d webhooks, %d touch)",
			mode,
			len(normalized.Who),
			len(normalized.Secrets),
			len(normalized.DDNS),
			len(normalized.Webhooks),
			len(normalized.Touch),
		),
	)
	writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"mode":         mode,
		"whoCount":     len(normalized.Who),
		"secretCount":  len(normalized.Secrets),
		"ddnsCount":    len(normalized.DDNS),
		"webhookCount": len(normalized.Webhooks),
		"touchCount":   len(normalized.Touch),
	})
}

type importedIPDiff struct {
	iam   string
	oldIP string
	newIP string
	ts    int64
}

func (s *Server) applyBackupImport(
	ctx context.Context,
	payload *storage.BackupPayload,
	mode, clientIP string,
) error {
	s.configMu.Lock()
	var prevSnap map[string]StoreSnapshot
	if s.store != nil {
		prevSnap = s.store.Snapshot()
	}

	if impErr := s.db.ImportBackup(ctx, *payload, mode); impErr != nil {
		s.configMu.Unlock()
		return impErr
	}
	afterWho, err := s.db.ListWhoRecords(ctx)
	if err != nil {
		s.configMu.Unlock()
		return err
	}

	diffs := s.syncStoreAfterImportLocked(afterWho, payload.Who, prevSnap, mode)
	s.configMu.Unlock()

	for _, diff := range diffs {
		_ = s.recordAdminIPChange(ctx, diff.iam, diff.oldIP, diff.newIP, "import", clientIP, diff.ts)
	}
	if err := s.ReloadFromDB(ctx); err != nil {
		return err
	}
	s.writeAllTouchFiles()
	return nil
}

func (s *Server) syncStoreAfterImportLocked(
	afterWho []storage.WhoRecord,
	imported []storage.BackupWhoEntry,
	prevSnap map[string]StoreSnapshot,
	mode string,
) []importedIPDiff {
	if s.store == nil {
		return nil
	}
	if mode == "replace" {
		for name := range prevSnap {
			s.store.Delete(name)
		}
	}

	afterByIAM := make(map[string]storage.WhoRecord, len(afterWho))
	for i := range afterWho {
		rec := afterWho[i]
		afterByIAM[rec.IAM] = rec
		if rec.IsAlias || rec.IP == "" {
			s.store.Delete(rec.IAM)
			continue
		}
		s.store.Load(rec.IAM, rec.IP, rec.LastUpdate)
	}

	return collectImportedIPDiffs(afterByIAM, imported, prevSnap)
}

func collectImportedIPDiffs(
	afterByIAM map[string]storage.WhoRecord,
	imported []storage.BackupWhoEntry,
	prevSnap map[string]StoreSnapshot,
) []importedIPDiff {
	seen := make(map[string]struct{}, len(imported))
	var diffs []importedIPDiff
	now := time.Now().Unix()
	for _, entry := range imported {
		if entry.IAM == "" {
			continue
		}
		if _, dup := seen[entry.IAM]; dup {
			continue
		}
		seen[entry.IAM] = struct{}{}

		stored, ok := afterByIAM[entry.IAM]
		if !ok || stored.IsAlias || stored.IP == "" || stored.IP == prevSnap[entry.IAM].IP {
			continue
		}
		ts := stored.LastUpdate
		if ts <= 0 {
			ts = now
		}
		diffs = append(diffs, importedIPDiff{
			iam:   entry.IAM,
			oldIP: prevSnap[entry.IAM].IP,
			newIP: stored.IP,
			ts:    ts,
		})
	}
	return diffs
}

func (s *Server) validateRecordMutation(
	ctx context.Context,
	iam string,
	req *recordRequest,
) (isAlias bool, cleanAlias []string, normIP string, err error) {
	isAlias = req.effectiveIsAlias()
	rawIP := strings.TrimSpace(req.IP)

	if !isAlias {
		if rawIP == "" {
			return false, nil, "", nil
		}
		parsed := net.ParseIP(rawIP)
		if parsed == nil {
			return false, nil, "", errors.New("ip must be a valid IPv4 or IPv6 address")
		}
		return false, nil, parsed.String(), nil
	}

	if rawIP != "" {
		return false, nil, "", errors.New("alias record cannot specify an ip")
	}

	cleanAlias, err = sanitizeAliasMembers(iam, req.Alias)
	if err != nil {
		return false, nil, "", err
	}

	existingWho, err := s.db.ListWhoRecords(ctx)
	if err != nil {
		return false, nil, "", errors.New("failed to inspect existing aliases")
	}

	aliasSet := make(map[string]bool)
	for i := range existingWho {
		row := &existingWho[i]
		if row.IAM == iam {
			continue
		}
		if row.IsAlias {
			aliasSet[row.IAM] = true
			for _, member := range row.Alias {
				if member == iam {
					return false, nil, "", fmt.Errorf("record %q is referenced by alias %q and cannot become an alias", iam, row.IAM)
				}
			}
		}
	}
	for _, member := range cleanAlias {
		if aliasSet[member] {
			return false, nil, "", fmt.Errorf("alias member %q cannot be another alias", member)
		}
	}
	return true, cleanAlias, "", nil
}

func sanitizeAliasMembers(selfIAM string, rawMembers []string) ([]string, error) {
	seen := make(map[string]bool, len(rawMembers))
	clean := make([]string, 0, len(rawMembers))
	for _, raw := range rawMembers {
		m := strings.TrimSpace(raw)
		if err := validateIAMName(m); err != nil {
			return nil, fmt.Errorf("invalid alias member: %w", err)
		}
		if m == selfIAM {
			return nil, errors.New("alias cannot reference itself")
		}
		if !seen[m] {
			seen[m] = true
			clean = append(clean, m)
		}
	}
	if len(clean) == 0 {
		return nil, errors.New("alias must include at least one member")
	}
	return clean, nil
}

func validateIAMName(iam string) error {
	if iam == "" {
		return errors.New("iam is required")
	}
	if len(iam) > maxIAMNameLen {
		return errors.New("iam exceeds maximum length")
	}
	if strings.ContainsAny(iam, " \t\r\n/?#") {
		return errors.New("iam contains invalid URL characters")
	}
	return nil
}

func validateSecretName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", errors.New("secret name is required")
	}
	if len(name) > maxSecretNameLen {
		return "", errors.New("secret name exceeds maximum length")
	}
	for i := range len(name) {
		if name[i] < 0x20 || name[i] == 0x7f {
			return "", errors.New("secret name contains control characters")
		}
	}
	return name, nil
}

func buildSecretFromRequest(
	req *secretRequest,
	existing *storage.DDNSSecret,
	isCreate bool,
) (sec storage.DDNSSecret, spec ddns.ProviderSpec, err error) {
	name, err := validateSecretName(req.Name)
	if err != nil {
		return storage.DDNSSecret{}, ddns.ProviderSpec{}, err
	}

	rawProv := strings.ToLower(strings.TrimSpace(req.Provider))
	if rawProv == "" {
		if existing != nil {
			rawProv = existing.Provider
		} else {
			rawProv = "route53"
		}
	}
	if existing != nil && rawProv != existing.Provider {
		return storage.DDNSSecret{}, ddns.ProviderSpec{}, errors.New("secret provider cannot be changed")
	}

	var ok bool
	spec, ok = ddns.LookupProviderSpec(rawProv)
	if !ok {
		return storage.DDNSSecret{}, ddns.ProviderSpec{}, fmt.Errorf("unsupported ddns provider %q", rawProv)
	}

	var existingCreds map[string]string
	if existing != nil {
		existingCreds = existing.Credentials
	}
	creds, err := validateSecretCredentials(&spec, req.Credentials, existingCreds, isCreate)
	if err != nil {
		return storage.DDNSSecret{}, ddns.ProviderSpec{}, err
	}

	return storage.DDNSSecret{
		Name:        name,
		Provider:    spec.ID,
		Credentials: creds,
	}, spec, nil
}

func validateSecretCredentials(
	spec *ddns.ProviderSpec,
	raw, existing map[string]string,
	isCreate bool,
) (map[string]string, error) {
	allowed := make(map[string]ddns.CredentialFieldSpec, len(spec.CredentialFields))
	for _, f := range spec.CredentialFields {
		allowed[f.Key] = f
	}
	for k := range raw {
		if _, ok := allowed[k]; !ok {
			return nil, fmt.Errorf("unknown %s credential field %q", spec.ID, k)
		}
	}

	out := make(map[string]string, len(spec.CredentialFields))
	for _, f := range spec.CredentialFields {
		val, err := resolveSecretFieldValue(&f, raw[f.Key], existing[f.Key], isCreate)
		if err != nil {
			return nil, err
		}
		out[f.Key] = val
	}
	return out, nil
}

func resolveSecretFieldValue(
	field *ddns.CredentialFieldSpec,
	rawVal, existingVal string,
	isCreate bool,
) (string, error) {
	val := rawVal
	if !field.Secret {
		val = strings.TrimSpace(val)
	}
	switch {
	case isCreate:
		if val == storage.SecretMask {
			return "", fmt.Errorf("credential %q cannot be masked on create", field.Key)
		}
	case field.Secret && (val == "" || val == storage.SecretMask):
		val = existingVal
	case val == storage.SecretMask:
		return "", fmt.Errorf("credential %q cannot be masked", field.Key)
	}
	if field.Required && strings.TrimSpace(val) == "" {
		return "", fmt.Errorf("credential %q is required", field.Key)
	}
	return val, nil
}

func ddnsProviderLabel(provider string) string {
	if spec, ok := ddns.LookupProviderSpec(provider); ok {
		return spec.Label
	}
	if provider == "" {
		return "DDNS"
	}
	return provider
}

func (s *Server) resolveRequestSecretID(ctx context.Context, req *ddnsRequest, wantProvider string) (int64, error) {
	secretID := req.SecretID
	if secretID <= 0 {
		secretID = req.SecretIDSnake
	}
	if secretID <= 0 {
		return 0, errors.New("secretId is required")
	}
	sec, err := s.db.GetDDNSSecret(ctx, secretID)
	if errors.Is(err, storage.ErrNotFound) {
		return 0, errors.New("referenced secret not found")
	}
	if err != nil {
		return 0, errors.New("failed to inspect referenced secret")
	}
	if sec.Provider != wantProvider {
		return 0, fmt.Errorf("secret %q is for provider %q, want %q", sec.Name, sec.Provider, wantProvider)
	}
	return secretID, nil
}

func (s *Server) buildDDNSRecordFromRequest(
	ctx context.Context,
	req *ddnsRequest,
	defaultEnabled bool,
) (rec storage.DDNSRecord, spec ddns.ProviderSpec, err error) {
	iam := strings.TrimSpace(req.IAM)
	if valErr := validateIAMName(iam); valErr != nil {
		return storage.DDNSRecord{}, ddns.ProviderSpec{}, valErr
	}

	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		provider = "route53"
	}
	var ok bool
	spec, ok = ddns.LookupProviderSpec(provider)
	if !ok {
		return storage.DDNSRecord{}, ddns.ProviderSpec{}, fmt.Errorf("unsupported ddns provider %q", provider)
	}

	secretID, err := s.resolveRequestSecretID(ctx, req, spec.ID)
	if err != nil {
		return storage.DDNSRecord{}, ddns.ProviderSpec{}, err
	}

	domain := strings.TrimSpace(req.Domain)
	if domain == "" {
		return storage.DDNSRecord{}, ddns.ProviderSpec{}, errors.New("domain is required")
	}

	ipVersion := strings.ToLower(strings.TrimSpace(coalesceStr(req.IPVersion, req.IPVersionSnake)))
	if ipVersion != "" && ipVersion != "ipv4" && ipVersion != "ipv6" {
		return storage.DDNSRecord{}, ddns.ProviderSpec{}, errors.New("ipVersion must be \"\", \"ipv4\", or \"ipv6\"")
	}

	zoneID := strings.TrimSpace(coalesceStr(req.ZoneID, req.ZoneIDSnake))
	if spec.ZoneIDRequired && zoneID == "" {
		return storage.DDNSRecord{}, ddns.ProviderSpec{}, errors.New("zoneId is required")
	}
	if req.TTL < 0 {
		return storage.DDNSRecord{}, ddns.ProviderSpec{}, errors.New("ttl must be >= 0")
	}
	ttl := req.TTL
	if ttl == 0 {
		ttl = 300
	}

	enabled := defaultEnabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	return storage.DDNSRecord{
		IAM:       iam,
		Provider:  spec.ID,
		SecretID:  secretID,
		Domain:    domain,
		IPVersion: ipVersion,
		ZoneID:    zoneID,
		TTL:       ttl,
		Enabled:   enabled,
	}, spec, nil
}

func buildWebhookRecordFromRequest(
	req *webhookRequest,
	defaultEnabled bool,
	existingHeaders map[string]string,
) (storage.WebhookRecord, error) {
	iam := strings.TrimSpace(req.IAM)
	if err := validateIAMName(iam); err != nil {
		return storage.WebhookRecord{}, err
	}

	cleanURL, err := validateWebhookURL(req.URL)
	if err != nil {
		return storage.WebhookRecord{}, err
	}

	method, err := normalizeWebhookMethod(req.Method)
	if err != nil {
		return storage.WebhookRecord{}, err
	}

	headers, err := normalizeWebhookHeaders(req.Headers, existingHeaders)
	if err != nil {
		return storage.WebhookRecord{}, err
	}

	enabled := defaultEnabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}

	return storage.WebhookRecord{
		IAM:     iam,
		URL:     cleanURL,
		Method:  method,
		Headers: headers,
		Enabled: enabled,
	}, nil
}

func validateWebhookURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("url is required")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", errors.New("url must be a valid http or https URL")
	}
	return trimmed, nil
}

func normalizeWebhookMethod(raw string) (string, error) {
	method := strings.ToUpper(strings.TrimSpace(raw))
	if method == "" {
		return http.MethodPost, nil
	}
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead:
		return method, nil
	default:
		return "", fmt.Errorf("unsupported webhook method %q", method)
	}
}

func normalizeWebhookHeaders(incoming, existing map[string]string) (map[string]string, error) {
	if incoming == nil {
		if existing == nil {
			return map[string]string{}, nil
		}
		preserved := make(map[string]string, len(existing))
		for k := range existing {
			preserved[k] = storage.SecretMask
		}
		return preserved, nil
	}

	clean := make(map[string]string, len(incoming))
	for k, v := range incoming {
		trimmedKey := strings.TrimSpace(k)
		if trimmedKey == "" {
			return nil, errors.New("webhook header name must not be empty")
		}
		clean[trimmedKey] = v
	}
	return clean, nil
}

func buildTouchRecordFromRequest(req *touchRequest, defaultEnabled bool) (storage.TouchRecordRow, error) {
	iam := strings.TrimSpace(req.IAM)
	if err := validateIAMName(iam); err != nil {
		return storage.TouchRecordRow{}, err
	}
	path := strings.TrimSpace(req.Path)
	if path == "" {
		return storage.TouchRecordRow{}, errors.New("path is required")
	}

	enabled := defaultEnabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	return storage.TouchRecordRow{
		IAM:     iam,
		Path:    path,
		Enabled: enabled,
	}, nil
}

func (s *Server) validateAndNormalizeBackup(
	ctx context.Context,
	payload *storage.BackupPayload,
	mode string,
) (storage.BackupPayload, error) {
	out := storage.BackupPayload{
		Who:      make([]storage.BackupWhoEntry, 0, len(payload.Who)),
		Secrets:  make([]storage.BackupSecretEntry, 0, len(payload.Secrets)),
		DDNS:     make([]storage.BackupDDNSEntry, 0, len(payload.DDNS)),
		Webhooks: make([]storage.BackupWebhookEntry, 0, len(payload.Webhooks)),
		Touch:    make([]storage.BackupTouchEntry, 0, len(payload.Touch)),
	}

	aliasMap, err := s.loadMergeAliasMap(ctx, mode)
	if err != nil {
		return out, err
	}

	for _, e := range payload.Who {
		norm, keep, normErr := normalizeBackupWhoEntry(e, aliasMap)
		if normErr != nil {
			return out, normErr
		}
		if keep {
			out.Who = append(out.Who, norm)
		}
	}
	if nestErr := verifyNoNestedBackupAliases(aliasMap); nestErr != nil {
		return out, nestErr
	}

	secretProviders, err := s.loadMergeSecretProviders(ctx, mode)
	if err != nil {
		return out, err
	}
	if secErr := normalizeBackupSecrets(payload.Secrets, secretProviders, &out); secErr != nil {
		return out, secErr
	}
	if intErr := normalizeBackupIntegrations(payload, secretProviders, &out); intErr != nil {
		return out, intErr
	}
	return out, nil
}

func (s *Server) loadMergeSecretProviders(ctx context.Context, mode string) (map[string]string, error) {
	providers := make(map[string]string)
	if mode != "merge" {
		return providers, nil
	}
	existing, err := s.db.ListDDNSSecrets(ctx)
	if err != nil {
		return nil, errors.New("failed to inspect existing secrets")
	}
	for i := range existing {
		providers[existing[i].Name] = existing[i].Provider
	}
	return providers, nil
}

func normalizeBackupSecrets(
	entries []storage.BackupSecretEntry,
	secretProviders map[string]string,
	dst *storage.BackupPayload,
) error {
	seenInPayload := make(map[string]bool, len(entries))
	for i := range entries {
		norm, keep, err := normalizeOneBackupSecret(&entries[i], secretProviders, seenInPayload)
		if err != nil {
			return err
		}
		if keep {
			dst.Secrets = append(dst.Secrets, norm)
		}
	}
	return nil
}

func normalizeOneBackupSecret(
	entry *storage.BackupSecretEntry,
	secretProviders map[string]string,
	seenInPayload map[string]bool,
) (storage.BackupSecretEntry, bool, error) {
	if strings.TrimSpace(entry.Name) == "" {
		return storage.BackupSecretEntry{}, false, nil
	}
	name, err := validateSecretName(entry.Name)
	if err != nil {
		return storage.BackupSecretEntry{}, false, err
	}
	if seenInPayload[name] {
		return storage.BackupSecretEntry{}, false, fmt.Errorf("duplicate secret %q in backup", name)
	}
	seenInPayload[name] = true

	rawProv := strings.ToLower(strings.TrimSpace(entry.Provider))
	if rawProv == "" {
		rawProv = "route53"
	}
	spec, ok := ddns.LookupProviderSpec(rawProv)
	if !ok {
		return storage.BackupSecretEntry{}, false, fmt.Errorf("unsupported secret provider %q", rawProv)
	}
	if prevProv, exists := secretProviders[name]; exists && prevProv != spec.ID {
		return storage.BackupSecretEntry{}, false, fmt.Errorf("secret %q already exists for provider %q", name, prevProv)
	}

	creds, err := normalizeBackupSecretCredentials(&spec, entry.Credentials)
	if err != nil {
		return storage.BackupSecretEntry{}, false, err
	}
	secretProviders[name] = spec.ID
	return storage.BackupSecretEntry{
		Name:        name,
		Provider:    spec.ID,
		Credentials: creds,
	}, true, nil
}

func normalizeBackupSecretCredentials(spec *ddns.ProviderSpec, raw map[string]string) (map[string]string, error) {
	allowed := make(map[string]ddns.CredentialFieldSpec, len(spec.CredentialFields))
	for _, f := range spec.CredentialFields {
		allowed[f.Key] = f
	}
	for k := range raw {
		if _, ok := allowed[k]; !ok {
			return nil, fmt.Errorf("unknown %s credential field %q", spec.ID, k)
		}
	}

	out := make(map[string]string, len(spec.CredentialFields))
	for _, f := range spec.CredentialFields {
		v := raw[f.Key]
		if !f.Secret {
			v = strings.TrimSpace(v)
			if v == storage.SecretMask {
				return nil, fmt.Errorf("non-secret credential %q cannot be masked", f.Key)
			}
			if f.Required && v == "" {
				return nil, fmt.Errorf("credential %q is required", f.Key)
			}
		}
		out[f.Key] = v
	}
	return out, nil
}

func (s *Server) loadMergeAliasMap(ctx context.Context, mode string) (map[string][]string, error) {
	aliasMap := make(map[string][]string)
	if mode != "merge" {
		return aliasMap, nil
	}
	existing, err := s.db.ListWhoRecords(ctx)
	if err != nil {
		return nil, errors.New("failed to inspect existing records")
	}
	for i := range existing {
		if existing[i].IsAlias {
			aliasMap[existing[i].IAM] = existing[i].Alias
		}
	}
	return aliasMap, nil
}

func normalizeBackupIntegrations(
	src *storage.BackupPayload,
	secretProviders map[string]string,
	dst *storage.BackupPayload,
) error {
	for i := range src.DDNS {
		norm, keep, err := normalizeBackupDDNSEntry(&src.DDNS[i], secretProviders)
		if err != nil {
			return err
		}
		if keep {
			dst.DDNS = append(dst.DDNS, norm)
		}
	}
	for i := range src.Webhooks {
		norm, keep, err := normalizeBackupWebhookEntry(&src.Webhooks[i])
		if err != nil {
			return err
		}
		if keep {
			dst.Webhooks = append(dst.Webhooks, norm)
		}
	}
	for _, e := range src.Touch {
		e.IAM = strings.TrimSpace(e.IAM)
		e.Path = strings.TrimSpace(e.Path)
		if e.IAM == "" || e.Path == "" {
			continue
		}
		if err := validateIAMName(e.IAM); err != nil {
			return err
		}
		dst.Touch = append(dst.Touch, e)
	}
	return nil
}

func normalizeBackupWhoEntry(
	entry storage.BackupWhoEntry,
	aliasMap map[string][]string,
) (storage.BackupWhoEntry, bool, error) {
	entry.IAM = strings.TrimSpace(entry.IAM)
	if entry.IAM == "" {
		return entry, false, nil
	}
	if err := validateIAMName(entry.IAM); err != nil {
		return entry, false, err
	}

	if len(entry.Alias) > 0 {
		if strings.TrimSpace(entry.IP) != "" {
			return entry, false, fmt.Errorf("alias %q cannot specify ip", entry.IAM)
		}
		members, err := sanitizeAliasMembers(entry.IAM, entry.Alias)
		if err != nil {
			return entry, false, err
		}
		entry.Alias = members
		aliasMap[entry.IAM] = members
		return entry, true, nil
	}

	delete(aliasMap, entry.IAM)
	rawIP := strings.TrimSpace(entry.IP)
	if rawIP != "" {
		parsed := net.ParseIP(rawIP)
		if parsed == nil {
			return entry, false, fmt.Errorf("invalid ip %q for %q", rawIP, entry.IAM)
		}
		entry.IP = parsed.String()
	}
	return entry, true, nil
}

func verifyNoNestedBackupAliases(aliasMap map[string][]string) error {
	for aliasName, members := range aliasMap {
		for _, member := range members {
			if _, isAlias := aliasMap[member]; isAlias {
				return fmt.Errorf("alias %q cannot reference alias %q", aliasName, member)
			}
		}
	}
	return nil
}

func normalizeBackupDDNSEntry(
	entry *storage.BackupDDNSEntry,
	secretProviders map[string]string,
) (storage.BackupDDNSEntry, bool, error) {
	out := *entry
	out.IAM = strings.TrimSpace(out.IAM)
	out.Domain = strings.TrimSpace(out.Domain)
	if out.IAM == "" || out.Domain == "" {
		return out, false, nil
	}
	if err := validateIAMName(out.IAM); err != nil {
		return out, false, err
	}
	rawProv := strings.ToLower(strings.TrimSpace(out.Provider))
	if rawProv == "" {
		rawProv = "route53"
	}
	spec, ok := ddns.LookupProviderSpec(rawProv)
	if !ok {
		return out, false, fmt.Errorf("unsupported ddns provider %q", out.Provider)
	}
	out.Provider = spec.ID

	out.Secret = strings.TrimSpace(out.Secret)
	if out.Secret == "" {
		return out, false, fmt.Errorf("ddns entry %q is missing secret reference", out.Domain)
	}
	secProv, exists := secretProviders[out.Secret]
	if !exists {
		return out, false, fmt.Errorf("ddns entry %q references unknown secret %q", out.Domain, out.Secret)
	}
	if secProv != spec.ID {
		return out, false, fmt.Errorf("ddns entry %q secret %q has provider %q, want %q", out.Domain, out.Secret, secProv, spec.ID)
	}

	out.ZoneID = strings.TrimSpace(out.ZoneID)
	if spec.ZoneIDRequired && out.ZoneID == "" {
		return out, false, fmt.Errorf("ddns entry %q requires zone_id", out.Domain)
	}
	out.IPVersion = strings.ToLower(strings.TrimSpace(out.IPVersion))
	if out.IPVersion != "" && out.IPVersion != "ipv4" && out.IPVersion != "ipv6" {
		return out, false, fmt.Errorf("invalid ddns ip_version %q", out.IPVersion)
	}
	if out.TTL < 0 {
		return out, false, errors.New("ddns ttl must be >= 0")
	}
	return out, true, nil
}

func normalizeBackupWebhookEntry(entry *storage.BackupWebhookEntry) (storage.BackupWebhookEntry, bool, error) {
	out := *entry
	out.IAM = strings.TrimSpace(out.IAM)
	out.URL = strings.TrimSpace(out.URL)
	if out.IAM == "" || out.URL == "" {
		return out, false, nil
	}
	if err := validateIAMName(out.IAM); err != nil {
		return out, false, err
	}
	cleanURL, err := validateWebhookURL(out.URL)
	if err != nil {
		return out, false, err
	}
	method, err := normalizeWebhookMethod(out.Method)
	if err != nil {
		return out, false, err
	}
	out.URL = cleanURL
	out.Method = method
	return out, true, nil
}

func (s *Server) resolveTestIP(iam, overrideIP string) (string, error) {
	if raw := strings.TrimSpace(overrideIP); raw != "" {
		parsed := net.ParseIP(raw)
		if parsed == nil {
			return "", errors.New("override ip must be a valid IPv4 or IPv6 address")
		}
		return parsed.String(), nil
	}
	if s.store == nil {
		return "", errors.New("store is not initialized")
	}
	ip, ok := s.store.Get(iam)
	if !ok || ip == "" {
		return "", fmt.Errorf("no current IP registered for %q", iam)
	}
	return ip, nil
}

func (s *Server) recordAdminIPChange(
	ctx context.Context,
	iam, oldIP, newIP, source, clientIP string,
	ts int64,
) int64 {
	if s.db == nil {
		return 0
	}
	histID, err := s.db.RecordIPChange(ctx, storage.IPHistoryEntry{
		IAM:       iam,
		OldIP:     oldIP,
		NewIP:     newIP,
		Source:    source,
		ClientIP:  clientIP,
		CreatedAt: ts,
	})
	if err != nil {
		log.Printf("API: failed to record IP history for %s: %v", iam, err)
	}
	return histID
}

func (s *Server) rewriteMergedTouchAsync(a, b []TouchEntry) {
	seen := make(map[int64]bool, len(a)+len(b))
	for _, list := range [][]TouchEntry{a, b} {
		for _, entry := range list {
			if entry.Disabled || entry.IAM == "" || entry.Path == "" {
				continue
			}
			if entry.ID != 0 && seen[entry.ID] {
				continue
			}
			if entry.ID != 0 {
				seen[entry.ID] = true
			}
			go func(e TouchEntry) {
				_ = s.WriteTouchSingle(e, 0)
			}(entry)
		}
	}
}

func (s *Server) recordAdminAudit(r *http.Request, category, action, target, summary string) {
	if s.db == nil {
		return
	}
	actor, _ := auth.ActorFromContext(r.Context())
	if err := s.db.InsertAuditLog(r.Context(), storage.AuditLogEntry{
		ActorSub:   actor.Sub,
		ActorEmail: actor.Email,
		Category:   category,
		Action:     action,
		Target:     target,
		Summary:    summary,
		IP:         getClientIP(r),
		UserAgent:  r.UserAgent(),
	}); err != nil {
		log.Printf("API: failed to write audit log (%s): %v", action, err)
	}
}

func summarizeRecordMutation(verb, iam string, isAlias bool, members []string, ip string) string {
	if isAlias {
		return fmt.Sprintf("%s alias %q -> [%s]", verb, iam, strings.Join(members, ", "))
	}
	if ip != "" {
		return fmt.Sprintf("%s record %q (%s)", verb, iam, ip)
	}
	return fmt.Sprintf("%s record %q", verb, iam)
}

func toDeliveryDTO(d *storage.DeliveryLogEntry) DeliveryDTO {
	return DeliveryDTO{
		ID:         d.ID,
		HistoryID:  d.HistoryID,
		IAM:        d.IAM,
		Kind:       d.Kind,
		TargetID:   d.TargetID,
		Target:     d.Target,
		Status:     d.Status,
		HTTPStatus: d.HTTPStatus,
		DurationMs: d.DurationMs,
		Error:      d.Error,
		CreatedAt:  d.CreatedAt,
		OldIP:      d.OldIP,
		NewIP:      d.NewIP,
		Source:     d.Source,
	}
}

func toDeliveryDTOs(items []storage.DeliveryLogEntry) []DeliveryDTO {
	out := make([]DeliveryDTO, 0, len(items))
	for i := range items {
		out = append(out, toDeliveryDTO(&items[i]))
	}
	return out
}

func toIPChangeDTOs(items []storage.IPHistoryWithDeliveries) []IPChangeDTO {
	out := make([]IPChangeDTO, 0, len(items))
	for i := range items {
		it := &items[i]
		out = append(out, IPChangeDTO{
			ID:         it.ID,
			IAM:        it.IAM,
			OldIP:      it.OldIP,
			NewIP:      it.NewIP,
			Source:     it.Source,
			ClientIP:   it.ClientIP,
			CreatedAt:  it.CreatedAt,
			Deliveries: toDeliveryDTOs(it.Deliveries),
		})
	}
	return out
}

func toHistogramDTOs(buckets []storage.HistogramBucket) []HistogramBucketDTO {
	out := make([]HistogramBucketDTO, 0, len(buckets))
	for i := range buckets {
		b := &buckets[i]
		out = append(out, HistogramBucketDTO{
			BucketStartMs: b.BucketStartMs,
			IAM:           b.IAM,
			Whois:         b.Whois,
			Whoami:        b.Whoami,
		})
	}
	return out
}

func toSecretDTO(row *storage.DDNSSecret) DDNSSecretDTO {
	return DDNSSecretDTO{
		ID:          row.ID,
		Name:        row.Name,
		Provider:    row.Provider,
		Credentials: ddns.MaskCredentials(row.Provider, row.Credentials, storage.SecretMask),
		UsageCount:  row.UsageCount,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

func toDDNSDTO(row *storage.DDNSRecord, latest map[string]storage.DeliveryLogEntry) DDNSDTO {
	dto := DDNSDTO{
		ID:         row.ID,
		IAM:        row.IAM,
		Provider:   row.Provider,
		SecretID:   row.SecretID,
		SecretName: row.SecretName,
		Domain:     row.Domain,
		IPVersion:  row.IPVersion,
		ZoneID:     row.ZoneID,
		TTL:        row.TTL,
		Enabled:    row.Enabled,
		CreatedAt:  row.CreatedAt,
		UpdatedAt:  row.UpdatedAt,
	}
	if latest != nil {
		if d, ok := latest["ddns:"+strconv.FormatInt(row.ID, 10)]; ok {
			mapped := toDeliveryDTO(&d)
			dto.LastDelivery = &mapped
		}
	}
	return dto
}

func toWebhookDTO(row *storage.WebhookRecord, latest map[string]storage.DeliveryLogEntry) WebhookDTO {
	maskedHeaders := make(map[string]string, len(row.Headers))
	for k := range row.Headers {
		maskedHeaders[k] = storage.SecretMask
	}
	dto := WebhookDTO{
		ID:        row.ID,
		IAM:       row.IAM,
		URL:       row.URL,
		Method:    row.Method,
		Headers:   maskedHeaders,
		Enabled:   row.Enabled,
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
	if latest != nil {
		if d, ok := latest["webhook:"+strconv.FormatInt(row.ID, 10)]; ok {
			mapped := toDeliveryDTO(&d)
			dto.LastDelivery = &mapped
		}
	}
	return dto
}

func (s *Server) toTouchDTO(row *storage.TouchRecordRow, latest map[string]storage.DeliveryLogEntry) TouchDTO {
	dto := TouchDTO{
		ID:        row.ID,
		IAM:       row.IAM,
		Path:      row.Path,
		Enabled:   row.Enabled,
		Preview:   s.buildTouchRecord(row.IAM),
		CreatedAt: row.CreatedAt,
		UpdatedAt: row.UpdatedAt,
	}
	if latest != nil {
		if d, ok := latest["touch:"+strconv.FormatInt(row.ID, 10)]; ok {
			mapped := toDeliveryDTO(&d)
			dto.LastDelivery = &mapped
		}
	}
	return dto
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return errors.New("request body is required")
	}
	reader := http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	dec := json.NewDecoder(reader)
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON request body")
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing data in JSON request body")
	}
	return nil
}

func decodeOptionalJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	reader := http.MaxBytesReader(w, r.Body, maxAdminBodyBytes)
	dec := json.NewDecoder(reader)
	if err := dec.Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return nil
		}
		return errors.New("invalid JSON request body")
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return errors.New("unexpected trailing data in JSON request body")
	}
	return nil
}

func parsePathID(r *http.Request, param string) (int64, error) {
	raw := strings.TrimSpace(r.PathValue(param))
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid %s", param)
	}
	return id, nil
}

func parsePaginationParams(r *http.Request) (page, pageSize int, cursor int64) {
	q := r.URL.Query()
	page, _ = strconv.Atoi(q.Get("page"))
	if rawSize := strings.TrimSpace(q.Get("pageSize")); rawSize != "" {
		pageSize, _ = strconv.Atoi(rawSize)
	}
	if pageSize <= 0 {
		if rawLimit := strings.TrimSpace(q.Get("limit")); rawLimit != "" {
			pageSize, _ = strconv.Atoi(rawLimit)
		}
	}
	cursor, _ = strconv.ParseInt(q.Get("cursor"), 10, 64)
	return page, pageSize, cursor
}

func parseTimeWindow(q url.Values) (fromMs, toMs int64) {
	fromMs, _ = strconv.ParseInt(coalesceStr(q.Get("from"), q.Get("fromMs")), 10, 64)
	toMs, _ = strconv.ParseInt(coalesceStr(q.Get("to"), q.Get("toMs")), 10, 64)
	if fromMs <= 0 {
		fromMs = rangeParamToFromMs(q.Get("range"))
	}
	return fromMs, toMs
}

func parseCSVOrRepeat(q url.Values, keys ...string) []string {
	return collectQueryValues(q, true, keys...)
}

func parseRepeatValues(q url.Values, keys ...string) []string {
	return collectQueryValues(q, false, keys...)
}

func collectQueryValues(q url.Values, splitComma bool, keys ...string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, key := range keys {
		for _, raw := range q[key] {
			if !splitComma {
				v := strings.TrimSpace(raw)
				if v != "" && !seen[v] {
					seen[v] = true
					out = append(out, v)
				}
				continue
			}
			for _, part := range strings.Split(raw, ",") {
				v := strings.TrimSpace(part)
				if v != "" && !seen[v] {
					seen[v] = true
					out = append(out, v)
				}
			}
		}
	}
	return out
}

func parseChangedFilter(q url.Values) (changed *bool, changedOnly bool) {
	vals := parseCSVOrRepeat(q, "changed")
	var sawTrue, sawFalse bool
	for _, raw := range vals {
		switch strings.ToLower(raw) {
		case "1", "true", "yes":
			sawTrue = true
		case "0", "false", "no":
			sawFalse = true
		}
	}
	if sawTrue && !sawFalse {
		v := true
		return &v, false
	}
	if sawFalse && !sawTrue {
		v := false
		return &v, false
	}
	if !sawTrue && !sawFalse && parseBoolParam(q.Get("changedOnly")) {
		return nil, true
	}
	return nil, false
}

func parseBoolParam(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func coalesceStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func coalesceIntPtr(a, b *int, fallback int) int {
	if a != nil {
		return *a
	}
	if b != nil {
		return *b
	}
	return fallback
}

func writeAPIJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		log.Printf("API: failed to marshal JSON response: %v", err)
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeAPIJSON(w, status, map[string]string{"error": message})
}

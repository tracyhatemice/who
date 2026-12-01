// Package storage implements the pure-Go SQLite persistence layer for who.
package storage

import "errors"

// SecretMask is the sentinel string returned for masked secrets and accepted on update to preserve stored secrets.
const SecretMask = "••••••••"

// DefaultSettings returns the default log retention configuration.
func DefaultSettings() Settings {
	return Settings{
		AccessLogRetentionDays: 30,
		AuditLogRetentionDays:  90,
		IPHistoryRetentionDays: 0,
	}
}

// ErrNotFound is returned when a requested record or session does not exist.
var ErrNotFound = errors.New("storage: record not found")

// ErrConflict is returned when a unique constraint (such as a secret name) is violated.
var ErrConflict = errors.New("storage: record already exists")

// ErrSecretInUse is returned when attempting to delete a secret still referenced by ddns_entries.
var ErrSecretInUse = errors.New("storage: secret is in use by ddns entries")

// ErrProviderMismatch is returned when a secret's provider conflicts with an update or DDNS rule.
var ErrProviderMismatch = errors.New("storage: provider mismatch")

// WhoRecord represents a persisted name-to-IP mapping or alias in who_entries.
type WhoRecord struct {
	IAM        string   `json:"iam"`
	IP         string   `json:"ip"`
	IsAlias    bool     `json:"is_alias"`
	Alias      []string `json:"alias"`
	TokenHash  string   `json:"-"`
	LastUpdate int64    `json:"last_update"`
	CreatedAt  int64    `json:"created_at"`
	UpdatedAt  int64    `json:"updated_at"`
}

// DDNSSecret represents a reusable provider credential bundle in ddns_secrets.
type DDNSSecret struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Provider    string            `json:"provider"`
	Credentials map[string]string `json:"credentials"`
	UsageCount  int               `json:"usage_count"`
	CreatedAt   int64             `json:"created_at"`
	UpdatedAt   int64             `json:"updated_at"`
}

// DDNSRecord represents a persisted DNS update rule in ddns_entries joined with its secret.
type DDNSRecord struct {
	ID          int64             `json:"id"`
	IAM         string            `json:"iam"`
	Provider    string            `json:"provider"`
	SecretID    int64             `json:"secret_id"`
	SecretName  string            `json:"secret_name"`
	Credentials map[string]string `json:"-"`
	Domain      string            `json:"domain"`
	IPVersion   string            `json:"ip_version"`
	ZoneID      string            `json:"zone_id"`
	TTL         int               `json:"ttl"`
	Enabled     bool              `json:"enabled"`
	CreatedAt   int64             `json:"created_at"`
	UpdatedAt   int64             `json:"updated_at"`
}

// WebhookRecord represents a persisted webhook rule in webhook_entries.
type WebhookRecord struct {
	ID        int64             `json:"id"`
	IAM       string            `json:"iam"`
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Headers   map[string]string `json:"headers"`
	Enabled   bool              `json:"enabled"`
	CreatedAt int64             `json:"created_at"`
	UpdatedAt int64             `json:"updated_at"`
}

// TouchRecordRow represents a persisted touch-file mirror rule in touch_entries.
type TouchRecordRow struct {
	ID        int64  `json:"id"`
	IAM       string `json:"iam"`
	Path      string `json:"path"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"created_at"`
	UpdatedAt int64  `json:"updated_at"`
}

// Settings holds configurable log retention periods in days (0 disables pruning).
type Settings struct {
	AccessLogRetentionDays int `json:"access_log_retention_days"`
	AuditLogRetentionDays  int `json:"audit_log_retention_days"`
	IPHistoryRetentionDays int `json:"ip_history_retention_days"`
}

// BackupPayload is a config.json-compatible configuration snapshot for seeding, export, and import.
type BackupPayload struct {
	Who      []BackupWhoEntry     `json:"who"`
	Secrets  []BackupSecretEntry  `json:"secrets"`
	DDNS     []BackupDDNSEntry    `json:"ddns"`
	Webhooks []BackupWebhookEntry `json:"webhooks"`
	Touch    []BackupTouchEntry   `json:"touch"`
}

// BackupWhoEntry represents an iam record or alias in a backup/seed JSON payload.
type BackupWhoEntry struct {
	IAM        string   `json:"iam"`
	IP         string   `json:"ip,omitempty"`
	Alias      []string `json:"alias,omitempty"`
	LastUpdate int64    `json:"last_update,omitempty"`
}

// BackupSecretEntry represents a reusable provider secret in a backup/seed JSON payload.
type BackupSecretEntry struct {
	Name        string            `json:"name"`
	Provider    string            `json:"provider"`
	Credentials map[string]string `json:"credentials"`
}

// BackupDDNSEntry represents a DDNS entry in a backup/seed JSON payload.
type BackupDDNSEntry struct {
	Provider  string `json:"provider"`
	Secret    string `json:"secret"`
	Domain    string `json:"domain"`
	IPVersion string `json:"ip_version"`
	IAM       string `json:"iam"`
	ZoneID    string `json:"zone_id"`
	TTL       int    `json:"ttl"`
	Enabled   *bool  `json:"enabled,omitempty"`
}

// BackupWebhookEntry represents a webhook entry in a backup/seed JSON payload.
type BackupWebhookEntry struct {
	IAM     string            `json:"iam"`
	URL     string            `json:"url"`
	Method  string            `json:"method"`
	Headers map[string]string `json:"headers"`
	Enabled *bool             `json:"enabled,omitempty"`
}

// BackupTouchEntry represents a touch-file entry in a backup/seed JSON payload.
type BackupTouchEntry struct {
	IAM     string `json:"iam"`
	Path    string `json:"path"`
	Enabled *bool  `json:"enabled,omitempty"`
}

// IPHistoryEntry records an IP address transition for a name (CreatedAt in Unix seconds).
type IPHistoryEntry struct {
	ID        int64  `json:"id"`
	IAM       string `json:"iam"`
	OldIP     string `json:"old_ip"`
	NewIP     string `json:"new_ip"`
	Source    string `json:"source"`
	ClientIP  string `json:"client_ip"`
	CreatedAt int64  `json:"created_at"`
}

// DeliveryLogEntry records a side-effect execution result (CreatedAt in Unix milliseconds).
type DeliveryLogEntry struct {
	ID         int64  `json:"id"`
	HistoryID  int64  `json:"history_id"`
	IAM        string `json:"iam"`
	Kind       string `json:"kind"`
	TargetID   int64  `json:"target_id"`
	Target     string `json:"target"`
	Status     string `json:"status"`
	HTTPStatus int    `json:"http_status"`
	DurationMs int64  `json:"duration_ms"`
	Error      string `json:"error"`
	CreatedAt  int64  `json:"created_at"`
	OldIP      string `json:"old_ip,omitempty"`
	NewIP      string `json:"new_ip,omitempty"`
	Source     string `json:"source,omitempty"`
}

// IPHistoryWithDeliveries pairs an IP transition with its child delivery outcomes.
type IPHistoryWithDeliveries struct {
	IPHistoryEntry
	Deliveries []DeliveryLogEntry `json:"deliveries"`
}

// IPHistoryFilter specifies filtering, pagination, view, and facet options for QueryIPHistoryPageFiltered.
type IPHistoryFilter struct {
	FromMs        int64
	ToMs          int64
	IAMs          []string
	Sources       []string
	IPs           []string
	Deliveries    []string
	Query         string
	Page          int
	PageSize      int
	Limit         int
	Cursor        int64
	View          string
	IncludeFacets bool
}

// IPHistoryPage holds a paginated slice of IP transitions with total counts and pagination metadata.
type IPHistoryPage struct {
	Items      []IPHistoryWithDeliveries `json:"items"`
	Total      int64                     `json:"total"`
	Page       int                       `json:"page"`
	PageSize   int                       `json:"page_size"`
	TotalPages int                       `json:"total_pages"`
	NextCursor int64                     `json:"next_cursor"`
	Top        *TopBreakdown             `json:"top,omitempty"`
	Facets     map[string][]string       `json:"facets,omitempty"`
}

// DeliveryLogFilter specifies filtering, pagination, view, and facet options for QueryDeliveryLogsPage.
type DeliveryLogFilter struct {
	FromMs        int64
	ToMs          int64
	IAMs          []string
	Kinds         []string
	Statuses      []string
	Targets       []string
	Triggers      []string
	Query         string
	Page          int
	PageSize      int
	Limit         int
	Cursor        int64
	View          string
	IncludeFacets bool
}

// DeliveryLogPage holds a paginated delivery log slice alongside totals, optional Top breakdown, and facets.
type DeliveryLogPage struct {
	Items      []DeliveryLogEntry  `json:"items"`
	Total      int64               `json:"total"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"page_size"`
	TotalPages int                 `json:"total_pages"`
	NextCursor int64               `json:"next_cursor"`
	Top        *TopBreakdown       `json:"top,omitempty"`
	Facets     map[string][]string `json:"facets,omitempty"`
}

// TopItem represents a ranked aggregate entry inside a TopBreakdown group.
type TopItem struct {
	Value       string  `json:"value"`
	Label       string  `json:"label,omitempty"`
	FilterKey   string  `json:"filterKey"`
	FilterValue string  `json:"filterValue"`
	Count       int64   `json:"count"`
	Percent     float64 `json:"percent"`
}

// TopBreakdown holds SQL-grouped ranked distributions across a filtered log query.
type TopBreakdown struct {
	Total  int64                `json:"total"`
	Groups map[string][]TopItem `json:"groups"`
}

// AccessLogEntry represents a recorded public HTTP request (CreatedAt in Unix milliseconds).
type AccessLogEntry struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	IAM        string `json:"iam"`
	ClientIP   string `json:"client_ip"`
	ResultIP   string `json:"result_ip"`
	StatusCode int    `json:"status_code"`
	Changed    bool   `json:"changed"`
	DurationUs int64  `json:"duration_us"`
	UserAgent  string `json:"user_agent"`
	CreatedAt  int64  `json:"created_at"`
}

// AccessLogFilter specifies filtering, pagination, view, facet, and histogram options for QueryAccessLogs.
type AccessLogFilter struct {
	FromMs        int64
	ToMs          int64
	Kind          string
	IAM           string
	ClientIP      string
	Query         string
	ChangedOnly   bool
	ErrorsOnly    bool
	Limit         int
	Cursor        int64
	Buckets       int
	Endpoints     []string
	IAMs          []string
	Methods       []string
	Statuses      []string
	IPs           []string
	UserAgents    []string
	Changed       *bool
	Page          int
	PageSize      int
	View          string
	IncludeFacets bool
}

// HistogramBucket aggregates public endpoint request counts within a time slice.
type HistogramBucket struct {
	BucketStartMs int64 `json:"bucket_start_ms"`
	IAM           int64 `json:"iam"`
	Whois         int64 `json:"whois"`
	Whoami        int64 `json:"whoami"`
}

// AccessLogPage holds a paginated access log slice alongside its time-bucketed histogram, optional Top breakdown, and facets.
type AccessLogPage struct {
	Items      []AccessLogEntry    `json:"items"`
	Total      int64               `json:"total"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"page_size"`
	TotalPages int                 `json:"total_pages"`
	NextCursor int64               `json:"next_cursor"`
	Histogram  []HistogramBucket   `json:"histogram"`
	Top        *TopBreakdown       `json:"top,omitempty"`
	Facets     map[string][]string `json:"facets,omitempty"`
}

// AuditLogEntry records an authentication or administrative configuration event (CreatedAt in Unix milliseconds).
type AuditLogEntry struct {
	ID         int64  `json:"id"`
	ActorSub   string `json:"actor_sub"`
	ActorEmail string `json:"actor_email"`
	Category   string `json:"category"`
	Action     string `json:"action"`
	Target     string `json:"target"`
	Summary    string `json:"summary"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	CreatedAt  int64  `json:"created_at"`
}

// AuditLogFilter specifies filtering, pagination, view, and facet options for QueryAuditLogsPage and QueryAuditLogs.
type AuditLogFilter struct {
	FromMs        int64
	ToMs          int64
	Category      string
	Categories    []string
	Actions       []string
	Actors        []string
	Targets       []string
	IPs           []string
	Query         string
	Page          int
	PageSize      int
	Limit         int
	Cursor        int64
	View          string
	IncludeFacets bool
}

// AuditLogPage holds a paginated audit log slice alongside totals, optional Top breakdown, and facets.
type AuditLogPage struct {
	Items      []AuditLogEntry     `json:"items"`
	Total      int64               `json:"total"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"page_size"`
	TotalPages int                 `json:"total_pages"`
	NextCursor int64               `json:"next_cursor"`
	Top        *TopBreakdown       `json:"top,omitempty"`
	Facets     map[string][]string `json:"facets,omitempty"`
}

// Session represents an authenticated OIDC admin session (timestamps in Unix seconds).
type Session struct {
	TokenHash     string `json:"-"`
	Sub           string `json:"sub"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
	Name          string `json:"name"`
	IP            string `json:"ip"`
	UserAgent     string `json:"user_agent"`
	CreatedAt     int64  `json:"created_at"`
	LastSeenAt    int64  `json:"last_seen_at"`
	ExpiresAt     int64  `json:"expires_at"`
}

// OverviewSummary aggregates dashboard KPI counts, recent transitions, recent errors, and 24h traffic.
type OverviewSummary struct {
	TotalRecords      int                       `json:"total_records"`
	AliasCount        int                       `json:"alias_count"`
	DDNSCount         int                       `json:"ddns_count"`
	WebhookCount      int                       `json:"webhook_count"`
	TouchCount        int                       `json:"touch_count"`
	Changes24h        int64                     `json:"changes_24h"`
	IAMHits24h        int64                     `json:"iam_hits_24h"`
	WhoisHits24h      int64                     `json:"whois_hits_24h"`
	WhoamiHits24h     int64                     `json:"whoami_hits_24h"`
	DeliveryErrors24h int64                     `json:"delivery_errors_24h"`
	RecentChanges     []IPHistoryWithDeliveries `json:"recent_changes"`
	RecentErrors      []DeliveryLogEntry        `json:"recent_errors"`
	TrafficBuckets    []HistogramBucket         `json:"traffic_buckets"`
}

// PruneResult summarizes rows deleted by PruneLogs.
type PruneResult struct {
	AccessDeleted  int64 `json:"access_deleted"`
	AuditDeleted   int64 `json:"audit_deleted"`
	HistoryDeleted int64 `json:"history_deleted"`
}

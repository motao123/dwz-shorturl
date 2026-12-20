// Package dwz is the official Go client for the DWZ ShortURL public API v1.
//
// It depends only on the standard library. Every request carries the API key in
// X-API-Key, targets the canonical /public/api/v1 prefix and decodes the unified
// {code,msg,data} envelope; non-zero business codes or non-2xx responses are
// returned as *APIError.
package dwz

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// APIPrefix is the canonical public API version prefix.
	APIPrefix = "/public/api/v1"
	// APIVersion is sent in the X-DWZ-API-Version header.
	APIVersion = "v1"
)

// APIError describes a failed API call (HTTP status + business code + message).
type APIError struct {
	Status  int
	Code    int
	Message string
	Data    json.RawMessage
}

func (e *APIError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("dwz api error (http %d, code %d): %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("dwz api error (http %d): %s", e.Status, e.Message)
}

// Client calls the DWZ ShortURL public API v1.
type Client struct {
	baseURL    string
	apiKey     string
	httpClient *http.Client
}

// NewClient builds a client. baseURL is the deployment origin (e.g.
// https://s.example.com); apiKey is the plaintext key shown once at creation.
func NewClient(baseURL, apiKey string) *Client {
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		apiKey:     strings.TrimSpace(apiKey),
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
}

// WithHTTPClient overrides the HTTP client (useful for tests or custom transports).
func (c *Client) WithHTTPClient(h *http.Client) *Client {
	if h != nil {
		c.httpClient = h
	}
	return c
}

type envelope struct {
	Code int             `json:"code"`
	Msg  string          `json:"msg"`
	Data json.RawMessage `json:"data"`
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, body, out interface{}) error {
	if c.apiKey == "" {
		return &APIError{Status: 0, Message: "api key is required"}
	}
	target := c.baseURL + APIPrefix + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request body: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("X-API-Key", c.apiKey)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-DWZ-API-Version", APIVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("dwz request failed: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	var env envelope
	_ = json.Unmarshal(raw, &env)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || env.Code != 0 {
		msg := env.Msg
		if msg == "" {
			msg = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return &APIError{Status: resp.StatusCode, Code: env.Code, Message: msg, Data: env.Data}
	}
	if out != nil && len(env.Data) > 0 && string(env.Data) != "null" {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("decode response data: %w", err)
		}
	}
	return nil
}

// --- shared types ------------------------------------------------------------

// ShortURL is a link owned by the calling API key.
type ShortURL struct {
	ID        uint64  `json:"id"`
	UID       string  `json:"uid"`
	ShortURL  string  `json:"short_url"`
	LongURL   string  `json:"long_url"`
	Title     string  `json:"title"`
	Clicks    uint32  `json:"clicks"`
	Status    int8    `json:"status"`
	ExpireAt  *string `json:"expire_at"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt string  `json:"updated_at"`
}

// CreateShortURLRequest is the body of POST /short-urls. Only URL is required.
type CreateShortURLRequest struct {
	URL        string  `json:"url"`
	Custom     string  `json:"custom,omitempty"`
	ExpireDays int     `json:"expire_days,omitempty"`
	Password   string  `json:"password,omitempty"`
	DomainID   *uint64 `json:"domain_id,omitempty"`
	StartAt    string  `json:"start_at,omitempty"`
	MaxVisits  *int64  `json:"max_visits,omitempty"`
}

// BatchCreateResult is returned by POST /short-urls/batch.
type BatchCreateResult struct {
	Results []ShortURL `json:"results"`
	Errors  []string   `json:"errors"`
	Total   int        `json:"total"`
}

// ListResult is returned by GET /short-urls.
type ListResult struct {
	List    []ShortURL `json:"list"`
	Total   int64      `json:"total"`
	Page    int        `json:"page"`
	PerPage int        `json:"per_page"`
}

// Overview is the workspace analytics summary (GET /analytics/overview).
type Overview struct {
	TotalURLs   int64   `json:"total_urls"`
	TotalClicks int64   `json:"total_clicks"`
	TodayNew    int64   `json:"today_new"`
	TodayClicks int64   `json:"today_clicks"`
	ActiveRate  float64 `json:"active_rate"`
}

// TrendPoint is one bucket of trend / distribution analytics.
type TrendPoint struct {
	Label   string `json:"label"`
	Clicks  int64  `json:"clicks"`
	NewURLs int64  `json:"new_urls,omitempty"`
}

// TopRow is one sanitised top-link row (GET /analytics/top).
type TopRow struct {
	ID        uint64  `json:"id"`
	UID       string  `json:"uid"`
	ShortURL  string  `json:"short_url"`
	LongURL   string  `json:"long_url"`
	Title     string  `json:"title"`
	Clicks    uint32  `json:"clicks"`
	Status    int8    `json:"status"`
	ExpireAt  *string `json:"expire_at"`
	CreatedAt string  `json:"created_at"`
}

// LinkStats is the per-link analytics payload (GET /analytics/links/{id}).
type LinkStats struct {
	UID           string       `json:"uid"`
	Total         int64        `json:"total"`
	Trend         []TrendPoint `json:"trend"`
	Referrers     []TrendPoint `json:"referrers"`
	ReferrerTypes []TrendPoint `json:"referrer_types"`
	Devices       []TrendPoint `json:"devices"`
	Browsers      []TrendPoint `json:"browsers"`
	Countries     []TrendPoint `json:"countries"`
}

// ClickRecord is one human click row returned by GET /analytics/clicks.
// Bot traffic is always excluded and the IP already follows the server's
// configured analytics.ip_storage_mode privacy policy.
type ClickRecord struct {
	ID         uint64 `json:"id"`
	ShortURLID uint64 `json:"short_url_id"`
	UID        string `json:"uid"`
	ShortURL   string `json:"short_url"`
	ClickedAt  string `json:"clicked_at"`
	IP         string `json:"ip"`
	UserAgent  string `json:"user_agent"`
	Referer    string `json:"referer"`
	Country    string `json:"country"`
}

// ClicksResult is the paginated response of GET /analytics/clicks.
type ClicksResult struct {
	List    []ClickRecord `json:"list"`
	Total   int64         `json:"total"`
	Page    int           `json:"page"`
	PerPage int           `json:"per_page"`
}

// ClicksQuery filters the click-detail listing.
type ClicksQuery struct {
	UID      string
	LinkID   uint64
	DateFrom string // YYYY-MM-DD
	DateTo   string // YYYY-MM-DD
	Page     int
	PerPage  int
}

// --- short URL endpoints -------------------------------------------------

// CreateShortURL creates one short link (scope short_urls.create).
func (c *Client) CreateShortURL(ctx context.Context, req CreateShortURLRequest) (*ShortURL, error) {
	var out ShortURL
	if err := c.do(ctx, http.MethodPost, "/short-urls", nil, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// BatchCreateShortURLs creates up to 100 short links (scope short_urls.create).
func (c *Client) BatchCreateShortURLs(ctx context.Context, urls []string, domainID *uint64) (*BatchCreateResult, error) {
	body := map[string]interface{}{"urls": urls}
	if domainID != nil {
		body["domain_id"] = *domainID
	}
	var out BatchCreateResult
	if err := c.do(ctx, http.MethodPost, "/short-urls/batch", nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListShortURLs lists links created by this API key (scope short_urls.read).
func (c *Client) ListShortURLs(ctx context.Context, page, perPage int) (*ListResult, error) {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if perPage > 0 {
		q.Set("per_page", strconv.Itoa(perPage))
	}
	var out ListResult
	if err := c.do(ctx, http.MethodGet, "/short-urls", q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetShortURL fetches one link created by this API key (scope short_urls.read).
func (c *Client) GetShortURL(ctx context.Context, uid string) (*ShortURL, error) {
	var out ShortURL
	if err := c.do(ctx, http.MethodGet, "/short-urls/"+url.PathEscape(uid), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RenewShortURL renews an expired link (scope short_urls.update).
func (c *Client) RenewShortURL(ctx context.Context, uid string, expireDays int) (*ShortURL, error) {
	body := map[string]int{"expire_days": expireDays}
	var out ShortURL
	if err := c.do(ctx, http.MethodPost, "/short-urls/"+url.PathEscape(uid)+"/renew", nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteShortURL deletes a link created by this API key (scope short_urls.delete).
func (c *Client) DeleteShortURL(ctx context.Context, uid string) error {
	return c.do(ctx, http.MethodDelete, "/short-urls/"+url.PathEscape(uid), nil, nil, nil)
}

// --- read-only analytics (scope analytics.read) ----------------------------

// AnalyticsOverview returns the workspace analytics summary.
func (c *Client) AnalyticsOverview(ctx context.Context) (*Overview, error) {
	var out Overview
	if err := c.do(ctx, http.MethodGet, "/analytics/overview", nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AnalyticsTrend returns the click trend. granularity is hour|day|month; days>0
// sets the look-back window when dateFrom/dateTo are empty.
func (c *Client) AnalyticsTrend(ctx context.Context, granularity string, days int, dateFrom, dateTo string) ([]TrendPoint, error) {
	q := url.Values{}
	if granularity != "" {
		q.Set("granularity", granularity)
	}
	if days > 0 {
		q.Set("days", strconv.Itoa(days))
	}
	if dateFrom != "" {
		q.Set("date_from", dateFrom)
	}
	if dateTo != "" {
		q.Set("date_to", dateTo)
	}
	var out []TrendPoint
	if err := c.do(ctx, http.MethodGet, "/analytics/trend", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AnalyticsTop returns the top links by clicks (sanitised projection).
func (c *Client) AnalyticsTop(ctx context.Context, limit int) ([]TopRow, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out []TopRow
	if err := c.do(ctx, http.MethodGet, "/analytics/top", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AnalyticsCountries returns the country distribution for the last 30 days.
func (c *Client) AnalyticsCountries(ctx context.Context, limit int) ([]TrendPoint, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out []TrendPoint
	if err := c.do(ctx, http.MethodGet, "/analytics/countries", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AnalyticsReferrerTypes returns the referrer-type distribution.
func (c *Client) AnalyticsReferrerTypes(ctx context.Context, limit int) ([]TrendPoint, error) {
	q := url.Values{}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	var out []TrendPoint
	if err := c.do(ctx, http.MethodGet, "/analytics/referrer-types", q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// AnalyticsClicks lists human click records (non-bot) for the workspace with
// optional uid / link id / date filters and pagination.
func (c *Client) AnalyticsClicks(ctx context.Context, q ClicksQuery) (*ClicksResult, error) {
	values := url.Values{}
	if q.UID != "" {
		values.Set("uid", q.UID)
	}
	if q.LinkID > 0 {
		values.Set("link_id", strconv.FormatUint(q.LinkID, 10))
	}
	if q.DateFrom != "" {
		values.Set("date_from", q.DateFrom)
	}
	if q.DateTo != "" {
		values.Set("date_to", q.DateTo)
	}
	if q.Page > 0 {
		values.Set("page", strconv.Itoa(q.Page))
	}
	if q.PerPage > 0 {
		values.Set("per_page", strconv.Itoa(q.PerPage))
	}
	var out ClicksResult
	if err := c.do(ctx, http.MethodGet, "/analytics/clicks", values, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// AnalyticsLink returns per-link analytics for a link id from this workspace.
func (c *Client) AnalyticsLink(ctx context.Context, linkID uint64) (*LinkStats, error) {
	var out LinkStats
	if err := c.do(ctx, http.MethodGet, fmt.Sprintf("/analytics/links/%d", linkID), nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

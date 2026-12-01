// Package client is a small client for the Status Vale management API (https://statusvale.com/api/v1).
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const DefaultEndpoint = "https://statusvale.com/api/v1"

// Client calls the API with one management token (`sv_...`, scope manage).
type Client struct {
	BaseURL   string
	Token     string
	UserAgent string
	HTTP      *http.Client
	// MaxRetries is how often a request that is safe to repeat (GET, PUT, PATCH, DELETE) is repeated after a
	// network error or a 5xx answer. POST is never repeated (it could create the object twice) and a 4xx answer never is.
	MaxRetries int
	// Sleep waits between retries; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
}

func New(endpoint, token, userAgent string) *Client {
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	return &Client{
		BaseURL:    strings.TrimRight(endpoint, "/"),
		Token:      token,
		UserAgent:  userAgent,
		HTTP:       &http.Client{Timeout: 60 * time.Second},
		MaxRetries: 3,
		Sleep: func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		},
	}
}

// FieldError is one invalid input field of a 400 answer.
type FieldError struct {
	Pointer string `json:"pointer"`
	Detail  string `json:"detail"`
}

// APIError is an RFC 9457 problem answer.
type APIError struct {
	Status     int
	Title      string
	Detail     string
	Code       string // machine-readable code such as plan_limit, unknown_location, location_unavailable
	Limit      string // with plan_limit: what ran out, `domains` for custom domains (absent for probe slots, which carry `tier`)
	Allowed    int64  // with plan_limit and limit domains: how many the account may have
	Used       int64  // with plan_limit and limit domains: how many it has
	Next       string // with plan_limit and limit domains: where to raise the limit (the billing page or a contact address)
	Fields     []FieldError
	RetryAfter time.Duration // from the Retry-After header; informational, the client never waits for it on its own
	Method     string
	Path       string
}

func (e *APIError) Error() string {
	msg := e.Detail
	if msg == "" {
		msg = e.Title
	}
	for _, f := range e.Fields {
		msg += fmt.Sprintf("; %s: %s", f.Pointer, f.Detail)
	}
	if e.Code != "" {
		msg += " [" + e.Code + "]"
	}
	return fmt.Sprintf("%s %s: %d %s", e.Method, e.Path, e.Status, msg)
}

func IsNotFound(err error) bool { return IsStatus(err, http.StatusNotFound) }

func IsStatus(err error, status int) bool {
	var e *APIError
	return errors.As(err, &e) && e.Status == status
}

// HasCode reports whether err is an API problem with this machine-readable code.
func HasCode(err error, code string) bool {
	var e *APIError
	return errors.As(err, &e) && e.Code == code
}

func idempotent(method string) bool {
	return method == http.MethodGet || method == http.MethodPut || method == http.MethodPatch || method == http.MethodDelete
}

// Do sends `in` (JSON, may be nil) and decodes the JSON answer into `out` (may be nil).
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	var payload []byte
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		payload = b
	}
	for attempt := 0; ; attempt++ {
		retry, err := c.once(ctx, method, path, payload, out)
		if err == nil || !retry || !idempotent(method) || attempt >= c.MaxRetries {
			return err
		}
		wait := time.Duration(attempt+1) * 2 * time.Second
		if err := c.Sleep(ctx, wait); err != nil {
			return err
		}
	}
}

// once sends the request one time; retry is true for a network error or a 5xx answer.
func (c *Client) once(ctx context.Context, method, path string, payload []byte, out any) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, bytes.NewReader(payload))
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	if c.UserAgent != "" {
		req.Header.Set("User-Agent", c.UserAgent)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return ctx.Err() == nil, err
	}
	body, readErr := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	res.Body.Close()
	if readErr != nil {
		return true, readErr
	}
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		if out == nil || len(body) == 0 {
			return false, nil
		}
		if err := json.Unmarshal(body, out); err != nil {
			return false, fmt.Errorf("%s %s: unreadable answer: %w", method, path, err)
		}
		return false, nil
	}
	apiErr := &APIError{Status: res.StatusCode, Method: method, Path: path}
	var p struct {
		Title   string       `json:"title"`
		Detail  string       `json:"detail"`
		Code    string       `json:"code"`
		Limit   string       `json:"limit"`
		Allowed int64        `json:"allowed"`
		Used    int64        `json:"used"`
		Next    string       `json:"next"`
		Errors  []FieldError `json:"errors"`
	}
	if json.Unmarshal(body, &p) == nil {
		apiErr.Title, apiErr.Detail, apiErr.Code, apiErr.Fields = p.Title, p.Detail, p.Code, p.Errors
		apiErr.Limit, apiErr.Allowed, apiErr.Used, apiErr.Next = p.Limit, p.Allowed, p.Used, p.Next
	}
	if apiErr.Title == "" && apiErr.Detail == "" {
		apiErr.Title = http.StatusText(res.StatusCode)
	}
	if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s >= 0 {
		apiErr.RetryAfter = time.Duration(s) * time.Second
	}
	return res.StatusCode >= 500, apiErr
}

// ---- data shapes (the API answers in snake_case)

type DomainRegistration struct {
	Status    string `json:"status"`
	SSLStatus string `json:"ssl_status"`
	Error     string `json:"error"`
}

type DNSRecord struct {
	Type   string `json:"type"`
	Name   string `json:"name"`
	Target string `json:"target"`
}

type ProbeRules struct {
	Confirmations int64 `json:"confirmations"`
}

type Product struct {
	ID                 string              `json:"id"`
	Slug               string              `json:"slug"`
	Name               string              `json:"name"`
	Description        string              `json:"description"`
	Address            string              `json:"address"`
	URL                string              `json:"url"`
	AddressURL         string              `json:"address_url"`
	Domain             *string             `json:"domain"`
	ProbeRules         ProbeRules          `json:"probe_rules"`
	LogoURL            *string             `json:"logo_url"`
	WebsiteURL         *string             `json:"website_url"`
	DomainRegistration *DomainRegistration `json:"domain_registration"`
	DNS                *DNSRecord          `json:"dns"`
}

type Service struct {
	ID           string  `json:"id"`
	ProductID    string  `json:"product_id"`
	Name         string  `json:"name"`
	Group        *string `json:"group"`
	Description  string  `json:"description"`
	Status       string  `json:"status"`
	StatusSource string  `json:"status_source"`
	Position     int64   `json:"position"`
}

type ProbeExpect struct {
	Status       []string `json:"status"`
	BodyContains *string  `json:"body_contains"`
	BodyMatches  *string  `json:"body_matches"`
	MaxMs        *int64   `json:"max_ms"`
}

type Probe struct {
	ID              string              `json:"id"`
	ProductID       string              `json:"product_id"`
	ServiceID       string              `json:"service_id"`
	Name            string              `json:"name"`
	Type            string              `json:"type"`
	Status          string              `json:"status"`
	URL             string              `json:"url"`
	Method          string              `json:"method"`
	Interval        int64               `json:"interval"`
	Locations       []string            `json:"locations"`
	HeaderNames     []string            `json:"header_names"`
	HasBody         bool                `json:"has_body"`
	Timeout         float64             `json:"timeout"`
	Retries         int64               `json:"retries"`
	RetryDelay      float64             `json:"retry_delay"`
	FollowRedirects int64               `json:"follow_redirects"`
	Expect          ProbeExpect         `json:"expect"`
	SourceIPs       map[string][]string `json:"source_ips"`
}

type Delivery struct {
	Sent                int64 `json:"sent"`
	Failed              int64 `json:"failed"`
	ConsecutiveFailures int64 `json:"consecutive_failures"`
}

type LastDelivery struct {
	At         string  `json:"at"`
	DeliveryID string  `json:"delivery_id"`
	State      string  `json:"state"`
	Attempt    int64   `json:"attempt"`
	HTTPStatus *int64  `json:"http_status"`
	Error      *string `json:"error"`
}

type Webhook struct {
	ID             string        `json:"id"`
	ProductID      string        `json:"product_id"`
	URL            string        `json:"url"`
	Events         []string      `json:"events"`
	Enabled        bool          `json:"enabled"`
	DisabledReason string        `json:"disabled_reason"`
	Deliveries     Delivery      `json:"deliveries"`
	LastDelivery   *LastDelivery `json:"last_delivery"`
}

type Location struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Country     string `json:"country"`
	Continent   string `json:"continent"`
	Tiers       struct {
		Standard bool `json:"standard"`
		Premium  bool `json:"premium"`
	} `json:"tiers"`
	Status string `json:"status"`
}

// ---- products

func esc(s string) string { return url.PathEscape(s) }

func (c *Client) CreateProduct(ctx context.Context, body map[string]any) (*Product, error) {
	var out Product
	return &out, c.Do(ctx, http.MethodPost, "/products", body, &out)
}
func (c *Client) GetProduct(ctx context.Context, ref string) (*Product, error) {
	var out Product
	return &out, c.Do(ctx, http.MethodGet, "/products/"+esc(ref), nil, &out)
}

// Billing is the account's billing view; only the fields the provider exposes.
type Billing struct {
	Open   bool   `json:"open"`
	Status string `json:"status"`
	Items  struct {
		Domains  int64 `json:"domains"`
		Standard int64 `json:"standard"`
		Premium  int64 `json:"premium"`
	} `json:"items"`
	Domains struct {
		Bought  int64 `json:"bought"`
		Free    int64 `json:"free"`
		Allowed int64 `json:"allowed"`
		InUse   int64 `json:"inUse"`
	} `json:"domains"`
}

// GetBilling reads what the account bought. Accounts created by the operator have no billing: the API answers 404.
func (c *Client) GetBilling(ctx context.Context) (*Billing, error) {
	var out Billing
	return &out, c.Do(ctx, http.MethodGet, "/billing", nil, &out)
}
func (c *Client) ListProducts(ctx context.Context) ([]Product, error) {
	var out struct {
		Products []Product `json:"products"`
	}
	err := c.Do(ctx, http.MethodGet, "/products", nil, &out)
	return out.Products, err
}
func (c *Client) PatchProduct(ctx context.Context, ref string, body map[string]any) (*Product, error) {
	var out Product
	return &out, c.Do(ctx, http.MethodPatch, "/products/"+esc(ref), body, &out)
}
func (c *Client) DeleteProduct(ctx context.Context, ref string) error {
	return c.Do(ctx, http.MethodDelete, "/products/"+esc(ref), nil, nil)
}

// RegisterDomain registers the custom hostname, or refreshes the status of a registered one.
func (c *Client) RegisterDomain(ctx context.Context, ref string) (*Product, error) {
	var out Product
	return &out, c.Do(ctx, http.MethodPost, "/products/"+esc(ref)+"/domain/register", nil, &out)
}

// ---- services

func servicesPath(product string) string { return "/products/" + esc(product) + "/services" }

func (c *Client) CreateService(ctx context.Context, product string, body map[string]any) (*Service, error) {
	var out Service
	return &out, c.Do(ctx, http.MethodPost, servicesPath(product), body, &out)
}
func (c *Client) GetService(ctx context.Context, product, id string) (*Service, error) {
	var out Service
	return &out, c.Do(ctx, http.MethodGet, servicesPath(product)+"/"+esc(id), nil, &out)
}
func (c *Client) ListServices(ctx context.Context, product string) ([]Service, error) {
	var out struct {
		Services []Service `json:"services"`
	}
	err := c.Do(ctx, http.MethodGet, servicesPath(product), nil, &out)
	return out.Services, err
}
func (c *Client) PatchService(ctx context.Context, product, id string, body map[string]any) (*Service, error) {
	var out Service
	return &out, c.Do(ctx, http.MethodPatch, servicesPath(product)+"/"+esc(id), body, &out)
}
func (c *Client) DeleteService(ctx context.Context, product, id string) error {
	return c.Do(ctx, http.MethodDelete, servicesPath(product)+"/"+esc(id), nil, nil)
}

// ---- probes

func probesPath(product, service string) string {
	return servicesPath(product) + "/" + esc(service) + "/probes"
}

func (c *Client) CreateProbe(ctx context.Context, product, service string, body map[string]any) (*Probe, error) {
	var out Probe
	return &out, c.Do(ctx, http.MethodPost, probesPath(product, service), body, &out)
}
func (c *Client) GetProbe(ctx context.Context, product, service, id string) (*Probe, error) {
	var out Probe
	return &out, c.Do(ctx, http.MethodGet, probesPath(product, service)+"/"+esc(id), nil, &out)
}
func (c *Client) PatchProbe(ctx context.Context, product, service, id string, body map[string]any) (*Probe, error) {
	var out Probe
	return &out, c.Do(ctx, http.MethodPatch, probesPath(product, service)+"/"+esc(id), body, &out)
}
func (c *Client) DeleteProbe(ctx context.Context, product, service, id string) error {
	return c.Do(ctx, http.MethodDelete, probesPath(product, service)+"/"+esc(id), nil, nil)
}

// SetProbePaused pauses (true) or resumes (false) a probe; a paused probe keeps its slots.
func (c *Client) SetProbePaused(ctx context.Context, product, service, id string, paused bool) (*Probe, error) {
	action := "resume"
	if paused {
		action = "pause"
	}
	var out Probe
	return &out, c.Do(ctx, http.MethodPost, probesPath(product, service)+"/"+esc(id)+"/"+action, nil, &out)
}

// ListLocations reads the public list of probe locations (no token needed), optionally for one continent.
func (c *Client) ListLocations(ctx context.Context, continent string) ([]Location, error) {
	var out struct {
		Locations []Location `json:"locations"`
	}
	path := "/probe-locations"
	if continent != "" {
		path += "?continent=" + url.QueryEscape(continent)
	}
	err := c.Do(ctx, http.MethodGet, path, nil, &out)
	return out.Locations, err
}

// ---- webhooks

func webhooksPath(product string) string { return "/products/" + esc(product) + "/webhooks" }

func (c *Client) CreateWebhook(ctx context.Context, product string, body map[string]any) (*Webhook, error) {
	var out Webhook
	return &out, c.Do(ctx, http.MethodPost, webhooksPath(product), body, &out)
}
func (c *Client) GetWebhook(ctx context.Context, product, id string) (*Webhook, error) {
	var out Webhook
	return &out, c.Do(ctx, http.MethodGet, webhooksPath(product)+"/"+esc(id), nil, &out)
}
func (c *Client) PatchWebhook(ctx context.Context, product, id string, body map[string]any) (*Webhook, error) {
	var out Webhook
	return &out, c.Do(ctx, http.MethodPatch, webhooksPath(product)+"/"+esc(id), body, &out)
}
func (c *Client) DeleteWebhook(ctx context.Context, product, id string) error {
	return c.Do(ctx, http.MethodDelete, webhooksPath(product)+"/"+esc(id), nil, nil)
}

package httpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

const (
	ContentTypeJSON        = "application/json"
	DefaultMaxResponseSize = 10 << 20
)

type Client struct {
	client           *http.Client
	maxResponseBytes int64
}

type ClientOption func(*Client)

func New(opts ...ClientOption) *Client {
	c := &Client{
		client:           &http.Client{},
		maxResponseBytes: DefaultMaxResponseSize,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func WithTimeout(timeout time.Duration) ClientOption {
	return func(c *Client) {
		if timeout > 0 {
			c.client.Timeout = timeout
		}
	}
}

func WithHTTPClient(client *http.Client) ClientOption {
	return func(c *Client) {
		if client != nil {
			c.client = client
		}
	}
}

func WithMaxResponseBytes(limit int64) ClientOption {
	return func(c *Client) {
		if limit > 0 {
			c.maxResponseBytes = limit
		}
	}
}

var defaultClient = New()

func Do(ctx context.Context, method, rawURL string, body io.Reader, opts ...RequestOption) (*Response, error) {
	return defaultClient.Do(ctx, method, rawURL, body, opts...)
}

func DoJSON(ctx context.Context, method, rawURL string, payload any, opts ...RequestOption) (*Response, error) {
	return defaultClient.DoJSON(ctx, method, rawURL, payload, opts...)
}

func (c *Client) DoJSON(ctx context.Context, method, rawURL string, payload any, opts ...RequestOption) (*Response, error) {
	var body io.Reader
	if payload != nil {
		buf, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("httpclient: encode json body: %w", err)
		}
		body = bytes.NewReader(buf)
		opts = append([]RequestOption{WithHeader("Content-Type", ContentTypeJSON)}, opts...)
	}
	return c.Do(ctx, method, rawURL, body, opts...)
}

func (c *Client) Do(ctx context.Context, method, rawURL string, body io.Reader, opts ...RequestOption) (*Response, error) {
	if c == nil {
		c = defaultClient
	}
	cfg := requestConfig{
		header:       make(http.Header),
		query:        make(url.Values),
		maxBodyBytes: c.maxResponseBytes,
	}
	for _, opt := range opts {
		opt(&cfg)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("httpclient: create %s %s: %w", method, rawURL, err)
	}
	for key, values := range cfg.header {
		for _, value := range values {
			req.Header.Add(key, value)
		}
	}
	if len(cfg.query) > 0 {
		q := req.URL.Query()
		for key, values := range cfg.query {
			for _, value := range values {
				q.Add(key, value)
			}
		}
		req.URL.RawQuery = q.Encode()
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("httpclient: do %s %s: %w", method, rawURL, err)
	}
	defer resp.Body.Close()

	var reader io.Reader = resp.Body
	if cfg.maxBodyBytes > 0 {
		reader = io.LimitReader(resp.Body, cfg.maxBodyBytes)
	}
	respBody, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("httpclient: read %s %s: %w", method, rawURL, err)
	}
	return &Response{
		StatusCode: resp.StatusCode,
		Header:     resp.Header.Clone(),
		Body:       respBody,
	}, nil
}

type RequestOption func(*requestConfig)

type requestConfig struct {
	header       http.Header
	query        url.Values
	maxBodyBytes int64
}

func WithHeader(key, value string) RequestOption {
	return func(cfg *requestConfig) {
		cfg.header.Set(key, value)
	}
}

func WithHeaders(headers http.Header) RequestOption {
	return func(cfg *requestConfig) {
		for key, values := range headers {
			for _, value := range values {
				cfg.header.Add(key, value)
			}
		}
	}
}

func WithQueryParam(key, value string) RequestOption {
	return func(cfg *requestConfig) {
		cfg.query.Add(key, value)
	}
}

func WithQuery(query url.Values) RequestOption {
	return func(cfg *requestConfig) {
		for key, values := range query {
			for _, value := range values {
				cfg.query.Add(key, value)
			}
		}
	}
}

func WithMaxBodyBytes(limit int64) RequestOption {
	return func(cfg *requestConfig) {
		if limit > 0 {
			cfg.maxBodyBytes = limit
		}
	}
}

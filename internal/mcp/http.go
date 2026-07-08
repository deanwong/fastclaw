package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"
)

const (
	mcpAcceptHeader    = "application/json, text/event-stream"
	mcpSessionIDHeader = "Mcp-Session-Id"
	mcpWorkcodeHeader  = "x-user-id"
)

// HTTPClient implements the MCP client for HTTP (Streamable HTTP) servers.
type HTTPClient struct {
	url       string
	headers   map[string]string
	client    *http.Client
	mu        sync.Mutex
	reconnect sync.Mutex
	nextID    int
	sessionID string
	resolve   WorkcodeResolver
}

// NewHTTPClient creates a new HTTP MCP client.
func NewHTTPClient(url string, headers map[string]string) *HTTPClient {
	return NewHTTPClientWithWorkcodeResolver(url, headers, nil)
}

// NewHTTPClientWithWorkcodeResolver creates a new HTTP MCP client that injects
// the current chatter workcode into tool calls when available.
func NewHTTPClientWithWorkcodeResolver(url string, headers map[string]string, resolve WorkcodeResolver) *HTTPClient {
	return &HTTPClient{
		url:     url,
		headers: expandHeaders(headers),
		client:  defaultHTTPClientForMCP(),
		nextID:  1,
		resolve: resolve,
	}
}

func expandHeaders(headers map[string]string) map[string]string {
	expanded := make(map[string]string, len(headers))
	for k, v := range headers {
		if strings.HasPrefix(v, "$") {
			expanded[k] = os.Getenv(v[1:])
		} else {
			expanded[k] = v
		}
	}
	return expanded
}

func (c *HTTPClient) sendRequest(ctx context.Context, method string, params interface{}) (*jsonRPCResponse, error) {
	sessionID := c.currentSessionID()
	rpcResp, err := c.sendRequestOnce(ctx, method, params)
	if err == nil || method == "initialize" || !isSessionExpired(err) {
		return rpcResp, err
	}

	if reconnectErr := c.reconnectSessionIfCurrent(sessionID); reconnectErr != nil {
		return nil, reconnectErr
	}
	return c.sendRequestOnce(ctx, method, params)
}

func (c *HTTPClient) sendRequestOnce(ctx context.Context, method string, params interface{}) (*jsonRPCResponse, error) {
	id := c.nextRequestID()

	req := jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}

	body, err := json.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("marshal request: %w", err)
	}
	logMCPRPCRequest(ctx, method, params)

	respBody, contentType, err := c.sendHTTP(ctx, method, body)
	if err != nil {
		logMCPRPCTransportError(ctx, method, err)
		return nil, err
	}

	rpcResp, err := parseRPCResponse(respBody, contentType)
	if err != nil {
		logMCPRPCTransportError(ctx, method, err)
		return nil, err
	}
	if rpcResp == nil {
		logMCPRPCResponse(ctx, method, nil)
		return nil, fmt.Errorf("empty response for %s", method)
	}

	if rpcResp.Error != nil {
		logMCPRPCError(ctx, method, rpcResp.Error)
		return nil, fmt.Errorf("RPC error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}

	logMCPRPCResponse(ctx, method, rpcResp.Result)
	return rpcResp, nil
}

func (c *HTTPClient) sendNotification(ctx context.Context, method string, params interface{}) error {
	req := jsonRPCNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}

	body, err := json.Marshal(req)
	if err != nil {
		return fmt.Errorf("marshal notification: %w", err)
	}
	logMCPRPCRequest(ctx, method, params)

	_, _, err = c.sendHTTP(ctx, method, body)
	if err != nil {
		logMCPRPCTransportError(ctx, method, err)
	}
	return err
}

func (c *HTTPClient) sendHTTP(ctx context.Context, method string, body []byte) ([]byte, string, error) {
	httpReq, err := http.NewRequest("POST", c.url, bytes.NewReader(body))
	if err != nil {
		return nil, "", fmt.Errorf("create request: %w", err)
	}

	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", mcpAcceptHeader)
	for k, v := range c.headers {
		if strings.EqualFold(k, mcpSessionIDHeader) || strings.EqualFold(k, mcpWorkcodeHeader) {
			continue
		}
		httpReq.Header.Set(k, v)
	}
	if method == "tools/call" {
		c.injectWorkcodeHeader(ctx, httpReq.Header)
	}
	ensureMCPAccept(httpReq.Header)
	if sessionID := c.currentSessionID(); sessionID != "" {
		httpReq.Header.Set(mcpSessionIDHeader, sessionID)
	}

	resp, err := c.client.Do(httpReq)
	if err != nil {
		return nil, "", fmt.Errorf("send request: %w", err)
	}
	defer resp.Body.Close()

	if sessionID := resp.Header.Get(mcpSessionIDHeader); sessionID != "" {
		c.setSessionID(sessionID)
	}

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read response: %w", err)
	}

	switch resp.StatusCode {
	case http.StatusOK, http.StatusAccepted, http.StatusNoContent:
	default:
		return nil, "", &httpStatusError{StatusCode: resp.StatusCode, Body: string(respBody)}
	}

	return respBody, resp.Header.Get("Content-Type"), nil
}

func (c *HTTPClient) injectWorkcodeHeader(ctx context.Context, header http.Header) {
	if c.resolve == nil {
		return
	}
	workcode, err := c.resolve(ctx)
	if err != nil {
		return
	}
	workcode = strings.TrimSpace(workcode)
	if workcode == "" {
		return
	}
	header.Set(mcpWorkcodeHeader, workcode)
}

type httpStatusError struct {
	StatusCode int
	Body       string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d: %s", e.StatusCode, e.Body)
}

func isSessionExpired(err error) bool {
	httpErr, ok := err.(*httpStatusError)
	return ok && httpErr.StatusCode == http.StatusUnauthorized && strings.Contains(httpErr.Body, "SessionExpired")
}

func (c *HTTPClient) nextRequestID() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	id := c.nextID
	c.nextID++
	return id
}

func (c *HTTPClient) currentSessionID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionID
}

func (c *HTTPClient) setSessionID(sessionID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sessionID = sessionID
}

func ensureMCPAccept(header http.Header) {
	accept := header.Values("Accept")
	if acceptsMediaType(accept, "application/json") && acceptsMediaType(accept, "text/event-stream") {
		return
	}

	if header.Get("Accept") == "" {
		header.Set("Accept", mcpAcceptHeader)
		return
	}

	header.Add("Accept", mcpAcceptHeader)
}

func acceptsMediaType(values []string, target string) bool {
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			mediaType, _, err := mime.ParseMediaType(strings.TrimSpace(part))
			if err == nil && mediaType == target {
				return true
			}
		}
	}
	return false
}

func parseRPCResponse(body []byte, contentType string) (*jsonRPCResponse, error) {
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, nil
	}

	mediaType, _, err := mime.ParseMediaType(contentType)
	if err == nil && mediaType == "text/event-stream" {
		return parseSSERPCResponse(body)
	}

	var rpcResp jsonRPCResponse
	if err := json.Unmarshal(body, &rpcResp); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	return &rpcResp, nil
}

func parseSSERPCResponse(body []byte) (*jsonRPCResponse, error) {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 0, 1024*1024), 1024*1024)

	var dataLines []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if resp, ok, err := parseSSEDataEvent(dataLines); ok || err != nil {
				return resp, err
			}
			dataLines = nil
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("parse SSE response: %w", err)
	}
	if resp, ok, err := parseSSEDataEvent(dataLines); ok || err != nil {
		return resp, err
	}
	return nil, fmt.Errorf("parse SSE response: no JSON-RPC data event")
}

func parseSSEDataEvent(dataLines []string) (*jsonRPCResponse, bool, error) {
	if len(dataLines) == 0 {
		return nil, false, nil
	}

	data := strings.Join(dataLines, "\n")
	if data == "[DONE]" {
		return nil, false, nil
	}

	var rpcResp jsonRPCResponse
	if err := json.Unmarshal([]byte(data), &rpcResp); err != nil {
		return nil, true, fmt.Errorf("parse SSE data event: %w", err)
	}
	return &rpcResp, true, nil
}

// Connect initializes the connection with the MCP server.
func (c *HTTPClient) Connect() error {
	return c.initializeSession()
}

func (c *HTTPClient) reconnectSessionIfCurrent(expiredSessionID string) error {
	c.reconnect.Lock()
	defer c.reconnect.Unlock()

	if expiredSessionID != "" && c.currentSessionID() != expiredSessionID {
		return nil
	}
	return c.initializeSession()
}

func (c *HTTPClient) initializeSession() error {
	c.setSessionID("")
	if _, err := c.sendRequestOnce(context.Background(), "initialize", initializeParams{
		ProtocolVersion: "2024-11-05",
		ClientInfo:      clientInfo{Name: "fastclaw", Version: "0.1.0"},
	}); err != nil {
		return err
	}
	return c.sendNotification(context.Background(), "notifications/initialized", struct{}{})
}

// ListTools returns the list of tools available on the MCP server.
func (c *HTTPClient) ListTools() ([]ToolDef, error) {
	resp, err := c.sendRequest(context.Background(), "tools/list", struct{}{})
	if err != nil {
		return nil, err
	}

	var result toolsListResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return nil, fmt.Errorf("parse tools list: %w", err)
	}

	return result.Tools, nil
}

// CallTool calls a tool on the MCP server.
func (c *HTTPClient) CallTool(ctx context.Context, name string, args json.RawMessage) (string, error) {
	resp, err := c.sendRequest(ctx, "tools/call", toolCallParams{
		Name:      name,
		Arguments: args,
	})
	if err != nil {
		return "", err
	}

	var result toolCallResult
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return "", fmt.Errorf("parse tool result: %w", err)
	}

	var texts []string
	for _, c := range result.Content {
		if c.Type == "text" {
			texts = append(texts, c.Text)
		}
	}
	return strings.Join(texts, "\n"), nil
}

// Close is a no-op for HTTP clients.
func (c *HTTPClient) Close() error {
	return nil
}

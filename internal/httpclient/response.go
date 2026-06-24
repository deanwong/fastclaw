package httpclient

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type Response struct {
	StatusCode int
	Header     http.Header
	Body       []byte
}

func (r *Response) DecodeJSON(out any) error {
	if r == nil {
		return fmt.Errorf("httpclient: nil response")
	}
	if err := json.Unmarshal(r.Body, out); err != nil {
		return fmt.Errorf("httpclient: decode response json: %w", err)
	}
	return nil
}

func (r *Response) BodyString() string {
	if r == nil {
		return ""
	}
	return strings.TrimSpace(string(r.Body))
}

func (r *Response) StatusOK() bool {
	return r != nil && r.StatusCode >= http.StatusOK && r.StatusCode < http.StatusMultipleChoices
}

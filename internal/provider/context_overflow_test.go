package provider

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsContextOverflow(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain error", errors.New("context length exceeded"), false},
		{"wrong status 500", &APIError{StatusCode: 500, Body: "maximum context length"}, false},
		{"wrong status 200", &APIError{StatusCode: 200, Body: "context window"}, false},
		{"4xx no marker", &APIError{StatusCode: 400, Body: "invalid api key"}, false},
		{"400 in body", &APIError{StatusCode: 400, Body: "This model's maximum context length is 8192 tokens"}, true},
		{"400 in message", &APIError{StatusCode: 400, Message: "prompt is too long"}, true},
		{"case-insensitive", &APIError{StatusCode: 400, Body: "CONTEXT_LENGTH_EXCEEDED"}, true},
		{"429 too many tokens", &APIError{StatusCode: 429, Message: "too many tokens in request"}, true},
		{"wrapped api error", fmt.Errorf("call failed: %w", &APIError{StatusCode: 400, Body: "reduce the length of the messages"}), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsContextOverflow(tc.err); got != tc.want {
				t.Errorf("IsContextOverflow(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

package agent

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/fastclaw-ai/fastclaw/internal/provider"
)

func TestTerminationForModelErrorUnsupportedImageInput(t *testing.T) {
	err := &provider.APIError{
		StatusCode: http.StatusBadRequest,
		Body:       `{"error":{"code":"InvalidParameter","message":"Model do not support image input.","param":"image_url","type":"BadRequest"}}`,
	}

	reason, content, message := terminationForModelError(context.Background(), err, "fallback")

	if reason != TurnTerminationReasonLLMError {
		t.Fatalf("reason = %q, want %q", reason, TurnTerminationReasonLLMError)
	}
	if content != unsupportedImageInputTerminationContent() {
		t.Fatalf("content = %q, want unsupported image input message", content)
	}
	if message != err.Error() {
		t.Fatalf("message = %q, want original error", message)
	}
}

func TestUnsupportedImageInputErrorRequiresImageAndUnsupportedSignals(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "image url unsupported",
			err:  &provider.APIError{StatusCode: http.StatusBadRequest, Body: "image_url is not supported by this model"},
			want: true,
		},
		{
			name: "image url unsupported without api error",
			err:  fmt.Errorf("API error 400: image_url is not supported by this model"),
			want: false,
		},
		{
			name: "generic bad request",
			err:  &provider.APIError{StatusCode: http.StatusBadRequest, Body: "invalid request"},
			want: false,
		},
		{
			name: "server error unsupported image",
			err:  &provider.APIError{StatusCode: http.StatusInternalServerError, Body: "image_url is not supported by this model"},
			want: false,
		},
		{
			name: "image url malformed but not unsupported",
			err:  &provider.APIError{StatusCode: http.StatusBadRequest, Body: "image_url is malformed"},
			want: false,
		},
		{
			name: "unsupported non image feature",
			err:  &provider.APIError{StatusCode: http.StatusBadRequest, Body: "audio input is unsupported"},
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isUnsupportedImageInputError(tt.err); got != tt.want {
				t.Fatalf("isUnsupportedImageInputError(%q) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

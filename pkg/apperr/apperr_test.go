package apperr

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func TestHTTPClassification(t *testing.T) {
	cases := []struct {
		code int
		want ErrorKind
	}{
		{401, ErrAuthentication},
		{403, ErrForbidden},
		{408, ErrTimeout},
		{429, ErrRateLimited},
		{500, ErrServer},
		{503, ErrServer},
		{400, ErrContract},
	}
	for _, tc := range cases {
		ce := HTTP("CHZZK", tc.code)
		if ce.Kind != tc.want {
			t.Fatalf("HTTP(%d).Kind = %q, want %q", tc.code, ce.Kind, tc.want)
		}
	}
}

func TestClassifyRequest(t *testing.T) {
	if got := ClassifyRequest("CHZZK", nil, context.Background()); got != nil {
		t.Fatalf("ClassifyRequest(nil) = %v, want nil", got)
	}
	existing := New(ErrRateLimited, "limited", nil)
	if got := ClassifyRequest("CHZZK", existing, context.Background()); got != existing {
		t.Fatalf("expected existing CollectionError to pass through")
	}
	if got := ClassifyRequest("CHZZK", context.DeadlineExceeded, context.Background()); got.Kind != ErrTimeout || !got.Kind.CanRetryImmediately() {
		t.Fatalf("expected retryable Timeout, got %+v", got)
	}
	var dst map[string]any
	synErr := json.Unmarshal([]byte("{"), &dst)
	if got := ClassifyRequest("CHZZK", synErr, context.Background()); got.Kind != ErrContract || got.Kind.CanRetryImmediately() {
		t.Fatalf("expected non-retryable Contract, got %+v", got)
	}
	if got := ClassifyRequest("CHZZK", errors.New("boom"), context.Background()); got.Kind != ErrNetwork {
		t.Fatalf("expected Network, got %+v", got)
	}
}

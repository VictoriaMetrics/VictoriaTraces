package jaeger

import (
	"context"
	"net/http/httptest"
	"net/url"
	"testing"
)

// Check that regex filters for span.kind and error map to their stored codes.
func TestParseJaegerSpanKindRegex(t *testing.T) {
	params := url.Values{}
	params.Set("service", "local-smoke-test")
	params.Set("tags", `{"span.kind":"~server","error":"~tr.*"}`)
	req := httptest.NewRequest("GET", "/?"+params.Encode(), nil)

	got, err := parseJaegerTraceQueryParam(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got.Attributes["kind"] != "~^(2)$" {
		t.Errorf("kind filter = %q; want %q", got.Attributes["kind"], "~^(2)$")
	}

	if filter := got.Attributes["status_code"]; filter != "~^(2)$" {
		t.Errorf("error filter = %q; want %q", filter, "~^(2)$")
	}

}

// Check a regex with multiple span kinds.
// Example: ~server|client ->  ~^(2|3)$
func TestParseJaegerSpanKindRegexMultiple(t *testing.T) {
	params := url.Values{}
	params.Set("service", "local-smoke-test")
	params.Set("tags", `{"span.kind":"~server|client"}`)

	req := httptest.NewRequest("GET", "/?"+params.Encode(), nil)

	got, err := parseJaegerTraceQueryParam(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	filter := got.Attributes["kind"]
	if filter != "~^(2|3)$" {
		t.Errorf("kind filter = %q; want codes 2 and 3", filter)
	}
}

// Test a regex that matches no span kinds.
// Example: ~does-not-exist -> ~a^
func TestParseJaegerSpanKindRegexNoMatch(t *testing.T) {
	params := url.Values{}
	params.Set("service", "local-smoke-test")
	params.Set("tags", `{"span.kind":"~does-not-exist"}`)

	req := httptest.NewRequest("GET", "/?"+params.Encode(), nil)

	got, err := parseJaegerTraceQueryParam(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got.Attributes["kind"] != "~a^" {
		t.Errorf("kind filter = %q; want %q", got.Attributes["kind"], "~a^")
	}
}

// Test that an invalid regex returns an error.
// Example: ~[ -> error
func TestParseJaegerSpanKindRegexInvalid(t *testing.T) {
	params := url.Values{}
	params.Set("service", "local-smoke-test")
	params.Set("tags", `{"span.kind":"~["}`)

	req := httptest.NewRequest("GET", "/?"+params.Encode(), nil)

	_, err := parseJaegerTraceQueryParam(context.Background(), req)
	if err == nil {
		t.Fatal("expected an error for an invalid regex")
	}
}

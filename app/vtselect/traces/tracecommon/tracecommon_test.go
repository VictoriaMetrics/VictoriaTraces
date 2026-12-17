package tracecommon

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestGetStringSliceFromRequest_Success(t *testing.T) {
	f := func(method, target, body string, resultExpected []string) {
		t.Helper()

		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		result, err := getStringSliceFromRequest(r, "hidden_fields_filters")
		if err != nil {
			t.Fatalf("unexpected error in getStringSliceFromRequest: %s", err)
		}
		if !reflect.DeepEqual(result, resultExpected) {
			t.Fatalf("unexpected result\ngot\n%v\nwant\n%v", result, resultExpected)
		}
	}

	f(http.MethodGet, "/select/jaeger/api/traces/123", "", nil)
	f(http.MethodGet, "/select/jaeger/api/traces/123?hidden_fields_filters=", "", nil)
	f(http.MethodGet, "/select/jaeger/api/traces/123?hidden_fields_filters=a,b", "", []string{"a", "b"})
	f(http.MethodGet, `/select/jaeger/api/traces/123?hidden_fields_filters=["a","b"]`, "", []string{"a", "b"})
	f(http.MethodGet, `/select/jaeger/api/traces/123?hidden_fields_filters=a,b&hidden_fields_filters=["c","d"]`, "", []string{"a", "b", "c", "d"})

	// POST form body must not override or drop query args added by vmauth.
	f(http.MethodPost, "/select/jaeger/api/traces/123?hidden_fields_filters=span_attr:secret_attr", "hidden_fields_filters=", []string{"span_attr:secret_attr"})
	f(http.MethodPost, "/select/jaeger/api/traces/123?hidden_fields_filters=span_attr:secret_attr", "hidden_fields_filters=span_attr:client_attr", []string{"span_attr:client_attr", "span_attr:secret_attr"})
}

func TestGetStringSliceFromRequest_Failure(t *testing.T) {
	f := func(method, target, body string) {
		t.Helper()

		r := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		_, err := getStringSliceFromRequest(r, "hidden_fields_filters")
		if err == nil {
			t.Fatalf("expecting non-nil error")
		}
	}

	f(http.MethodGet, "/select/jaeger/api/traces/123?hidden_fields_filters=[invalid", "")
	f(http.MethodPost, "/select/jaeger/api/traces/123?hidden_fields_filters=span_attr:secret_attr", "hidden_fields_filters=[invalid")
}

func TestGetCommonParams_HiddenFieldsFiltersNotOverriddenByBody(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/select/jaeger/api/traces/123?hidden_fields_filters=span_attr:secret_attr", strings.NewReader("hidden_fields_filters="))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	cp, err := GetCommonParams(r)
	if err != nil {
		t.Fatalf("unexpected error in GetCommonParams: %s", err)
	}
	expected := []string{"span_attr:secret_attr"}
	if !reflect.DeepEqual(cp.HiddenFieldsFilters, expected) {
		t.Fatalf("unexpected HiddenFieldsFilters\ngot\n%v\nwant\n%v", cp.HiddenFieldsFilters, expected)
	}
}

package logsql

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestParseExtraFilters_Success(t *testing.T) {
	f := func(s, resultExpected string) {
		t.Helper()

		f, err := parseExtraFilters(s)
		if err != nil {
			t.Fatalf("unexpected error in parseExtraFilters: %s", err)
		}
		result := f.String()
		if result != resultExpected {
			t.Fatalf("unexpected result\ngot\n%s\nwant\n%s", result, resultExpected)
		}
	}

	f("", "")

	// JSON string
	f(`{"foo":"bar"}`, `foo:=bar`)
	f(`{"foo":["bar","baz"]}`, `foo:in(bar,baz)`)
	f(`{"z":"=b ","c":["d","e,"],"a":[],"_msg":"x"}`, `z:="=b " c:in(d,"e,") =x`)

	// LogsQL filter
	f(`foobar`, `foobar`)
	f(`foo:bar`, `foo:bar`)
	f(`foo:(bar or baz) error _time:5m {"foo"=bar,baz="z"}`, `{foo="bar",baz="z"} (foo:bar or foo:baz) error _time:5m`)
}

func TestParseExtraFilters_Failure(t *testing.T) {
	f := func(s string) {
		t.Helper()

		_, err := parseExtraFilters(s)
		if err == nil {
			t.Fatalf("expecting non-nil error")
		}
	}

	// Invalid JSON
	f(`{"foo"}`)
	f(`[1,2]`)
	f(`{"foo":[1]}`)

	// Invalid LogsQL filter
	f(`foo:(bar`)

	// excess pipe
	f(`foo | count()`)
}

func TestParseExtraStreamFilters_Success(t *testing.T) {
	f := func(s, resultExpected string) {
		t.Helper()

		f, err := parseExtraStreamFilters(s)
		if err != nil {
			t.Fatalf("unexpected error in parseExtraStreamFilters: %s", err)
		}
		result := f.String()
		if result != resultExpected {
			t.Fatalf("unexpected result;\ngot\n%s\nwant\n%s", result, resultExpected)
		}
	}

	f("", "")

	// JSON string
	f(`{"foo":"bar"}`, `{foo="bar"}`)
	f(`{"foo":["bar","baz"]}`, `{foo=~"bar|baz"}`)
	f(`{"z":"b","c":["d","e|\""],"a":[],"_msg":"x"}`, `{z="b",c=~"d|e\\|\"",_msg="x"}`)

	// LogsQL filter
	f(`foobar`, `foobar`)
	f(`foo:bar`, `foo:bar`)
	f(`foo:(bar or baz) error _time:5m {"foo"=bar,baz="z"}`, `{foo="bar",baz="z"} (foo:bar or foo:baz) error _time:5m`)
}

func TestParseExtraStreamFilters_Failure(t *testing.T) {
	f := func(s string) {
		t.Helper()

		_, err := parseExtraStreamFilters(s)
		if err == nil {
			t.Fatalf("expecting non-nil error")
		}
	}

	// Invalid JSON
	f(`{"foo"}`)
	f(`[1,2]`)
	f(`{"foo":[1]}`)

	// Invalid LogsQL filter
	f(`foo:(bar`)

	// excess pipe
	f(`foo | count()`)
}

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

	f(http.MethodGet, "/select/logsql/query?query=*", "", nil)
	f(http.MethodGet, "/select/logsql/query?hidden_fields_filters=", "", nil)
	f(http.MethodGet, "/select/logsql/query?hidden_fields_filters=a,b", "", []string{"a", "b"})
	f(http.MethodGet, `/select/logsql/query?hidden_fields_filters=["a","b"]`, "", []string{"a", "b"})
	f(http.MethodGet, `/select/logsql/query?hidden_fields_filters=a,b&hidden_fields_filters=["c","d"]`, "", []string{"a", "b", "c", "d"})

	// POST form body must not override or drop query args added by vmauth.
	f(http.MethodPost, "/select/logsql/query?hidden_fields_filters=span_attr:secret_attr", "hidden_fields_filters=", []string{"span_attr:secret_attr"})
	f(http.MethodPost, "/select/logsql/query?hidden_fields_filters=span_attr:secret_attr", "hidden_fields_filters=span_attr:client_attr", []string{"span_attr:client_attr", "span_attr:secret_attr"})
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

	f(http.MethodGet, "/select/logsql/query?hidden_fields_filters=[invalid", "")
	f(http.MethodPost, "/select/logsql/query?hidden_fields_filters=span_attr:secret_attr", "hidden_fields_filters=[invalid")
}

package tests

import (
	"net"
	"net/http"
	"os"
	"testing"

	at "github.com/VictoriaMetrics/VictoriaTraces/apptest"
)

// TestQueryUnavailableStorageNode checks that the Jaeger and Tempo query APIs return
// status code 502 when a -storageNode cannot be reached, the same as LogsQL querying APIs.
//
// Previously the storage error was wrapped with %s, so the status code was lost
// and the APIs returned 400. Load balancers in front of independent clusters,
// such as vmauth with retry_status_codes, couldn't tell such an error from a bad query
// and didn't retry it at another cluster.
func TestQueryUnavailableStorageNode(t *testing.T) {
	os.RemoveAll(t.Name())

	tc := at.NewTestCase(t)
	defer tc.Stop()

	// Reserve a free port and close the listener, so every request to the storage node fails to connect.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("cannot reserve a port for the unavailable storage node: %s", err)
	}
	storageNode := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("cannot close the listener at %s: %s", storageNode, err)
	}

	sut := tc.MustStartVtselect("vtselect", []string{storageNode}, nil)
	cli := tc.Client()
	baseURL := "http://" + sut.HTTPAddr()

	f := func(path string) {
		t.Helper()

		body, statusCode := cli.Get(t, baseURL+path)
		if statusCode != http.StatusBadGateway {
			t.Errorf("unexpected status code for GET %s; got %d; want %d; response: %q",
				path, statusCode, http.StatusBadGateway, body)
		}
	}

	// Jaeger query APIs
	f("/select/jaeger/api/services")
	f("/select/jaeger/api/services/foo/operations")
	f("/select/jaeger/api/traces?service=foo")
	f("/select/jaeger/api/traces/0123456789abcdef0123456789abcdef")
	f("/select/jaeger/api/dependencies?endTs=1700000000000&lookback=3600000")

	// Tempo query APIs
	f("/select/tempo/api/search?q=%7B%7D")
	f("/select/tempo/api/v2/search/tags")
	f("/select/tempo/api/v2/search/tags?scope=span")
	f("/select/tempo/api/v2/search/tag/resource.service.name/values")
	f("/select/tempo/api/traces/0123456789abcdef0123456789abcdef")
	f("/select/tempo/api/v2/traces/0123456789abcdef0123456789abcdef")
	f("/select/tempo/api/metrics/query_range?q=%7B%7D%20%7C%20rate()")
}

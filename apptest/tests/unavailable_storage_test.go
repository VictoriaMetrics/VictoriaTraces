package tests

import (
	"net/http"
	"os"
	"testing"

	at "github.com/VictoriaMetrics/VictoriaTraces/apptest"
)

// TestSingleQueryUnavailableStorageNode checks that the Jaeger and Tempo query APIs return
// status code 502 when a -storageNode cannot be reached, the same as LogsQL querying APIs.
//
// Previously the storage error was wrapped with %s, so the status code was lost
// and the APIs returned 400. Load balancers in front of independent clusters,
// such as vmauth with retry_status_codes, couldn't tell such an error from a bad query
// and didn't retry it at another cluster.
func TestSingleQueryUnavailableStorageNode(t *testing.T) {
	os.RemoveAll(t.Name())

	tc := at.NewTestCase(t)
	defer tc.Stop()

	// Nothing listens at port 1, so every request to the storage node fails to connect.
	sut := tc.MustStartVtselect("vtselect", []string{"127.0.0.1:1"}, nil)
	cli := tc.Client()
	baseURL := "http://" + sut.HTTPAddr()

	f := func(path string) {
		t.Helper()

		body, statusCode := cli.Get(t, baseURL+path)
		if statusCode != http.StatusBadGateway {
			t.Fatalf("unexpected status code for GET %s; got %d; want %d; response: %q",
				path, statusCode, http.StatusBadGateway, body)
		}
	}

	f("/select/jaeger/api/services")
	f("/select/jaeger/api/services/foo/operations")
	f("/select/jaeger/api/traces?service=foo")
	f("/select/jaeger/api/traces/0123456789abcdef0123456789abcdef")
	f("/select/tempo/api/search?q=%7B%7D")
	f("/select/tempo/api/v2/traces/0123456789abcdef0123456789abcdef")
}

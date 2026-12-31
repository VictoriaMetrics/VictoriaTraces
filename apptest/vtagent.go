package apptest

import (
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
)

// Vtagent holds the state of a vtagent app and provides vtagent-specific functions
// Vtsingle holds the state of a Vtsingle app and provides Vtsingle-specific
// functions.
type Vtagent struct {
	*app
	*ServesMetrics

	remoteStoragesCount int
	httpListenAddr      string

	otlpTracesURL     string
	otlpGRPCTracesURL string
}

// StartVtagent starts an instance of Vtagent with the given flags.
// It also sets the default flags and populates the app instance state with
// values extracted from the application log (such as httpListenAddr).
func StartVtagent(instance string, remoteWriteURLs, flags, env []string, cli *Client) (*Vtagent, error) {
	app, stderrExtracts, err := startApp(instance, "../../bin/vtagent-race", flags, &appOptions{
		env: env,
		defaultFlags: map[string]string{
			"-httpListenAddr":            "127.0.0.1:0",
			"-otlpGRPCListenAddr":        "127.0.0.1:0",
			"-otlpGRPC.tls":              "false",
			"-remoteWrite.url":           strings.Join(remoteWriteURLs, ","),
			"-remoteWrite.tmpDataPath":   fmt.Sprintf("%s/%s-%d", os.TempDir(), instance, time.Now().UnixNano()),
			"-remoteWrite.flushInterval": "10ms",
			"-remoteWrite.showURL":       "true",
		},
		extractREs: []*regexp.Regexp{
			httpListenAddrRE,
			gRPCListenAddrRE,
		},
	})
	if err != nil {
		return nil, err
	}

	return &Vtagent{
		app: app,
		ServesMetrics: &ServesMetrics{
			metricsURL: fmt.Sprintf("http://%s/metrics", stderrExtracts[0]),
			cli:        cli,
		},

		remoteStoragesCount: len(remoteWriteURLs),
		httpListenAddr:      stderrExtracts[0],
		otlpTracesURL:       fmt.Sprintf("http://%s/insert/opentelemetry/v1/traces", stderrExtracts[0]),
		otlpGRPCTracesURL:   fmt.Sprintf("http://%s/opentelemetry.proto.collector.trace.v1.TraceService/Export", stderrExtracts[1]),
	}, nil
}

// OTLPHTTPExportTraces is a test helper function that exports OTLP trace data
// by sending an HTTP POST request to /insert/opentelemetry/v1/traces
// Vtagent endpoint.
func (app *Vtagent) OTLPHTTPExportTraces(t *testing.T, request *otelpb.ExportTraceServiceRequest, opts QueryOpts) {
	t.Helper()

	pbData := request.MarshalProtobuf(nil)
	app.OTLPHTTPExportRawTraces(t, pbData, opts)
}

// OTLPgRPCExportTraces is a test helper function that exports OTLP trace data
// by sending an `Export` gRPC call to a TraceService provider (Vtagent).
func (app *Vtagent) OTLPgRPCExportTraces(t *testing.T, request *otelpb.ExportTraceServiceRequest, opts QueryOpts) {
	t.Helper()

	pbData := request.MarshalProtobuf(nil)
	app.OTLPgRPCExportRawTraces(t, pbData, opts)
}

// OTLPgRPCExportRawTraces is a test helper function that exports raw OTLP trace data in []byte
// by sending an `Export` gRPC call to a TraceService provider (Vtagent).
func (app *Vtagent) OTLPgRPCExportRawTraces(t *testing.T, data []byte, opts QueryOpts) {
	t.Helper()

	req := NewGRPCRequest(t, app.otlpGRPCTracesURL, data, opts)

	// must use a http2 client
	resp, err := GetHTTP2Client().Do(req)
	if err != nil {
		t.Fatalf("could not send gRPC request: %s", err)
	}
	// trailers are available only after the body is read.
	_ = readAllAndClose(t, resp.Body)

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status code; got %d; want %d", resp.StatusCode, http.StatusOK)
	}
	if status := resp.Trailer.Get("grpc-status"); status != "0" {
		t.Fatalf("unexpected grpc-status; got %q; want %q; grpc-message: %q", status, "0", resp.Trailer.Get("grpc-message"))
	}
}

// OTLPHTTPExportRawTraces is a test helper function that exports raw OTLP trace data in []byte
// by sending an HTTP POST request to /insert/opentelemetry/v1/traces
// Vtagent endpoint.
func (app *Vtagent) OTLPHTTPExportRawTraces(t *testing.T, data []byte, opts QueryOpts) {
	t.Helper()

	contentType := "application/x-protobuf"
	if opts.HTTPHeaders != nil && opts.HTTPHeaders["Content-Type"] != "" {
		contentType = opts.HTTPHeaders["Content-Type"]
	}

	body, code := app.cli.Post(t, app.otlpTracesURL, contentType, data)
	if code != 200 {
		t.Fatalf("got %d, expected 200. body: %s", code, body)
	}
}

package apptest

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"testing"
	"time"

	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
)

// Vtsingle holds the state of a Vtsingle app and provides Vtsingle-specific
// functions.
type Vtsingle struct {
	*app
	*ServesMetrics

	storageDataPath string
	httpListenAddr  string

	forceFlushURL string
	forceMergeURL string

	jaegerAPIServicesURL     string
	jaegerAPIOperationsURL   string
	jaegerAPITracesURL       string
	jaegerAPITraceURL        string
	jaegerAPIDependenciesURL string

	tempoAPISearchURL            string
	tempoAPIMetricsQueryRangeURL string

	logsQLQueryURL string

	otlpTracesURL     string
	otlpGRPCTracesURL string
}

// StartVtsingle starts an instance of Vtsingle with the given flags and extra
// environment variables. It also sets the default flags and populates the app
// instance state with runtime values extracted from the application log (such
// as httpListenAddr).
func StartVtsingle(instance string, flags, env []string, cli *Client) (*Vtsingle, error) {
	app, stderrExtracts, err := startApp(instance, "../../bin/victoria-traces-race", flags, &appOptions{
		env: env,
		defaultFlags: map[string]string{
			"-storageDataPath":           fmt.Sprintf("%s/%s-%d", os.TempDir(), instance, time.Now().UnixNano()),
			"-httpListenAddr":            "127.0.0.1:0",
			"-otlpGRPCListenAddr":        "127.0.0.1:0",
			"-otlpGRPC.tls":              "false",
			"-insert.indexFlushInterval": "2s",
			"-search.latencyOffset":      "2s",
		},
		extractREs: []*regexp.Regexp{
			logsStorageDataPathRE,
			httpListenAddrRE,
			gRPCListenAddrRE,
		},
	})
	if err != nil {
		return nil, err
	}

	return &Vtsingle{
		app: app,
		ServesMetrics: &ServesMetrics{
			metricsURL: fmt.Sprintf("http://%s/metrics", stderrExtracts[1]),
			cli:        cli,
		},
		storageDataPath: stderrExtracts[0],
		httpListenAddr:  stderrExtracts[1],

		forceFlushURL: fmt.Sprintf("http://%s/internal/force_flush", stderrExtracts[1]),
		forceMergeURL: fmt.Sprintf("http://%s/internal/force_merge", stderrExtracts[1]),

		jaegerAPIServicesURL:     fmt.Sprintf("http://%s/select/jaeger/api/services", stderrExtracts[1]),
		jaegerAPIOperationsURL:   fmt.Sprintf("http://%s/select/jaeger/api/services/%%s/operations", stderrExtracts[1]),
		jaegerAPITracesURL:       fmt.Sprintf("http://%s/select/jaeger/api/traces", stderrExtracts[1]),
		jaegerAPITraceURL:        fmt.Sprintf("http://%s/select/jaeger/api/traces/%%s", stderrExtracts[1]),
		jaegerAPIDependenciesURL: fmt.Sprintf("http://%s/select/jaeger/api/dependencies", stderrExtracts[1]),

		tempoAPISearchURL:            fmt.Sprintf("http://%s/select/tempo/api/search", stderrExtracts[1]),
		tempoAPIMetricsQueryRangeURL: fmt.Sprintf("http://%s/select/tempo/api/metrics/query_range", stderrExtracts[1]),

		logsQLQueryURL: fmt.Sprintf("http://%s/select/logsql/query", stderrExtracts[1]),

		otlpTracesURL:     fmt.Sprintf("http://%s/insert/opentelemetry/v1/traces", stderrExtracts[1]),
		otlpGRPCTracesURL: fmt.Sprintf("http://%s/opentelemetry.proto.collector.trace.v1.TraceService/Export", stderrExtracts[2]),
	}, nil
}

// ForceFlush is a test helper function that forces the flushing of inserted
// data, so it becomes available for searching immediately.
func (app *Vtsingle) ForceFlush(t *testing.T) {
	t.Helper()

	_, statusCode := app.cli.Post(t, app.forceFlushURL, "", nil)
	if statusCode != http.StatusOK {
		t.Fatalf("unexpected status code: got %d, want %d", statusCode, http.StatusOK)
	}
}

// ForceMerge is a test helper function that forces the merging of parts.
func (app *Vtsingle) ForceMerge(t *testing.T) {
	t.Helper()

	_, statusCode := app.cli.Post(t, app.forceMergeURL, "", nil)
	if statusCode != http.StatusOK {
		t.Fatalf("unexpected status code: got %d, want %d", statusCode, http.StatusOK)
	}
}

// JaegerAPIServices is a test helper function that queries for service list
// by sending an HTTP GET request to /select/jaeger/api/services
// Vtsingle endpoint.
func (app *Vtsingle) JaegerAPIServices(t *testing.T, opts QueryOpts) *JaegerAPIServicesResponse {
	t.Helper()

	res, _ := app.cli.Get(t, app.jaegerAPIServicesURL+"?"+opts.asURLValues().Encode())
	return NewJaegerAPIServicesResponse(t, res)
}

// JaegerAPIOperations is a test helper function that queries for operation list of a service
// by sending an HTTP GET request to /select/jaeger/api/services/<service_name>/operations
// Vtsingle endpoint.
func (app *Vtsingle) JaegerAPIOperations(t *testing.T, serviceName string, opts QueryOpts) *JaegerAPIOperationsResponse {
	t.Helper()

	url := fmt.Sprintf(app.jaegerAPIOperationsURL, serviceName) + "?" + opts.asURLValues().Encode()
	res, _ := app.cli.Get(t, url)
	return NewJaegerAPIOperationsResponse(t, res)
}

// JaegerAPITraces is a test helper function that queries for traces with filter conditions
// by sending an HTTP GET request to /select/jaeger/api/traces Vtsingle endpoint.
func (app *Vtsingle) JaegerAPITraces(t *testing.T, param JaegerQueryParam, opts QueryOpts) *JaegerAPITracesResponse {
	t.Helper()

	paramsEnc := "?"
	values := opts.asURLValues()
	if len(values) > 0 {
		paramsEnc += values.Encode() + "&"
	}
	uv := param.asURLValues()
	if len(uv) > 0 {
		paramsEnc += uv.Encode()
	}
	res, _ := app.cli.Get(t, app.jaegerAPITracesURL+paramsEnc)
	return NewJaegerAPITracesResponse(t, res)
}

// JaegerAPITrace is a test helper function that queries for a single trace with trace_id
// by sending an HTTP GET request to /select/jaeger/api/traces/<trace_id>
// Vtsingle endpoint.
func (app *Vtsingle) JaegerAPITrace(t *testing.T, traceID string, opts QueryOpts) *JaegerAPITraceResponse {
	t.Helper()

	url := fmt.Sprintf(app.jaegerAPITraceURL, traceID)
	res, _ := app.cli.Get(t, url+"?"+opts.asURLValues().Encode())
	return NewJaegerAPITraceResponse(t, res)
}

// TempoAPISearch is a test helper function that searches for traces with a TraceQL query
// by sending an HTTP GET request to /select/tempo/api/search Vtsingle endpoint.
func (app *Vtsingle) TempoAPISearch(t *testing.T, q string, start, end time.Time) *TempoAPISearchResponse {
	t.Helper()

	uv := url.Values{
		"q":     {q},
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
	}
	res, _ := app.cli.Get(t, app.tempoAPISearchURL+"?"+uv.Encode())
	return NewTempoAPISearchResponse(t, res)
}

// TempoAPIMetricsQueryRange is a test helper function that executes TraceQL metrics query
// by sending an HTTP GET request to /select/tempo/api/metrics/query_range Vtsingle endpoint.
func (app *Vtsingle) TempoAPIMetricsQueryRange(t *testing.T, q string, start, end time.Time, step string) *TempoAPIMetricsQueryRangeResponse {
	t.Helper()

	uv := url.Values{
		"q":     {q},
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {step},
	}
	res, _ := app.cli.Get(t, app.tempoAPIMetricsQueryRangeURL+"?"+uv.Encode())
	return NewTempoAPIMetricsQueryRangeResponse(t, res)
}

// JaegerAPIDependencies is a test helper function that queries for the dependencies.
// This method is not implemented in Vtsingle and this test is no-op for now.
func (app *Vtsingle) JaegerAPIDependencies(t *testing.T, param JaegerDependenciesParam, opts QueryOpts) *JaegerAPIDependenciesResponse {
	t.Helper()

	paramsEnc := "?"
	values := opts.asURLValues()
	if len(values) > 0 {
		paramsEnc += values.Encode() + "&"
	}
	uv := param.asURLValues()
	if len(uv) > 0 {
		paramsEnc += uv.Encode()
	}
	res, _ := app.cli.Get(t, app.jaegerAPIDependenciesURL+paramsEnc)
	return NewJaegerAPIDependenciesResponse(t, res)
}

func (app *Vtsingle) LogsQLQuery(t *testing.T, LogsQL string, opts QueryOpts) *LogsQLQueryResponse {
	t.Helper()

	q := url.Values{}
	q.Add("query", LogsQL)

	if opts.Limit != "" {
		q.Add("limit", opts.Limit)
	}
	if opts.Start != "" {
		q.Add("start", opts.Start)
	}
	if opts.End != "" {
		q.Add("end", opts.End)
	}
	res, statusCode := app.cli.Post(t, app.logsQLQueryURL, "application/x-www-form-urlencoded", []byte(q.Encode()))
	if statusCode != http.StatusOK {
		t.Fatalf("unexpected status code from %s: %d; want %d", app.logsQLQueryURL, statusCode, http.StatusOK)
	}
	return NewLogsQLQueryResponse(t, res)
}

// OTLPHTTPExportTraces is a test helper function that exports OTLP trace data
// by sending an HTTP POST request to /insert/opentelemetry/v1/traces
// Vtsingle endpoint.
func (app *Vtsingle) OTLPHTTPExportTraces(t *testing.T, request *otelpb.ExportTraceServiceRequest, opts QueryOpts) {
	t.Helper()

	pbData := request.MarshalProtobuf(nil)
	app.OTLPHTTPExportRawTraces(t, pbData, opts)
}

// OTLPgRPCExportTraces is a test helper function that exports OTLP trace data
// by sending an `Export` gRPC call to a TraceService provider (Vtsingle).
func (app *Vtsingle) OTLPgRPCExportTraces(t *testing.T, request *otelpb.ExportTraceServiceRequest, opts QueryOpts) {
	t.Helper()

	pbData := request.MarshalProtobuf(nil)
	app.OTLPgRPCExportRawTraces(t, pbData, opts)
}

// OTLPgRPCExportRawTraces is a test helper function that exports raw OTLP trace data in []byte
// by sending an `Export` gRPC call to a TraceService provider (Vtsingle).
func (app *Vtsingle) OTLPgRPCExportRawTraces(t *testing.T, data []byte, opts QueryOpts) {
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
// Vtsingle endpoint.
func (app *Vtsingle) OTLPHTTPExportRawTraces(t *testing.T, data []byte, opts QueryOpts) {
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

// HTTPAddr returns the address at which the vtstorage process is listening
// for http connections.
func (app *Vtsingle) HTTPAddr() string {
	return app.httpListenAddr
}

// String returns the string representation of the Vtsingle app state.
func (app *Vtsingle) String() string {
	return fmt.Sprintf("{app: %s storageDataPath: %q httpListenAddr: %q}", []any{
		app.app, app.storageDataPath, app.httpListenAddr}...)
}

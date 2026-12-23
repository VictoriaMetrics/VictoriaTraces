package tests

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"os"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/VictoriaMetrics/VictoriaMetrics/lib/fs"
	"github.com/VictoriaMetrics/VictoriaTraces/app/vtselect/traces/query"
	at "github.com/VictoriaMetrics/VictoriaTraces/apptest"
	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
)

// TestSingleOTLPIngestionJaegerQuery test data ingestion of `/insert/opentelemetry/v1/traces` API
// and queries of various `/select/jaeger/api/*` APIs for vt-single.
func TestSingleOTLPIngestionJaegerQuery(t *testing.T) {
	fs.MustRemoveDir(t.Name())

	tc := at.NewTestCase(t)
	defer tc.Stop()

	sut := tc.MustStartDefaultVtsingle()

	testOTLPIngestionJaegerQuery(tc, sut)
}

func testOTLPIngestionJaegerQuery(tc *at.TestCase, sut at.VictoriaTracesWriteQuerier) {
	t := tc.T()

	req, assertFunc := getDefaultIngestRequestAndAssertFunc(tc, sut)

	// ingest data via /insert/opentelemetry/v1/traces
	sut.OTLPHTTPExportTraces(t, req, at.QueryOpts{})
	sut.ForceFlush(t)
	time.Sleep(2 * time.Second) // index will be created after -insert.indexFlushInterval (2s in integration test)

	// verify
	assertFunc()
}

// TestSingleOTLPgRPCIngestionJaegerQuery test data ingestion of OTLP/gRPC Export method which provided by vt-single,
// and queries of various `/select/jaeger/api/*` APIs from vt-single.
func TestSingleOTLPgRPCIngestionJaegerQuery(t *testing.T) {
	os.RemoveAll(t.Name())

	tc := at.NewTestCase(t)

	defer tc.Stop()

	sut := tc.MustStartDefaultVtsingle()

	testOTLPgRPCIngestionJaegerQuery(tc, sut)
}

func testOTLPgRPCIngestionJaegerQuery(tc *at.TestCase, sut at.VictoriaTracesWriteQuerier) {
	t := tc.T()

	req, assertFunc := getDefaultIngestRequestAndAssertFunc(tc, sut)

	// ingest data via /insert/opentelemetry/v1/traces
	sut.OTLPgRPCExportTraces(t, req, at.QueryOpts{})
	sut.ForceFlush(t)
	time.Sleep(2 * time.Second) // index will be created after -insert.indexFlushInterval (2s in integration test)

	// verify
	assertFunc()
}

// TestSingleOTLPgRPCGzipIngestion verifies that vt-single accepts both uncompressed and compressed messages
// in OTLP/gRPC requests with `grpc-encoding: gzip`.
//
// See https://github.com/VictoriaMetrics/VictoriaTraces/issues/329
func TestSingleOTLPgRPCGzipIngestion(t *testing.T) {
	fs.MustRemoveDir(t.Name())

	tc := at.NewTestCase(t)
	defer tc.Stop()

	sut := tc.MustStartDefaultVtsingle()

	reqs, assertFunc := getVtagentReqsAndVtsingleQueryFunc(tc, []at.JaegerQuerier{sut}, 2)
	exportGzipEncodedRequests(t, sut, reqs[0], reqs[1])
	waitForTraceIndex(tc, sut, len(reqs))

	assertFunc()
}

// waitForTraceIndex waits until the index for tracesCount traces is created at sut, so the traces become searchable.
func waitForTraceIndex(tc *at.TestCase, sut *at.Vtsingle, tracesCount int) {
	t := tc.T()
	t.Helper()

	tc.Assert(&at.AssertOptions{
		Msg: "unexpected number of indexed traces",
		Got: func() any {
			// use TryGetMetric instead of GetMetric, since the metric is missing until the first index flush.
			n, err := sut.TryGetMetric(t, `vt_rows_ingested_total{type="internalinsert_index"}`)
			if err != nil {
				t.Logf("cannot get the number of indexed traces: %s", err)
			}
			return int(n)
		},
		Want:    tracesCount,
		Retries: 20,
		Period:  500 * time.Millisecond,
		FailNow: true,
	})
	sut.ForceFlush(t)
}

// exportGzipEncodedRequests sends both requests over OTLP/gRPC with `grpc-encoding: gzip`.
// The uncompressed one is sent as is with Compressed-Flag=0, while the compressed one is gzipped and sent with Compressed-Flag=1.
func exportGzipEncodedRequests(t *testing.T, w at.OTLPTracesWriter, uncompressed, compressed *otelpb.ExportTraceServiceRequest) {
	t.Helper()

	opts := at.QueryOpts{
		HTTPHeaders: map[string]string{"grpc-encoding": "gzip"},
	}

	var bb bytes.Buffer
	zw := gzip.NewWriter(&bb)
	if _, err := zw.Write(compressed.MarshalProtobuf(nil)); err != nil {
		t.Fatalf("cannot compress request: %s", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("cannot compress request: %s", err)
	}
	w.OTLPgRPCExportRawTraces(t, bb.Bytes(), true, opts)

	w.OTLPgRPCExportRawTraces(t, uncompressed.MarshalProtobuf(nil), false, opts)
}

// getDefaultIngestRequestAndAssertFunc creates test data, returns it as `*otelpb.ExportTraceServiceRequest` and provides
// a assert function to verify the test data.
func getDefaultIngestRequestAndAssertFunc(tc *at.TestCase, sut at.VictoriaTracesWriteQuerier) (*otelpb.ExportTraceServiceRequest, func()) {
	t := tc.T()

	// prepare test data
	serviceName := "testKeyIngestQueryService"
	spanName := "testKeyIngestQuerySpan"
	traceID := "bda5886e99fffef35a847cb2d493fde0"
	spanID := "987654321"
	testTagValue := "testValue"
	testTag := []*otelpb.KeyValue{
		{
			Key: "testTag",
			Value: &otelpb.AnyValue{
				StringValue: &testTagValue,
			},
		},
	}
	assertTag := []at.Tag{
		{
			Key:   "testTag",
			Type:  "string",
			Value: "testValue",
		},
	}
	spanTime := time.Now()

	req := &otelpb.ExportTraceServiceRequest{
		ResourceSpans: []*otelpb.ResourceSpans{
			{
				Resource: otelpb.Resource{
					Attributes: []*otelpb.KeyValue{
						{
							Key: "service.name",
							Value: &otelpb.AnyValue{
								StringValue: &serviceName,
							},
						},
					},
				},
				ScopeSpans: []*otelpb.ScopeSpans{
					{
						Scope: otelpb.InstrumentationScope{
							Name:                   "testInstrumentation",
							Version:                "1.0",
							Attributes:             testTag,
							DroppedAttributesCount: 999,
						},
						Spans: []*otelpb.Span{
							{
								TraceID:           traceID,
								SpanID:            spanID,
								TraceState:        "trace_state",
								ParentSpanID:      spanID,
								Flags:             1,
								Name:              spanName,
								Kind:              otelpb.SpanKind(1),
								StartTimeUnixNano: uint64(spanTime.UnixNano()),
								EndTimeUnixNano:   uint64(spanTime.UnixNano()),
								Attributes:        testTag,
								Events: []*otelpb.SpanEvent{
									{
										TimeUnixNano: uint64(spanTime.UnixNano()),
										Name:         "test event",
										Attributes:   testTag,
									},
								},
								Links: []*otelpb.SpanLink{
									{
										TraceID:    traceID,
										SpanID:     spanID,
										TraceState: "trace_state",
										Attributes: testTag,
										Flags:      1,
									},
								},
								Status: otelpb.Status{
									Message: "success",
									Code:    0,
								},
							},
						},
					},
				},
			},
		},
	}

	expectTraceData := []at.TracesResponseData{
		{
			Processes: map[string]at.Process{"p1": {ServiceName: "testKeyIngestQueryService", Tags: []at.Tag{}}},
			Spans: []at.Span{
				{
					Duration: 0,
					TraceID:  traceID,
					SpanID:   hex.EncodeToString([]byte(spanID)),
					Logs: []at.Log{
						{
							Timestamp: spanTime.UnixMicro(),
							Fields: append(assertTag, at.Tag{
								Key:   "event",
								Type:  "string",
								Value: "test event",
							}),
						},
					},
					OperationName: spanName,
					ProcessID:     "p1",
					References: []at.Reference{
						{
							TraceID: traceID,
							SpanID:  hex.EncodeToString([]byte(spanID)),
							RefType: "FOLLOWS_FROM",
						},
					},
					StartTime: spanTime.UnixMicro(),
					Tags: []at.Tag{
						{Key: "span.kind", Type: "string", Value: "internal"},
						{Key: "scope_attr:testTag", Type: "string", Value: "testValue"},
						{Key: "otel.scope.name", Type: "string", Value: "testInstrumentation"},
						{Key: "otel.scope.version", Type: "string", Value: "1.0"},
						{Key: "testTag", Type: "string", Value: "testValue"},
						{Key: "error", Type: "string", Value: "unset"},
						{Key: "otel.status_description", Type: "string", Value: "success"},
						{Key: "w3c.tracestate", Type: "string", Value: "trace_state"},
					},
				},
			},
			TraceID: traceID,
		},
	}

	assertFunc := func() {
		// check services via /select/jaeger/api/services
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected /select/jaeger/api/services response",
			Got: func() any {
				return sut.JaegerAPIServices(t, at.QueryOpts{})
			},
			Want: &at.JaegerAPIServicesResponse{
				Data: []string{serviceName},
			},
			CmpOpts: []cmp.Option{
				cmpopts.IgnoreFields(at.JaegerAPIServicesResponse{}, "Errors", "Limit", "Offset", "Total"),
			},
		})

		// check span name via /select/jaeger/api/services/*/operations
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected /select/jaeger/api/services/*/operations response",
			Got: func() any {
				return sut.JaegerAPIOperations(t, serviceName, at.QueryOpts{})
			},
			Want: &at.JaegerAPIOperationsResponse{
				Data: []string{spanName},
			},
			CmpOpts: []cmp.Option{
				cmpopts.IgnoreFields(at.JaegerAPIOperationsResponse{}, "Errors", "Limit", "Offset", "Total"),
			},
		})

		// check traces data via /select/jaeger/api/traces
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected /select/jaeger/api/traces response",
			Got: func() any {
				return sut.JaegerAPITraces(t, at.JaegerQueryParam{
					TraceQueryParam: query.TraceQueryParam{
						ServiceName:  serviceName,
						StartTimeMin: spanTime.Add(-10 * time.Minute),
						StartTimeMax: spanTime.Add(10 * time.Minute),
					},
				}, at.QueryOpts{})
			},
			Want: &at.JaegerAPITracesResponse{
				Data: expectTraceData,
			},
			CmpOpts: []cmp.Option{
				cmpopts.IgnoreFields(at.JaegerAPITracesResponse{}, "Errors", "Limit", "Offset", "Total"),
			},
		})

		// check single trace data via /select/jaeger/api/traces/<trace_id>
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected /select/jaeger/api/traces/<trace_id> response",
			Got: func() any {
				return sut.JaegerAPITrace(t, traceID, at.QueryOpts{})
			},
			Want: &at.JaegerAPITraceResponse{
				Data: expectTraceData,
			},
			CmpOpts: []cmp.Option{
				cmpopts.IgnoreFields(at.JaegerAPITraceResponse{}, "Errors", "Limit", "Offset", "Total"),
			},
		})

		// check traces data via /select/jaeger/api/traces with regex tag filter: NOT match, empty result
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected /select/jaeger/api/traces response",
			Got: func() any {
				return sut.JaegerAPITraces(t, at.JaegerQueryParam{
					TraceQueryParam: query.TraceQueryParam{
						ServiceName:  serviceName,
						StartTimeMin: spanTime.Add(-10 * time.Minute),
						StartTimeMax: spanTime.Add(10 * time.Minute),
						Attributes: map[string]string{
							"testTag": "~INVALID.*",
						},
					},
				}, at.QueryOpts{})
			},
			Want: &at.JaegerAPITracesResponse{
				Data: []at.TracesResponseData{},
			},
			CmpOpts: []cmp.Option{
				cmpopts.IgnoreFields(at.JaegerAPITracesResponse{}, "Errors", "Limit", "Offset", "Total"),
			},
		})

		// check traces data via /select/jaeger/api/traces with regex tag filter: match
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected /select/jaeger/api/traces response",
			Got: func() any {
				return sut.JaegerAPITraces(t, at.JaegerQueryParam{
					TraceQueryParam: query.TraceQueryParam{
						ServiceName:  serviceName,
						StartTimeMin: spanTime.Add(-10 * time.Minute),
						StartTimeMax: spanTime.Add(10 * time.Minute),
						Attributes: map[string]string{
							"testTag": "~test.*",
						},
					},
				}, at.QueryOpts{})
			},
			Want: &at.JaegerAPITracesResponse{
				Data: expectTraceData,
			},
			CmpOpts: []cmp.Option{
				cmpopts.IgnoreFields(at.JaegerAPITracesResponse{}, "Errors", "Limit", "Offset", "Total"),
			},
		})
	}
	return req, assertFunc
}

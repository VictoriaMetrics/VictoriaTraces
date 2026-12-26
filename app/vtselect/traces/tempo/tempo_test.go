package tempo

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/VictoriaMetrics/VictoriaLogs/lib/logstorage"

	"github.com/VictoriaMetrics/VictoriaTraces/app/vtselect/traces/tracecommon"
	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
)

func TestRequestHandlerTraceDiffNotSupported(t *testing.T) {
	f := func(method, rawURL string) {
		t.Helper()
		r := httptest.NewRequest(method, rawURL, nil)
		w := httptest.NewRecorder()
		if !RequestHandler(context.Background(), w, r) {
			t.Fatalf("%s %s must be handled", method, rawURL)
		}
		if w.Code != http.StatusNotFound {
			t.Fatalf("unexpected status code for %s %s; got %d; want %d",
				method, rawURL, w.Code, http.StatusNotFound)
		}
	}

	f(http.MethodGet, "/select/tempo/api/v2/traces/diff")
	f(http.MethodPost, "/select/tempo/api/v2/traces/diff")
	f(http.MethodPost, "/select/tempo/api/v2/traces/diff?start=1&end=2")
}

// Intrinsic span fields have no attribute prefix, so they are not discovered by
// the field_names scan. They must be advertised explicitly under the "intrinsic"
// scope of /api/v2/search/tags, otherwise they never appear in the Grafana
// Traces Drilldown attribute breakdown.
func TestSearchTagsIntrinsicScope(t *testing.T) {
	res, err := searchTags(context.Background(), nil, "{}", "intrinsic", 0, 0, 100)
	if err != nil {
		t.Fatalf("searchTags(scope=intrinsic): %s", err)
	}
	for _, want := range []string{"name", "kind", "status", "duration"} {
		if !slices.Contains(res.intrinsicTagList, want) {
			t.Fatalf("intrinsic scope missing %q; got %v", want, res.intrinsicTagList)
		}
	}
	// scope=intrinsic must not leak into other scopes.
	if len(res.spanTagList) != 0 || len(res.resourceTagList) != 0 {
		t.Fatalf("intrinsic scope must not populate span/resource lists; got span=%v resource=%v",
			res.spanTagList, res.resourceTagList)
	}
}

// The /api/v2/search/tags response must expose an "intrinsic" scope carrying the
// intrinsic tag names, matching Tempo's response shape.
func TestSearchTagsResponseIncludesIntrinsicScope(t *testing.T) {
	out := SearchTagsResponse(nil, nil, nil, nil, nil, []string{"name", "kind", "status", "duration"})

	var parsed struct {
		Scopes []struct {
			Name string   `json:"name"`
			Tags []string `json:"tags"`
		} `json:"scopes"`
	}
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("response is not valid JSON: %s\n%s", err, out)
	}

	var intrinsic []string
	found := false
	for _, sc := range parsed.Scopes {
		if sc.Name == "intrinsic" {
			found = true
			intrinsic = sc.Tags
		}
	}
	if !found {
		t.Fatalf("response missing intrinsic scope: %s", out)
	}
	for _, want := range []string{"name", "kind", "status", "duration"} {
		if !slices.Contains(intrinsic, want) {
			t.Fatalf("intrinsic scope missing %q; got %v", want, intrinsic)
		}
	}
}

// TestTraceByIDV1JSON verifies the bare Trace JSON shape of the Tempo
// /api/traces/<trace_id> (v1) API: resource spans nested under "batches", base64
// IDs, enum-name kind, string-encoded nanos, omitted root parentSpanId.
func TestTraceByIDV1JSON(t *testing.T) {
	response := TraceByIDV1JSON(generateResourceSpans())
	expect := `{
  "batches": [
    {
      "resource": {
        "attributes": [
          {
            "key": "service.name",
            "value": {
              "stringValue": "svc-a"
            }
          }
        ]
      },
      "scopeSpans": [
        {
          "scope": {
            "name": "scope",
            "version": "1.0",
            "attributes": []
          },
          "spans": [
            {
              "traceId": "Cgs=",
              "spanId": "DA0=",
              "name": "op",
              "kind": "SPAN_KIND_SERVER",
              "startTimeUnixNano": "100",
              "endTimeUnixNano": "200",
              "attributes": [
                {
                  "key": "http.method",
                  "value": {
                    "stringValue": "GET"
                  }
                }
              ],
              "status": {
                "message": "boom",
                "code": "STATUS_CODE_ERROR"
              }
            }
          ]
        }
      ]
    }
  ]
}`

	// compact the response and compare
	compactResponse, compactExpect := new(bytes.Buffer), new(bytes.Buffer)
	err1 := json.Compact(compactResponse, []byte(response))
	err2 := json.Compact(compactExpect, []byte(expect))
	if err1 != nil || err2 != nil {
		t.Fatalf("got error when json.Compact: err of compacting response: %v, err of compacting expect: %v", err1, err2)
	}

	if compactExpect.String() != compactResponse.String() {
		t.Fatalf("got %q; want %q", compactExpect.String(), compactResponse.String())
	}
}

// TestTraceByIDV2JSON verifies the TraceByIDResponse wrapper of the Tempo
// /api/v2/traces/<trace_id> API: resource spans under trace.resourceSpans plus metrics.
func TestTraceByIDV2JSON(t *testing.T) {
	response := TraceByIDV2JSON(generateResourceSpans())
	expect := `{
  "trace": {
    "resourceSpans": [
      {
        "resource": {
          "attributes": [
            {
              "key": "service.name",
              "value": {
                "stringValue": "svc-a"
              }
            }
          ]
        },
        "scopeSpans": [
          {
            "scope": {
              "name": "scope",
              "version": "1.0",
              "attributes": []
            },
            "spans": [
              {
                "traceId": "Cgs=",
                "spanId": "DA0=",
                "name": "op",
                "kind": "SPAN_KIND_SERVER",
                "startTimeUnixNano": "100",
                "endTimeUnixNano": "200",
                "attributes": [
                  {
                    "key": "http.method",
                    "value": {
                      "stringValue": "GET"
                    }
                  }
                ],
                "status": {
                  "message": "boom",
                  "code": "STATUS_CODE_ERROR"
                }
              }
            ]
          }
        ]
      }
    ]
  },
  "metrics": {
    "inspectedBytes": "0"
  }
}`

	// compact the response and compare
	compactResponse, compactExpect := new(bytes.Buffer), new(bytes.Buffer)
	err1 := json.Compact(compactResponse, []byte(response))
	err2 := json.Compact(compactExpect, []byte(expect))
	if err1 != nil || err2 != nil {
		t.Fatalf("got error when json.Compact: err of compacting response: %v, err of compacting expect: %v", err1, err2)
	}

	if compactExpect.String() != compactResponse.String() {
		t.Fatalf("got %q; want %q", compactExpect.String(), compactResponse.String())
	}
}

// generateResourceSpans returns []*otelpb.ResourceSpans for testing.
func generateResourceSpans() []*otelpb.ResourceSpans {
	svc := "svc-a"
	method := "GET"
	return []*otelpb.ResourceSpans{
		{
			Resource: otelpb.Resource{
				Attributes: []*otelpb.KeyValue{
					{Key: "service.name", Value: &otelpb.AnyValue{StringValue: &svc}},
				},
			},
			ScopeSpans: []*otelpb.ScopeSpans{
				{
					Scope: otelpb.InstrumentationScope{Name: "scope", Version: "1.0"},
					Spans: []*otelpb.Span{
						{
							TraceID:           "0a0b", // -> base64 "Cgs="
							SpanID:            "0c0d", // -> base64 "DA0="
							ParentSpanID:      "",     // root: omitted
							Name:              "op",
							Kind:              otelpb.SpanKind(2), // SPAN_KIND_SERVER
							StartTimeUnixNano: 100,
							EndTimeUnixNano:   200,
							Attributes: []*otelpb.KeyValue{
								{Key: "http.method", Value: &otelpb.AnyValue{StringValue: &method}},
							},
							Status: otelpb.Status{Code: otelpb.StatusCode(2), Message: "boom"},
						},
					},
				},
			},
		},
	}
}

// TestSearchResponseJSON verifies the Tempo /api/search response shape:
// startTimeUnixNano is a string-encoded uint64, as in the Tempo API and in the
// trace-by-ID responses above. See https://github.com/grafana/tempo/blob/main/pkg/tempopb/tempo.proto
func TestSearchResponseJSON(t *testing.T) {
	root := spanSummary{traceID: "0a0b", spanID: "0c0d", name: "op", serviceName: "svc-a", startTimeUnixNano: 1789399903759061200, endTimeUnixNano: 1789399903948061200}
	child := spanSummary{traceID: "0a0b", spanID: "0e0f", parentSpanID: "0c0d", name: "child", serviceName: "svc-b", startTimeUnixNano: 1789399903760000000, endTimeUnixNano: 1789399903761973500}
	response := SearchResponse([]traceSummary{{rootSpan: root, spanSet: []spanSummary{root, child}}})
	expect := `{
  "traces": [
    {
      "traceID": "0a0b",
      "rootServiceName": "svc-a",
      "rootTraceName": "op",
      "startTimeUnixNano": "1789399903759061200",
      "durationMs": 189,
      "spanSets": [
        {
          "spans": [
            {
              "spanID": "0c0d",
              "startTimeUnixNano": "1789399903759061200",
              "durationNanos": 189000000,
              "attributes": [
                {"key": "service.name", "value": {"stringValue": "svc-a"}},
                {"key": "name", "value": {"stringValue": "op"}},
                {"key": "nestedSetParent", "value": {"intValue": "-1"}}
              ]
            },
            {
              "spanID": "0e0f",
              "startTimeUnixNano": "1789399903760000000",
              "durationNanos": 1973500,
              "attributes": [
                {"key": "service.name", "value": {"stringValue": "svc-b"}},
                {"key": "name", "value": {"stringValue": "child"}},
                {"key": "nestedSetParent", "value": {"intValue": "0"}}
              ]
            }
          ],
          "matched": 2
        }
      ]
    }
  ]
}`

	compactResponse, compactExpect := new(bytes.Buffer), new(bytes.Buffer)
	err1 := json.Compact(compactResponse, []byte(response))
	err2 := json.Compact(compactExpect, []byte(expect))
	if err1 != nil || err2 != nil {
		t.Fatalf("got error when json.Compact: err of compacting response: %v, err of compacting expect: %v", err1, err2)
	}
	if compactExpect.String() != compactResponse.String() {
		t.Fatalf("got %q; want %q", compactResponse.String(), compactExpect.String())
	}
}

// TestSummarySearchTracesResultDuration verifies that the trace start and end time cover all the spans of the trace,
// no matter in which order the spans are read from the storage.
func TestSummarySearchTracesResultDuration(t *testing.T) {
	newRow := func(spanID, parentSpanID, serviceName, start, end string) *tracecommon.Row {
		return &tracecommon.Row{
			Fields: []logstorage.Field{
				{Name: otelpb.TraceIDField, Value: "0a0b"},
				{Name: otelpb.SpanIDField, Value: spanID},
				{Name: otelpb.ParentSpanIDField, Value: parentSpanID},
				{Name: otelpb.ResourceAttrServiceName, Value: serviceName},
				{Name: otelpb.StartTimeUnixNanoField, Value: start},
				{Name: otelpb.EndTimeUnixNanoField, Value: end},
			},
		}
	}

	f := func(rows ...*tracecommon.Row) {
		t.Helper()
		result, err := summarySearchTracesResult(context.Background(), rows, 3)
		if err != nil {
			t.Fatalf("unexpected error: %s", err)
		}
		if len(result) != 1 {
			t.Fatalf("unexpected number of traces; got %d; want 1", len(result))
		}
		rootSpan := result[0].rootSpan
		if rootSpan.serviceName != "web" {
			t.Fatalf("unexpected root service name; got %q; want %q", rootSpan.serviceName, "web")
		}
		if rootSpan.startTimeUnixNano != 1000 || rootSpan.endTimeUnixNano != 6000 {
			t.Fatalf("unexpected trace time range; got [%d, %d]; want [1000, 6000]", rootSpan.startTimeUnixNano, rootSpan.endTimeUnixNano)
		}
	}

	// the child span ends after the root span, for example, a background job started by the request.
	root := newRow("01", "", "web", "1000", "2000")
	child := newRow("02", "01", "worker", "1500", "6000")
	f(root, child)
	f(child, root)
}

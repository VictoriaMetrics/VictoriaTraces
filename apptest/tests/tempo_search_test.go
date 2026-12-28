package tests

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/VictoriaMetrics/VictoriaMetrics/lib/fs"

	at "github.com/VictoriaMetrics/VictoriaTraces/apptest"
	otelpb "github.com/VictoriaMetrics/VictoriaTraces/lib/protoparser/opentelemetry/pb"
)

// TestSingleTempoSpansetAnd verifies the results of `{...} && {...}` queries in the search and metrics endpoints of Tempo API.
//
// See https://github.com/VictoriaMetrics/VictoriaTraces/issues/324
func TestSingleTempoSpansetAnd(t *testing.T) {
	fs.MustRemoveDir(t.Name())

	tc := at.NewTestCase(t)
	defer tc.Stop()

	sut := tc.MustStartVtsingle("vtsingle", []string{
		"-storageDataPath=" + tc.Dir() + "/vtsingle",
		"-retentionPeriod=100y",
	})

	serviceName := "testSpansetAndService"
	endTime := time.Now()
	startTime := endTime.Add(-2 * time.Hour)
	spanTime := endTime.Add(-time.Hour)

	// Every trace consists of a root span without attributes and a child span per every item in children.
	// The distance between children is set by step.
	var spans []*otelpb.Span
	addTrace := func(traceID string, step time.Duration, children ...map[string]string) {
		traceID = fmt.Sprintf("%032s", traceID)
		newSpan := func(n int, ts time.Time) *otelpb.Span {
			return &otelpb.Span{
				TraceID:           traceID,
				SpanID:            fmt.Sprintf("%s%d", traceID[17:], n),
				Name:              "testSpansetAndSpan",
				StartTimeUnixNano: uint64(ts.UnixNano()),
				EndTimeUnixNano:   uint64(ts.Add(time.Millisecond).UnixNano()),
			}
		}
		root := newSpan(0, spanTime)
		spans = append(spans, root)
		for i, attrs := range children {
			span := newSpan(i+1, spanTime.Add(time.Duration(i)*step))
			span.ParentSpanID = root.SpanID
			for k, v := range attrs {
				span.Attributes = append(span.Attributes, &otelpb.KeyValue{Key: k, Value: &otelpb.AnyValue{StringValue: &v}})
			}
			spans = append(spans, span)
		}
	}
	a, b, c, d := map[string]string{"a": "x"}, map[string]string{"b": "y"}, map[string]string{"c": "z"}, map[string]string{"d": "w"}
	addTrace("a1", 0, a, b)
	addTrace("a2", 0, map[string]string{"a": "x", "b": "y"})
	addTrace("a3", 0, a)
	addTrace("a4", 0, b)
	addTrace("a5", 0, c)
	addTrace("a6", 0, a, c, d)
	// The distance between spans exceeds the default -search.traceMaxDurationWindow.
	addTrace("a7", 30*time.Minute, map[string]string{"a": "x", "e": "v"}, b)

	sut.OTLPHTTPExportTraces(t, &otelpb.ExportTraceServiceRequest{
		ResourceSpans: []*otelpb.ResourceSpans{
			{
				Resource: otelpb.Resource{
					Attributes: []*otelpb.KeyValue{
						{Key: "service.name", Value: &otelpb.AnyValue{StringValue: &serviceName}},
					},
				},
				ScopeSpans: []*otelpb.ScopeSpans{{Spans: spans}},
			},
		},
	}, at.QueryOpts{})
	sut.ForceFlush(t)

	// f verifies trace IDs returned from the search endpoint and the number of matching spans returned from the metrics endpoint.
	f := func(q string, wantTraces string, wantSpans float64) {
		t.Helper()
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected traces from /select/tempo/api/search for " + q,
			Got: func() any {
				var a []string
				for _, trace := range sut.TempoAPISearch(t, q, startTime, endTime).Traces {
					a = append(a, strings.TrimLeft(trace.TraceID, "0"))
				}
				slices.Sort(a)
				return strings.Join(a, " ")
			},
			Want: wantTraces,
		})
		tc.Assert(&at.AssertOptions{
			Msg: "unexpected number of spans from /select/tempo/api/metrics/query_range for " + q,
			Got: func() any {
				n := float64(0)
				for _, series := range sut.TempoAPIMetricsQueryRange(t, q+" | count_over_time()", startTime, endTime, "1h").Series {
					for _, sample := range series.Samples {
						n += sample.Value
					}
				}
				return n
			},
			Want: wantSpans,
		})
	}

	f(`{ span.a = "x" }`, "a1 a2 a3 a6 a7", 5)
	f(`{ span.b = "y" }`, "a1 a2 a4 a7", 4)

	// && inside a spanset must be satisfied by a single span.
	f(`{ span.a = "x" && span.b = "y" }`, "a2", 1)

	// && between spansets must be satisfied by the trace.
	f(`{ span.a = "x" } && { span.b = "y" }`, "a1 a2 a7", 5)
	f(`{ span.b = "y" } && { span.a = "x" }`, "a1 a2 a7", 5)
	f(`{ span.a = "x" } && { span.c = "z" } && { span.d = "w" }`, "a6", 3)
	f(`{ span.a = "x" } && { span.b = "y" } && { span.c = "z" }`, "", 0)
	f(`{ span.a = "x" } && { span.a = "missing" }`, "", 0)
	f(`{} && { span.a = "x" }`, "a1 a2 a3 a6 a7", 5)

	// The trace with distant spans must be found when it is the only match. Other matching traces extend
	// the time range for fetching spans, so they may hide the issue.
	f(`{ span.e = "v" } && { span.b = "y" }`, "a7", 2)

	// && and || between spansets.
	f(`{ span.a = "x" } && { span.b = "y" } || { span.c = "z" }`, "a1 a2 a5 a6 a7", 7)
	f(`({ span.a = "x" } || { span.c = "z" }) && { span.b = "y" }`, "a1 a2 a7", 5)
	f(`({ span.a = "x" } && { span.c = "z" }) && { span.d = "w" }`, "a6", 3)
	// The span with a="x" from a6 mustn't be counted, since a6 doesn't match { span.a = "x" } && { span.b = "y" }.
	f(`(({ span.a = "x" } && { span.b = "y" }) || { span.c = "z" }) && { span.d = "w" }`, "a6", 2)

	// Deeply nested spansets.
	f(strings.Repeat("(", 20)+`{ span.a = "x" }`+strings.Repeat(` && { span.b = "y" })`, 20), "a1 a2 a7", 5)

	// Verify that the search endpoint returns the spans matching any of the spansets plus the root span.
	tc.Assert(&at.AssertOptions{
		Msg: "unexpected spans from /select/tempo/api/search",
		Got: func() any {
			var a []string
			for _, trace := range sut.TempoAPISearch(t, `{ span.a = "x" } && { span.c = "z" }`, startTime, endTime).Traces {
				for _, spanSet := range trace.SpanSets {
					for _, span := range spanSet.Spans {
						a = append(a, strings.TrimLeft(span.SpanID, "0"))
					}
				}
			}
			slices.Sort(a)
			return strings.Join(a, " ")
		},
		Want: "a60 a61 a62",
	})
}
